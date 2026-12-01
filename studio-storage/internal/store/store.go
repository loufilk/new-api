// Package store keeps studio records and blobs as plain files under one data
// directory:
//
//	users/<uid>/records/<collection>/<sha256(id)>.json   the record JSON, verbatim
//	users/<uid>/blobs/<sha256(key)>.blob                  256-byte header + payload
//	.../tmp-<random>                                      an upload in progress
//
// File names never contain client input: ids and keys are hashed, and every
// file operation goes through an os.Root, which refuses to leave the data
// directory. Writes go to a temp file in the target directory and are renamed
// into place after fsync, so a reader sees the old or the new content, never a
// mix. The blob header carries the media type, so type and bytes are replaced
// together.
package store

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	// ErrInvalid reports a user id, collection, record id, blob key or media
	// type that the store refuses to turn into a file.
	ErrInvalid = errors.New("invalid identifier")
	// ErrNotFound reports a blob that does not exist.
	ErrNotFound = errors.New("not found")
	// ErrTooLarge reports a blob over the per-blob limit.
	ErrTooLarge = errors.New("blob too large")
	// ErrQuotaExceeded reports a write that would take the user over quota.
	ErrQuotaExceeded = errors.New("user quota exceeded")
)

// Collections are the record collections a user has.
var Collections = []string{"assets", "canvases", "tasks", "notifications", "preferences"}

var namePattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

// ValidName reports whether s is an acceptable record id or blob key.
func ValidName(s string) bool {
	return namePattern.MatchString(s) && s != "." && s != ".."
}

const (
	// blobHeaderSize is the fixed prefix of a blob file: one length byte, then
	// the media type, zero padded. A fixed size lets usage be computed from
	// file sizes alone.
	blobHeaderSize  = 256
	maxMediaTypeLen = blobHeaderSize - 1

	tempPrefix = "tmp-"
	recordExt  = ".json"
	blobExt    = ".blob"
)

// Config sets the data directory and the limits of a Store.
type Config struct {
	Dir            string
	MaxBlobBytes   int64
	UserQuotaBytes int64
}

// Store is safe for concurrent use.
type Store struct {
	root         *os.Root
	maxBlobBytes int64
	quotaBytes   int64

	mu    sync.Mutex
	users map[int64]*userUsage
}

// userUsage is the stored payload bytes of one user. It is computed from disk
// on first use after start and then kept current by every write and delete,
// all of which hold mu.
type userUsage struct {
	mu     sync.Mutex
	loaded bool
	bytes  int64
}

// Open creates the data directory when needed and returns a Store over it.
func Open(cfg Config) (*Store, error) {
	if cfg.MaxBlobBytes <= 0 || cfg.UserQuotaBytes <= 0 {
		return nil, errors.New("blob limit and user quota must be positive")
	}
	if err := os.MkdirAll(cfg.Dir, 0o750); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(cfg.Dir)
	if err != nil {
		return nil, err
	}
	return &Store{
		root:         root,
		maxBlobBytes: cfg.MaxBlobBytes,
		quotaBytes:   cfg.UserQuotaBytes,
		users:        map[int64]*userUsage{},
	}, nil
}

// Close releases the data directory handle.
func (s *Store) Close() error {
	return s.root.Close()
}

// QuotaBytes is the per-user limit.
func (s *Store) QuotaBytes() int64 {
	return s.quotaBytes
}

// Usage returns the payload bytes stored for uid.
func (s *Store) Usage(uid int64) (int64, error) {
	usage, err := s.lockUser(uid)
	if err != nil {
		return 0, err
	}
	defer usage.mu.Unlock()
	return usage.bytes, nil
}

// PutRecord creates or replaces one record.
func (s *Store) PutRecord(uid int64, collection, id string, data []byte) error {
	dir, err := recordDir(uid, collection)
	if err != nil {
		return err
	}
	if !ValidName(id) {
		return ErrInvalid
	}
	final := path.Join(dir, hashedName(id)+recordExt)

	usage, err := s.lockUser(uid)
	if err != nil {
		return err
	}
	defer usage.mu.Unlock()

	old, err := s.fileSize(final)
	if err != nil {
		return err
	}
	size := int64(len(data))
	if size > old && usage.bytes-old+size > s.quotaBytes {
		return ErrQuotaExceeded
	}
	tmp, tmpName, err := s.createTemp(dir)
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		s.discardTemp(tmp, tmpName)
		return err
	}
	if err := s.commitTemp(tmp, tmpName, final); err != nil {
		return err
	}
	usage.bytes += size - old
	return nil
}

