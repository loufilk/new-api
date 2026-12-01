// Package httpapi is the storage service's HTTP surface. Only the gateway
// calls it, with the shared token; the user id in the path is the one the
// gateway authenticated.
package httpapi

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/studio-storage/internal/store"
)

type handler struct {
	store          *store.Store
	tokenHash      [sha256.Size]byte
	maxRecordBytes int64
}

// New returns the service handler. token is the shared secret every route
// except /healthz requires.
func New(st *store.Store, token string, maxRecordBytes int64) http.Handler {
	return &handler{
		store:          st,
		tokenHash:      sha256.Sum256([]byte(token)),
		maxRecordBytes: maxRecordBytes,
	}
}

var uidPattern = regexp.MustCompile(`^[1-9][0-9]{0,17}$`)

// The path is routed by hand rather than through http.ServeMux: the mux
// redirects paths containing "..", and this API answers every malformed
// identifier with 400.
func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/healthz" {
		if !allowMethod(w, r, http.MethodGet) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}

	// Compare digests so the comparison takes the same time whatever the
	// length or content of the presented token.
	presented, isBearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	presentedHash := sha256.Sum256([]byte(presented))
	if subtle.ConstantTimeCompare(presentedHash[:], h.tokenHash[:]) != 1 || !isBearer {
		writeError(w, http.StatusUnauthorized, "unauthorized", "A valid bearer token is required.")
		return
	}

	rest, ok := strings.CutPrefix(r.URL.EscapedPath(), "/v1/users/")
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "No such route.")
		return
	}
	segments := strings.Split(rest, "/")
	for i, segment := range segments {
		decoded, err := url.PathUnescape(segment)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_path", "The request path is not valid.")
			return
		}
		segments[i] = decoded
	}
	if !uidPattern.MatchString(segments[0]) {
		writeError(w, http.StatusBadRequest, "invalid_user_id", "The user id must be a positive decimal integer.")
		return
	}
	uid, _ := strconv.ParseInt(segments[0], 10, 64)
	if len(segments) < 2 {
		writeError(w, http.StatusNotFound, "not_found", "No such route.")
		return
	}

	switch resource := segments[1]; {
	case resource == "usage" && len(segments) == 2:
		if allowMethod(w, r, http.MethodGet) {
			h.usage(w, uid)
		}
	case resource == "records" && len(segments) == 3:
		if allowMethod(w, r, http.MethodGet) {
			h.listRecords(w, uid, segments[2])
		}
	case resource == "records" && len(segments) == 4:
		switch r.Method {
		case http.MethodPut:
			h.putRecord(w, r, uid, segments[2], segments[3])
		case http.MethodDelete:
			h.finishWrite(w, h.store.DeleteRecord(uid, segments[2], segments[3]))
		default:
			allowMethod(w, r, http.MethodPut, http.MethodDelete)
		}
	case resource == "records" && len(segments) > 4:
		// A record id with a slash in it.
		h.finishWrite(w, store.ErrInvalid)
	case resource == "blobs" && len(segments) == 3:
		switch r.Method {
		case http.MethodPut:
			h.putBlob(w, r, uid, segments[2])
		case http.MethodGet:
			h.getBlob(w, r, uid, segments[2])
		case http.MethodDelete:
			h.finishWrite(w, h.store.DeleteBlob(uid, segments[2]))
		default:
			allowMethod(w, r, http.MethodPut, http.MethodGet, http.MethodDelete)
		}
	case resource == "blobs" && len(segments) > 3:
		// A blob key with a slash in it.
		h.finishWrite(w, store.ErrInvalid)
	default:
		writeError(w, http.StatusNotFound, "not_found", "No such route.")
	}
}

func (h *handler) usage(w http.ResponseWriter, uid int64) {
	used, err := h.store.Usage(uid)
	if err != nil {
		h.finishWrite(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"bytes": used, "limit": h.store.QuotaBytes()})
}

