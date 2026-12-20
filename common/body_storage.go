package common

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MoeForge/moego/ojson"
)

// BodyStorage 请求体存储接口
type BodyStorage interface {
	io.ReadSeeker
	io.Closer
	// Bytes returns read-only contents. Store edits in a new BodyStorage;
	// decoded strings and raw JSON may still refer to these bytes.
	Bytes() ([]byte, error)
	// Size 获取数据大小
	Size() int64
	// IsDisk 是否是磁盘存储
	IsDisk() bool
	// NewReader returns an independent reader positioned at the start of the
	// stored payload. Each call returns a reader with its own cursor, so
	// callers (e.g. http.Request.GetBody) can replay the body concurrently
	// with, or after, other readers without sharing seek state. Closing the
	// returned reader releases only that reader, never the storage itself;
	// after the storage has been closed, NewReader returns ErrStorageClosed.
	NewReader() (io.ReadCloser, error)
}

// ReplayableBody is an outbound request body that can report its byte size and
// create independent readers for transport-level retries.
type ReplayableBody interface {
	io.Reader
	Size() int64
	NewReader() (io.ReadCloser, error)
}

// ReadBodyJSONFields returns owned copies of the requested values. For valid JSON,
// simple member and array-index paths read disk storage through a bounded window.
func ReadBodyJSONFields(storage BodyStorage, paths ...string) ([]ojson.Result, error) {
	if storage.IsDisk() {
		reader, err := storage.NewReader()
		if err != nil {
			return nil, err
		}
		defer reader.Close()
		if readerAt, ok := reader.(io.ReaderAt); ok {
			return ojson.GetManyReaderAt(readerAt, storage.Size(), paths...)
		}
	}
	data, err := storage.Bytes()
	if err != nil {
		return nil, err
	}
	return ojson.GetManyBytes(data, paths...), nil
}

// ErrStorageClosed 存储已关闭错误
var ErrStorageClosed = fmt.Errorf("body storage is closed")

// memoryStorage 内存存储实现
type memoryStorage struct {
	data   []byte
	reader *bytes.Reader
	size   int64
	// charged is what the payload holds of the body memory budget: its
	// capacity when it was read under a reservation, else its length.
	charged int64
	closed  int32
	mu      sync.Mutex
}

// newMemoryStorage keeps data that is already in memory. It is charged to the
// body memory budget even past the limit: refusing would not free it.
func newMemoryStorage(data []byte) *memoryStorage {
	size := int64(len(data))
	IncrementMemoryBuffers(size)
	return &memoryStorage{
		data:    data,
		reader:  bytes.NewReader(data),
		size:    size,
		charged: size,
	}
}

func newReservedMemoryStorage(data []byte, charged int64) *memoryStorage {
	atomic.AddInt64(&diskCacheStats.ActiveMemoryBuffers, 1)
	return &memoryStorage{
		data:    data,
		reader:  bytes.NewReader(data),
		size:    int64(len(data)),
		charged: charged,
	}
}

func (m *memoryStorage) Read(p []byte) (n int, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if atomic.LoadInt32(&m.closed) == 1 {
		return 0, ErrStorageClosed
	}
	return m.reader.Read(p)
}

func (m *memoryStorage) Seek(offset int64, whence int) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if atomic.LoadInt32(&m.closed) == 1 {
		return 0, ErrStorageClosed
	}
	return m.reader.Seek(offset, whence)
}

func (m *memoryStorage) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if atomic.CompareAndSwapInt32(&m.closed, 0, 1) {
		DecrementMemoryBuffers(m.charged)
		// A closed storage outlives its request in the gin keys and in the
		// upstream request that read it; only readers handed out earlier
		// keep the payload alive.
		m.data = nil
		m.reader = nil
	}
	return nil
}

func (m *memoryStorage) Bytes() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if atomic.LoadInt32(&m.closed) == 1 {
		return nil, ErrStorageClosed
	}
	// Without spare capacity an append by one reader cannot write where
	// another reader's append landed.
	return m.data[:len(m.data):len(m.data)], nil
}

func (m *memoryStorage) NewReader() (io.ReadCloser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if atomic.LoadInt32(&m.closed) == 1 {
		return nil, ErrStorageClosed
	}
	// A fresh bytes.Reader over the shared immutable backing array: an
	// independent cursor at zero copy cost. NopCloser keeps Close a no-op, so
	// the storage lifecycle stays owned by whoever holds the storage itself.
	return io.NopCloser(bytes.NewReader(m.data)), nil
}