// DeleteRecord removes one record. A missing record is not an error.
func (s *Store) DeleteRecord(uid int64, collection, id string) error {
	dir, err := recordDir(uid, collection)
	if err != nil {
		return err
	}
	if !ValidName(id) {
		return ErrInvalid
	}
	return s.remove(uid, path.Join(dir, hashedName(id)+recordExt))
}

// WriteRecords writes {"items":[...]} with every record of the collection.
// An error after the first byte leaves w with a truncated document.
func (s *Store) WriteRecords(w io.Writer, uid int64, collection string) error {
	dir, err := recordDir(uid, collection)
	if err != nil {
		return err
	}
	names, err := s.fileNames(dir)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(w, `{"items":[`); err != nil {
		return err
	}
	written := 0
	for _, name := range names {
		if !strings.HasSuffix(name, recordExt) {
			continue
		}
		file, err := s.root.Open(path.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			// Deleted since the directory was read.
			continue
		}
		if err != nil {
			return err
		}
		if written > 0 {
			if _, err := io.WriteString(w, ","); err != nil {
				file.Close()
				return err
			}
		}
		_, err = io.Copy(w, file)
		file.Close()
		if err != nil {
			return err
		}
		written++
	}
	_, err = io.WriteString(w, "]}")
	return err
}

// PutBlob creates or replaces one blob from body without holding it in
// memory. size is the announced length, or negative when unknown; the limits
// are enforced on the bytes actually read either way.
func (s *Store) PutBlob(uid int64, key, mediaType string, body io.Reader, size int64) error {
	dir, err := blobDir(uid)
	if err != nil {
		return err
	}
	if !ValidName(key) || mediaType == "" || len(mediaType) > maxMediaTypeLen {
		return ErrInvalid
	}
	if size > s.maxBlobBytes {
		return ErrTooLarge
	}
	final := path.Join(dir, hashedName(key)+blobExt)

	// Bound the upload by what the user may store right now, so an upload
	// that cannot be accepted stops early instead of filling the disk. The
	// decision that counts is made again under the lock before the rename.
	usage, err := s.lockUser(uid)
	if err != nil {
		return err
	}
	old, err := s.fileSize(final)
	free := s.quotaBytes - (usage.bytes - old)
	usage.mu.Unlock()
	if err != nil {
		return err
	}
	// Replacing a blob with one that is not larger is always allowed.
	allowed := max(free, old)
	if size > allowed {
		return ErrQuotaExceeded
	}
	limit := min(s.maxBlobBytes, allowed)

	tmp, tmpName, err := s.createTemp(dir)
	if err != nil {
		return err
	}
	header := make([]byte, blobHeaderSize)
	header[0] = byte(len(mediaType))
	copy(header[1:], mediaType)
	if _, err := tmp.Write(header); err != nil {
		s.discardTemp(tmp, tmpName)
		return err
	}
	written, err := io.Copy(tmp, io.LimitReader(body, limit+1))
	if err != nil {
		s.discardTemp(tmp, tmpName)
		return err
	}
	if written > limit {
		s.discardTemp(tmp, tmpName)
		if limit == s.maxBlobBytes {
			return ErrTooLarge
		}
		return ErrQuotaExceeded
	}

	usage.mu.Lock()
	defer usage.mu.Unlock()
	old, err = s.fileSize(final)
	if err != nil {
		s.discardTemp(tmp, tmpName)
		return err
	}
	if written > old && usage.bytes-old+written > s.quotaBytes {
		s.discardTemp(tmp, tmpName)
		return ErrQuotaExceeded
	}
	if err := s.commitTemp(tmp, tmpName, final); err != nil {
		return err
	}
	usage.bytes += written - old
	return nil
}

// Blob is an open blob. Close it after use.
type Blob struct {
	// Content is the payload, without the file header.
	Content   *io.SectionReader
	MediaType string
	ModTime   time.Time

	file *os.File
}

// Close releases the underlying file.
func (b *Blob) Close() error {
	return b.file.Close()
}

// OpenBlob opens one blob for reading, or returns ErrNotFound.
func (s *Store) OpenBlob(uid int64, key string) (*Blob, error) {
	dir, err := blobDir(uid)
	if err != nil {
		return nil, err
	}
	if !ValidName(key) {
		return nil, ErrInvalid
	}
	file, err := s.root.Open(path.Join(dir, hashedName(key)+blobExt))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	header := make([]byte, blobHeaderSize)
	if _, err := io.ReadFull(file, header); err != nil {
		file.Close()
		return nil, fmt.Errorf("read blob header: %w", err)
	}
	return &Blob{
		Content:   io.NewSectionReader(file, blobHeaderSize, info.Size()-blobHeaderSize),
		MediaType: string(header[1 : 1+int(header[0])]),
		ModTime:   info.ModTime(),
		file:      file,
	}, nil
}