func (h *handler) listRecords(w http.ResponseWriter, uid int64, collection string) {
	// Nothing reaches the client until the first record is written, so an
	// error before that still gets a proper status.
	out := &lazyJSONWriter{w: w}
	err := h.store.WriteRecords(out, uid, collection)
	if err == nil {
		return
	}
	if !out.started {
		h.finishWrite(w, err)
		return
	}
	log.Printf("list records: user=%d collection=%s: %v", uid, collection, err)
	// The body is already partly sent; drop the connection so the gateway
	// does not take a truncated document for a complete one.
	panic(http.ErrAbortHandler)
}

// lazyJSONWriter sends the 200 JSON header with the first write.
type lazyJSONWriter struct {
	w       http.ResponseWriter
	started bool
}

func (l *lazyJSONWriter) Write(p []byte) (int, error) {
	if !l.started {
		l.started = true
		l.w.Header().Set("Content-Type", "application/json")
		l.w.WriteHeader(http.StatusOK)
	}
	return l.w.Write(p)
}

func (h *handler) putRecord(w http.ResponseWriter, r *http.Request, uid int64, collection, id string) {
	if r.ContentLength > h.maxRecordBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "record_too_large", "The record is larger than the record size limit.")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, h.maxRecordBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "record_too_large", "The record is larger than the record size limit.")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_body", "The request body could not be read.")
		return
	}
	if !json.Valid(data) || !bytes.HasPrefix(bytes.TrimLeft(data, " \t\r\n"), []byte("{")) {
		writeError(w, http.StatusBadRequest, "invalid_json", "The record must be one JSON object.")
		return
	}
	h.finishWrite(w, h.store.PutRecord(uid, collection, id, data))
}

func (h *handler) putBlob(w http.ResponseWriter, r *http.Request, uid int64, key string) {
	if !store.ValidName(key) {
		h.finishWrite(w, store.ErrInvalid)
		return
	}
	mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	kind, subtype, _ := strings.Cut(mediaType, "/")
	if err != nil || subtype == "" || (kind != "image" && kind != "video" && kind != "audio") {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Only image, video and audio blobs are accepted.")
		return
	}
	if formatted := mime.FormatMediaType(mediaType, params); formatted != "" && len(formatted) < 256 {
		mediaType = formatted
	}
	h.finishWrite(w, h.store.PutBlob(uid, key, mediaType, r.Body, r.ContentLength))
}

func (h *handler) getBlob(w http.ResponseWriter, r *http.Request, uid int64, key string) {
	blob, err := h.store.OpenBlob(uid, key)
	if err != nil {
		h.finishWrite(w, err)
		return
	}
	defer blob.Close()
	w.Header().Set("Content-Type", blob.MediaType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// A blob file is replaced whole, never rewritten, so its write time and
	// size name one version. Last-Modified alone has one-second resolution.
	w.Header().Set("ETag", `"`+strconv.FormatInt(blob.ModTime.UnixNano(), 36)+"-"+strconv.FormatInt(blob.Content.Size(), 36)+`"`)
	http.ServeContent(w, r, "", blob.ModTime, blob.Content)
}

// finishWrite answers 204 for a nil error and the matching error otherwise.
func (h *handler) finishWrite(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, store.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_identifier", "The collection, record id or blob key is not valid.")
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "The blob does not exist.")
	case errors.Is(err, store.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "blob_too_large", "The blob is larger than the blob size limit.")
	case errors.Is(err, store.ErrQuotaExceeded):
		writeError(w, http.StatusInsufficientStorage, "quota_exceeded", "The user's storage quota is exceeded.")
	default:
		log.Printf("storage error: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "The storage service failed to complete the request.")
	}
}

func allowMethod(w http.ResponseWriter, r *http.Request, methods ...string) bool {
	if slices.Contains(methods, r.Method) {
		return true
	}
	w.Header().Set("Allow", strings.Join(methods, ", "))
	writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "The method is not allowed for this route.")
	return false
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]map[string]string{"error": {"code": code, "message": message}})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}