func (m *memoryStorage) Size() int64 {
	return m.size
}

func (m *memoryStorage) IsDisk() bool {
	return false
}

// reserveOutboundBodyMemory lets an outbound body use the whole body budget
// when memory-first is enabled. An outbound body is held for the replay window,
// while a large inbound body is held for the whole request, so the same avoided
// disk write costs far less memory-time. With total-usage limits, large inbound
// bodies stop first and outbound bodies are never refused because of them.
func reserveOutboundBodyMemory(size int64) bool {
	budget := GetBodyMemoryBudgetBytes()
	if budget <= 0 || size <= 0 {
		return false
	}
	limit := budget/4*3 + budget%4*3/4
	if bodyMemoryFirstEnabled() {
		limit = budget
	}
	for {
		current := atomic.LoadInt64(&diskCacheStats.CurrentMemoryUsageBytes)
		if current > limit || size > limit-current {
			return false
		}
		if atomic.CompareAndSwapInt64(&diskCacheStats.CurrentMemoryUsageBytes, current, current+size) {
			return true
		}
	}
}

type outboundMemoryStorage struct {
	*memoryStorage
	replayWindow time.Duration
	timerMu      sync.Mutex
	timer        *time.Timer
	released     bool
}

func newOutboundMemoryStorage(data []byte, replayWindow time.Duration) *outboundMemoryStorage {
	size := int64(len(data))
	if !reserveOutboundBodyMemory(size) {
		return nil
	}
	atomic.AddInt64(&diskCacheStats.ActiveMemoryBuffers, 1)
	return &outboundMemoryStorage{
		memoryStorage: &memoryStorage{data: data, reader: bytes.NewReader(data), size: size, charged: size},
		replayWindow:  replayWindow,
	}
}

func (s *outboundMemoryStorage) startReplayWindow() {
	if s.replayWindow <= 0 {
		return
	}
	s.timerMu.Lock()
	defer s.timerMu.Unlock()
	if s.timer == nil && !s.released && atomic.LoadInt32(&s.closed) == 0 {
		s.timer = time.AfterFunc(s.replayWindow, s.expireReplayWindow)
	}
}

func (s *outboundMemoryStorage) expireReplayWindow() {
	s.timerMu.Lock()
	if s.released || s.timer == nil {
		s.timerMu.Unlock()
		return
	}
	s.released = true
	s.timer = nil
	s.timerMu.Unlock()
	_ = s.memoryStorage.Close()
}

func (s *outboundMemoryStorage) releaseOutboundBody() {
	_ = s.Close()
}

func (s *outboundMemoryStorage) Close() error {
	s.timerMu.Lock()
	timer := s.timer
	s.timer = nil
	s.released = true
	if timer != nil {
		timer.Stop()
	}
	err := s.memoryStorage.Close()
	s.timerMu.Unlock()
	return err
}

// diskStorage 磁盘存储实现
type diskStorage struct {
	file     *os.File
	filePath string
	size     int64
	reserved int64
	closed   int32
	mu       sync.Mutex
}

var writeDiskStorageFile = func(file *os.File, data []byte) (int, error) {
	return file.Write(data)
}

func newDiskStorage(data []byte, cachePath string) (*diskStorage, error) {
	size := int64(len(data))
	if !reserveDiskCacheBytes(size) {
		return nil, &diskReservationError{}
	}

	// 使用统一的缓存目录管理
	filePath, file, err := CreateDiskCacheFile(DiskCacheTypeBody)
	if err != nil {
		releaseDiskCacheBytes(size)
		return nil, err
	}
	cleanup := func(err error) (*diskStorage, error) {
		releaseDiskCacheBytes(size)
		_ = file.Close()
		_ = os.Remove(filePath)
		return nil, err
	}

	n, err := writeDiskStorageFile(file, data)
	recordDiskCacheBytesWritten(n)
	if err != nil {
		return cleanup(fmt.Errorf("failed to write to temp file: %w", err))
	}
	if n != len(data) {
		return cleanup(io.ErrShortWrite)
	}

	// 重置文件指针
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return cleanup(fmt.Errorf("failed to seek temp file: %w", err))
	}

	incrementDiskFileCount()

	return &diskStorage{
		file:     file,
		filePath: filePath,
		size:     size,
		reserved: size,
	}, nil
}