// DeleteBlob removes one blob. A missing blob is not an error.
func (s *Store) DeleteBlob(uid int64, key string) error {
	dir, err := blobDir(uid)
	if err != nil {
		return err
	}
	if !ValidName(key) {
		return ErrInvalid
	}
	return s.remove(uid, path.Join(dir, hashedName(key)+blobExt))
}

func userDir(uid int64) (string, error) {
	if uid <= 0 {
		return "", ErrInvalid
	}
	return path.Join("users", strconv.FormatInt(uid, 10)), nil
}

func recordDir(uid int64, collection string) (string, error) {
	dir, err := userDir(uid)
	if err != nil {
		return "", err
	}
	if !slices.Contains(Collections, collection) {
		return "", ErrInvalid
	}
	return path.Join(dir, "records", collection), nil
}

func blobDir(uid int64) (string, error) {
	dir, err := userDir(uid)
	if err != nil {
		return "", err
	}
	return path.Join(dir, "blobs"), nil
}

func hashedName(name string) string {
	sum := sha256.Sum256([]byte(name))
	return hex.EncodeToString(sum[:])
}

// lockUser returns uid's usage with its mutex held and its byte count loaded.
func (s *Store) lockUser(uid int64) (*userUsage, error) {
	dir, err := userDir(uid)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	usage := s.users[uid]
	if usage == nil {
		usage = &userUsage{}
		s.users[uid] = usage
	}
	s.mu.Unlock()

	usage.mu.Lock()
	if usage.loaded {
		return usage, nil
	}
	// First use since start: add up what is on disk. No upload of this user
	// can be running yet, because every upload starts here, so any temp file
	// found is left over from a crash and is removed.
	total, err := s.payloadBytes(path.Join(dir, "blobs"), blobHeaderSize)
	for _, collection := range Collections {
		if err != nil {
			break
		}
		var size int64
		size, err = s.payloadBytes(path.Join(dir, "records", collection), 0)
		total += size
	}
	if err != nil {
		usage.mu.Unlock()
		return nil, err
	}
	usage.bytes = total
	usage.loaded = true
	return usage, nil
}

// payloadBytes sums the payload of the files in dir, each of which starts with
// headerSize bytes that do not count, and removes leftover temp files.
func (s *Store) payloadBytes(dir string, headerSize int64) (int64, error) {
	names, err := s.fileNames(dir)
	if err != nil {
		return 0, err
	}
	var total int64
	for _, name := range names {
		file := path.Join(dir, name)
		if strings.HasPrefix(name, tempPrefix) {
			if err := s.root.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return 0, err
			}
			continue
		}
		info, err := s.root.Stat(file)
		if err != nil {
			return 0, err
		}
		total += max(info.Size()-headerSize, 0)
	}
	return total, nil
}

// fileNames lists dir; a directory that does not exist yet is empty.
func (s *Store) fileNames(dir string) ([]string, error) {
	handle, err := s.root.Open(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer handle.Close()
	return handle.Readdirnames(-1)
}

// fileSize is the payload size of a stored record or blob, or 0 when it does
// not exist.
func (s *Store) fileSize(name string) (int64, error) {
	info, err := s.root.Stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if strings.HasSuffix(name, blobExt) {
		return max(info.Size()-blobHeaderSize, 0), nil
	}
	return info.Size(), nil
}

func (s *Store) createTemp(dir string) (*os.File, string, error) {
	if err := s.root.MkdirAll(dir, 0o750); err != nil {
		return nil, "", err
	}
	name := path.Join(dir, tempPrefix+rand.Text())
	file, err := s.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return nil, "", err
	}
	return file, name, nil
}

func (s *Store) discardTemp(tmp *os.File, tmpName string) {
	tmp.Close()
	s.root.Remove(tmpName)
}

// commitTemp makes the temp file durable and moves it to final. The temp file
// is gone afterwards whether or not this succeeds.
func (s *Store) commitTemp(tmp *os.File, tmpName, final string) error {
	if err := tmp.Sync(); err != nil {
		s.discardTemp(tmp, tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		s.root.Remove(tmpName)
		return err
	}
	if err := s.root.Rename(tmpName, final); err != nil {
		s.root.Remove(tmpName)
		return err
	}
	// Persist the rename itself; the data is already safe if this fails.
	if dir, err := s.root.Open(path.Dir(final)); err == nil {
		dir.Sync()
		dir.Close()
	}
	return nil
}

func (s *Store) remove(uid int64, name string) error {
	usage, err := s.lockUser(uid)
	if err != nil {
		return err
	}
	defer usage.mu.Unlock()
	size, err := s.fileSize(name)
	if err != nil {
		return err
	}
	if err := s.root.Remove(name); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	usage.bytes -= size
	return nil
}