type diskReservationError struct {
	read bool
}

func (e *diskReservationError) Error() string {
	return ErrBodyMemoryExhausted.Error()
}

func (e *diskReservationError) Unwrap() error {
	return ErrBodyMemoryExhausted
}

const diskReservationStep = int64(4 << 20)

func newDiskStorageFromReader(reader io.Reader, maxBytes, declared int64, cachePath string) (*diskStorage, error) {
	// 使用统一的缓存目录管理
	filePath, file, err := CreateDiskCacheFile(DiskCacheTypeBody)
	if err != nil {
		return nil, err
	}

	var written, reserved int64
	if declared > 0 {
		reserved = min(declared, maxBytes)
		if !reserveDiskCacheBytes(reserved) {
			file.Close()
			os.Remove(filePath)
			return nil, &diskReservationError{}
		}
	}
	cleanup := func(err error) (*diskStorage, error) {
		if reserved > 0 {
			releaseDiskCacheBytes(reserved)
			reserved = 0
		}
		_ = file.Close()
		_ = os.Remove(filePath)
		return nil, err
	}
	buffer := make([]byte, 32<<10)
	for written <= maxBytes {
		remaining := maxBytes + 1 - written
		chunk := min(int64(len(buffer)), remaining)
		readBuffer := buffer[:chunk]
		n, readErr := reader.Read(readBuffer)
		if n > 0 {
			needed := written + int64(n)
			if needed > maxBytes {
				return cleanup(ErrRequestBodyTooLarge)
			}
			if needed > reserved {
				target := reserved
				if declared > 0 && reserved < declared {
					target = min(declared, maxBytes)
				}
				if target < needed {
					target = max(needed, reserved+diskReservationStep)
				}
				target = min(target, maxBytes)
				if target < needed || !reserveDiskCacheBytes(target-reserved) {
					return cleanup(&diskReservationError{read: written > 0 || n > 0})
				}
				reserved = target
			}
			writtenNow, writeErr := file.Write(readBuffer[:n])
			recordDiskCacheBytesWritten(writtenNow)
			if writeErr != nil {
				return cleanup(fmt.Errorf("failed to write to temp file: %w", writeErr))
			}
			if writtenNow != n {
				return cleanup(io.ErrShortWrite)
			}
			written += int64(n)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return cleanup(fmt.Errorf("failed to write to temp file: %w", readErr))
		}
	}

	// 重置文件指针
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return cleanup(fmt.Errorf("failed to seek temp file: %w", err))
	}

	if reserved > written {
		releaseDiskCacheBytes(reserved - written)
	}
	reserved = written
	incrementDiskFileCount()

	return &diskStorage{
		file:     file,
		filePath: filePath,
		size:     written,
		reserved: reserved,
	}, nil
}

func (d *diskStorage) Read(p []byte) (n int, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if atomic.LoadInt32(&d.closed) == 1 {
		return 0, ErrStorageClosed
	}
	return d.file.Read(p)
}

func (d *diskStorage) Seek(offset int64, whence int) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if atomic.LoadInt32(&d.closed) == 1 {
		return 0, ErrStorageClosed
	}
	return d.file.Seek(offset, whence)
}

func (d *diskStorage) Close() error {
	d.mu.Lock()
	if atomic.CompareAndSwapInt32(&d.closed, 0, 1) {
		enqueueDiskCacheRemoval(diskCacheRemoval{file: d.file, path: d.filePath, size: d.reserved})
	}
	d.mu.Unlock()
	return nil
}

func (d *diskStorage) Bytes() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if atomic.LoadInt32(&d.closed) == 1 {
		return nil, ErrStorageClosed
	}
	// 保存当前位置
	currentPos, err := d.file.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}

	// 移动到开头
	if _, err := d.file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}

	// 读取全部内容
	data := make([]byte, d.size)
	_, err = io.ReadFull(d.file, data)
	if err != nil {
		return nil, err
	}

	// 恢复位置
	if _, err := d.file.Seek(currentPos, io.SeekStart); err != nil {
		return nil, err
	}

	return data, nil
}

func (d *diskStorage) NewReader() (io.ReadCloser, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if atomic.LoadInt32(&d.closed) == 1 {
		return nil, ErrStorageClosed
	}
	// A separate file descriptor over the same cache file: an independent
	// cursor at zero copy cost. Closing the returned reader closes only that
	// descriptor; the storage keeps owning the primary descriptor and the
	// file's lifetime. Readers opened before Close stay usable even after the
	// file is unlinked, as the descriptor keeps the inode alive.
	file, err := os.Open(d.filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to open body cache file for replay: %w", err)
	}
	return file, nil
}

func (d *diskStorage) Size() int64 {
	return d.size
}

func (d *diskStorage) IsDisk() bool {
	return true
}

// bodyGoesToDisk reports whether a payload of this size belongs in the disk
// cache: it has reached the configured threshold, or memory has no room left
// for it within the body memory budget.
func bodyGoesToDisk(size int64) bool {
	return IsDiskCacheEnabled() && IsDiskCacheAvailable(size) &&
		(size >= GetDiskCacheThresholdBytes() || !bodyMemoryFits(size))
}

// CreateOutboundBodyStorage prefers a budgeted memory body for payloads that
// would otherwise use the disk cache when the replay window is enabled.
func CreateOutboundBodyStorage(data []byte) (BodyStorage, error) {
	config := GetDiskCacheConfig()
	if config.OutboundBodyReplaySeconds > 0 && bodyGoesToDisk(int64(len(data))) {
		if storage := newOutboundMemoryStorage(data, time.Duration(config.OutboundBodyReplaySeconds)*time.Second); storage != nil {
			return storage, nil
		}
	}
	return CreateBodyStorage(data)
}

// CreateBodyStorage stores data in memory or on disk according to cache settings.
// It takes ownership of data; callers must keep its backing array immutable.
func CreateBodyStorage(data []byte) (BodyStorage, error) {
	size := int64(len(data))
	if bodyMemoryFirstEnabled() && size >= GetDiskCacheThresholdBytes() {
		budget := GetBodyMemoryBudgetBytes()
		if reserveBodyMemoryWithLimit(size, largeBodyMemoryLimit(budget)) {
			return newReservedMemoryStorage(data, size), nil
		}
	}
	if bodyGoesToDisk(size) {
		storage, err := newDiskStorage(data, GetDiskCachePath())
		if err != nil {
			var reservationErr *diskReservationError
			if !errors.As(err, &reservationErr) {
				// 如果磁盘存储失败，回退到内存存储
				SysError(LogText("failed to create disk storage, falling back to memory: %v", err))
			}
			return newMemoryStorage(data), nil
		}
		return storage, nil
	}

	return newMemoryStorage(data), nil
}

const (
	// bodyReadChunk is what a body of unknown length is first read into.
	bodyReadChunk = 512
	// bodyReadUpfront is the most a body is given before any of it arrived.
	// A longer one grows as it comes in, so that a client declaring a large
	// body and sending none holds only this much of the budget and of the heap.
	bodyReadUpfront = 64 << 10
	// bodyReadGrowthFactor uses factor eight while the buffer is below
	// bodyReadGrowthLimit, then doubles from there. A declared large body holds
	// at most eight times what it has received up to about 4 MiB and at most
	// twice beyond; ordinary bodies always use factor two.
	bodyReadGrowthFactor = 8
	// bodyReadGrowthLimit is where declared large bodies switch to factor-two
	// growth.
	bodyReadGrowthLimit = 1 << 20
)

// CreateBodyStorageFromReader stores a request body as it arrives. The memory
// it is read into is reserved from the body memory budget first, so that
// uploads in progress count as much as bodies already held. contentLength is a
// hint: a decoded or chunked body may be longer, shorter or of unknown
// length. With memory-first admission, a declared large body is checked
// against its full length but reserves memory as bytes arrive; a declaration
// alone holds at most the initial 64 KiB allocation. Bodies at the threshold
// stay in memory while their large-body limit has room and otherwise go to the
// disk cache. Without either destination, the read is refused with
// ErrBodyMemoryExhausted before any more of the body is taken in.
func CreateBodyStorageFromReader(reader io.Reader, contentLength int64, maxBytes int64) (BodyStorage, error) {
	declared := min(max(contentLength, 0), maxBytes)
	memoryFirst := bodyMemoryFirstEnabled()
	threshold := GetDiskCacheThresholdBytes()
	var toDisk func(source io.Reader, heldMemory int64) (storage BodyStorage, unread bool, err error)
	createMemory := func(source io.Reader, initiallyLarge, allowSpill bool) (BodyStorage, error) {
		// One byte past the declared length lets the read meet the end of the
		// body without growing the buffer. A declaration alone only reserves
		// this initial capacity.
		initialCapacity := min(declared, int64(bodyReadUpfront)) + 1
		if declared == 0 {
			initialCapacity = bodyReadChunk
		}
		if !reserveBodyMemory(initialCapacity) {
			return nil, ErrBodyMemoryExhausted
		}
		charged := initialCapacity
		data := make([]byte, 0, initialCapacity)
		limited := io.LimitReader(source, maxBytes+1)
		spillDisabled := !allowSpill
		for {
			if len(data) == cap(data) {
				capacity := int64(cap(data))
				growth := min(capacity, maxBytes+2-capacity)
				if initiallyLarge && capacity < bodyReadGrowthLimit {
					growth = min(maxBytes+2-capacity, capacity*(bodyReadGrowthFactor-1))
				}
				if declared >= capacity {
					growth = min(growth, declared+1-capacity)
				}
				nextCapacity := capacity + growth
				if growth <= 0 {
					releaseBodyMemory(charged)
					return nil, ErrRequestBodyTooLarge
				}
				diskReservationSize := max(nextCapacity, min(declared, maxBytes))
				spill := !spillDisabled && IsDiskCacheEnabled() && IsDiskCacheAvailable(diskReservationSize)
				large := memoryFirst && (initiallyLarge || nextCapacity >= threshold)
				if !memoryFirst && spill && nextCapacity >= threshold {
					storage, unread, err := toDisk(io.MultiReader(bytes.NewReader(data), source), charged)
					if err == nil {
						return storage, nil
					}
					if unread {
						spillDisabled = true
						spill = false
					} else {
						return nil, err
					}
				}
				limit := GetBodyMemoryBudgetBytes()
				if large && spill && limit > 0 {
					limit = largeBodyMemoryLimit(limit)
				}
				if !reserveBodyMemoryWithLimit(growth, limit) {
					if !spill {
						releaseBodyMemory(charged)
						return nil, ErrBodyMemoryExhausted
					}
					storage, unread, err := toDisk(io.MultiReader(bytes.NewReader(data), source), charged)
					if err == nil {
						return storage, nil
					}
					if unread {
						spillDisabled = true
						continue
					}
					return nil, err
				}
				grown := make([]byte, len(data), int(nextCapacity))
				copy(grown, data)
				data, charged = grown, nextCapacity
			}
			n, err := limited.Read(data[len(data):cap(data)])
			data = data[:len(data)+n]
			if err == io.EOF {
				break
			}
			if err != nil {
				releaseBodyMemory(charged)
				return nil, err
			}
		}
		if int64(len(data)) > maxBytes {
			releaseBodyMemory(charged)
			return nil, ErrRequestBodyTooLarge
		}
		IncrementMemoryCacheHits()
		return newReservedMemoryStorage(data, charged), nil
	}

	toDisk = func(source io.Reader, heldMemory int64) (BodyStorage, bool, error) {
		storage, err := newDiskStorageFromReader(source, maxBytes, contentLength, GetDiskCachePath())
		if err != nil {
			if IsRequestBodyTooLargeError(err) {
				if heldMemory > 0 {
					releaseBodyMemory(heldMemory)
				}
				return nil, false, err
			}
			var reservationErr *diskReservationError
			if errors.As(err, &reservationErr) && !reservationErr.read {
				return nil, true, err
			}
			if heldMemory > 0 {
				releaseBodyMemory(heldMemory)
			}
			// 磁盘存储失败，reader 已被消费，无法安全回退
			// 直接返回错误而非尝试回退（因为 reader 数据已丢失）
			return nil, false, fmt.Errorf("disk storage creation failed: %w", err)
		}
		if heldMemory > 0 {
			releaseBodyMemory(heldMemory)
		}
		IncrementDiskCacheHits()
		return storage, false, nil
	}

	if memoryFirst && declared > 0 && declared >= threshold {
		limit := largeBodyMemoryLimit(GetBodyMemoryBudgetBytes())
		current := atomic.LoadInt64(&diskCacheStats.CurrentMemoryUsageBytes)
		if current <= limit && declared+1 <= limit-current {
			return createMemory(reader, true, true)
		}
	}
	if declared > 0 && bodyGoesToDisk(declared) {
		storage, unread, err := toDisk(reader, 0)
		if err == nil {
			return storage, nil
		}
		if unread && bodyMemoryFits(declared+1) {
			return createMemory(reader, false, false)
		}
		return nil, err
	}
	if declared > 0 && !bodyMemoryFits(declared+1) {
		if IsDiskCacheEnabled() && IsDiskCacheAvailable(declared+1) {
			storage, unread, err := toDisk(reader, 0)
			if err == nil {
				return storage, nil
			}
			if unread && bodyMemoryFits(declared+1) {
				return createMemory(reader, false, false)
			}
			return nil, err
		}
		return nil, ErrBodyMemoryExhausted
	}
	return createMemory(reader, false, true)
}

// replayableBodyReader is the body of one outbound request. It reads through a
// cursor of its own, opened on the first Read: the shared storage cursor would
// let a transport still writing an earlier attempt, or any GetBodyStorage seek,
// move the position of this one. EOF and Close release only that cursor; an
// outbound memory storage starts its replay window at EOF.
type replayableBodyReader struct {
	storage BodyStorage
	// owned marks storage created for this body alone, which ReleaseSent may
	// close. A body over the client's request storage never owns it.
	owned  bool
	mu     sync.Mutex
	cursor io.ReadCloser
	ended  bool
	closed bool
}

func (r *replayableBodyReader) BodyStorage() BodyStorage {
	return r.storage
}

func (r *replayableBodyReader) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return 0, http.ErrBodyReadAfterClose
	}
	if r.ended {
		return 0, io.EOF
	}
	if r.cursor == nil {
		cursor, err := r.storage.NewReader()
		if err != nil {
			return 0, err
		}
		r.cursor = cursor
	}
	n, err := r.cursor.Read(p)
	if err == io.EOF {
		r.ended = true
		_ = r.cursor.Close()
		r.cursor = nil
		if window, ok := r.storage.(interface{ startReplayWindow() }); ok {
			window.startReplayWindow()
		}
	}
	return n, err
}

// Close releases this request's cursor. The storage stays open for GetBody
// replays and is closed by its owner.
func (r *replayableBodyReader) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	var err error
	if r.cursor != nil {
		err = r.cursor.Close()
		r.cursor = nil
	}
	return err
}

func (r *replayableBodyReader) Size() int64 {
	return r.storage.Size()
}

func (r *replayableBodyReader) NewReader() (io.ReadCloser, error) {
	return r.storage.NewReader()
}

// ReleaseSent closes the storage of a body that owns it, once the transport
// has read the body to its end. Call it when the upstream has answered: the
// transport replays a body only before it returns a response, so nothing reads
// the storage again and its payload need not stay in memory, or on disk, for
// as long as the response streams. A body not yet read to its end keeps its
// storage when no cursor has opened, because closing it would fail the read
// still to come and abort the request. A replay cursor already open keeps
// working after release.
func (r *replayableBodyReader) ReleaseSent() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.owned {
		if outbound, ok := r.storage.(interface{ releaseOutboundBody() }); ok {
			if r.ended || r.closed || r.cursor != nil {
				outbound.releaseOutboundBody()
			}
			return
		}
		if r.ended {
			_ = r.storage.Close()
		}
		return
	}
	if r.ended && r.cursor != nil {
		_ = r.cursor.Close()
		r.cursor = nil
	}
}

// ClientBodyPending reports whether this reader borrows a shared (not-owned)
// storage that has not been read to EOF yet.
func (r *replayableBodyReader) ClientBodyPending() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.owned && !r.ended
}

// NewReplayableBodyReader returns a request body over storage with its own
// cursor. Closing the body, as net/http does, never closes the storage.
func NewReplayableBodyReader(storage BodyStorage) ReplayableBody {
	return &replayableBodyReader{storage: storage}
}

// NewOwnedReplayableBodyReader is NewReplayableBodyReader for storage that
// holds nothing but this outbound body, so ReleaseSent may close it early.
// The caller still closes the storage when the request ends.
func NewOwnedReplayableBodyReader(storage BodyStorage) ReplayableBody {
	return &replayableBodyReader{storage: storage, owned: true}
}

// CleanupOldCacheFiles 清理旧的缓存文件（用于启动时清理残留）
func CleanupOldCacheFiles() {
	// 使用统一的缓存管理
	CleanupOldDiskCacheFiles(5 * time.Minute)
}
