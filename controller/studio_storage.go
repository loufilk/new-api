package controller

import (
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

// The studio storage routes forward a signed-in user's studio records and
// media blobs to the storage service. The browser never reaches that service
// or sees its token: the upstream URL is built here from the authenticated
// user id and from path parameters that passed the service's own naming
// rules, and only a fixed set of headers crosses in either direction.

var studioStorageCollections = []string{"assets", "canvases", "tasks", "notifications", "preferences"}

var studioStorageNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

// studioStorageClient has no overall timeout, which would cut a large blob
// transfer; it bounds connecting and the wait for response headers instead.
// Redirects are not followed: the service never redirects, and following one
// would send the token wherever it points.
var studioStorageClient = &http.Client{
	Transport: &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 2 * time.Minute,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   32,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func validStudioStorageName(name string) bool {
	return studioStorageNamePattern.MatchString(name) && name != "." && name != ".."
}

func studioStorageError(c *gin.Context, status int, code, message string) {
	common.ApiErrorStatus(c, status, errors.New(message), gin.H{"code": code})
}

func studioStorageInvalidName(c *gin.Context) {
	studioStorageError(c, http.StatusBadRequest, "studio_storage_invalid_name", "Invalid collection, record id or blob key")
}

// GetStudioStorageStatus tells the studio whether to keep its data on the
// server or in the browser.
func GetStudioStorageStatus(c *gin.Context) {
	common.ApiSuccess(c, gin.H{
		"enabled": common.StudioStorageEnabled(),
	})
}

// RequireStudioStorage answers 503 on every forwarding route while the
// gateway has no storage service configured.
func RequireStudioStorage(c *gin.Context) {
	if !common.StudioStorageEnabled() {
		studioStorageError(c, http.StatusServiceUnavailable, "studio_storage_disabled", "Studio storage is not configured")
		c.Abort()
		return
	}
	c.Next()
}

// studioStorageRecordResource returns the storage path of the collection the
// route names, or of one record in it when the route has an id. It answers
// the request and reports false when either name is not acceptable.
func studioStorageRecordResource(c *gin.Context) (string, bool) {
	collection := c.Param("collection")
	id, hasID := c.Params.Get("id")
	if !slices.Contains(studioStorageCollections, collection) || (hasID && !validStudioStorageName(id)) {
		studioStorageInvalidName(c)
		return "", false
	}
	if !hasID {
		return "/records/" + collection, true
	}
	return "/records/" + collection + "/" + id, true
}

func ListStudioStorageRecords(c *gin.Context) {
	resource, ok := studioStorageRecordResource(c)
	if !ok {
		return
	}
	forwardStudioStorage(c, resource, nil, 0)
}

func PutStudioStorageRecord(c *gin.Context) {
	resource, ok := studioStorageRecordResource(c)
	if !ok {
		return
	}
	// A record is small, so it is read whole and the cap is settled here
	// before anything is sent upstream.
	limit := int64(common.StudioStorageMaxRecordBytes)
	var record []byte
	var err error
	if c.Request.ContentLength <= limit {
		record, err = io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, limit))
	}
	var tooLarge *http.MaxBytesError
	if c.Request.ContentLength > limit || errors.As(err, &tooLarge) {
		studioStorageError(c, http.StatusRequestEntityTooLarge, "studio_storage_record_too_large", "The record is too large")
		return
	}
	if err != nil {
		studioStorageError(c, http.StatusBadRequest, "studio_storage_invalid_body", "The request body could not be read")
		return
	}
	forwardStudioStorage(c, resource, bytes.NewReader(record), int64(len(record)))
}

func DeleteStudioStorageRecord(c *gin.Context) {
	resource, ok := studioStorageRecordResource(c)
	if !ok {
		return
	}
	forwardStudioStorage(c, resource, nil, 0)
}

// PutStudioStorageBlob streams the upload; the service enforces the blob size
// limit and the user's quota while it reads.
func PutStudioStorageBlob(c *gin.Context) {
	key := c.Param("key")
	if !validStudioStorageName(key) {
		studioStorageInvalidName(c)
		return
	}
	forwardStudioStorage(c, "/blobs/"+key, c.Request.Body, c.Request.ContentLength)
}

func GetStudioStorageBlob(c *gin.Context) {
	key := c.Param("key")
	if !validStudioStorageName(key) {
		studioStorageInvalidName(c)
		return
	}
	// Blobs are user uploads served from the dashboard origin. An SVG opened
	// directly must not run script there.
	c.Header("Content-Security-Policy", "sandbox; default-src 'none'")
	forwardStudioStorage(c, "/blobs/"+key, nil, 0)
}

func DeleteStudioStorageBlob(c *gin.Context) {
	key := c.Param("key")
	if !validStudioStorageName(key) {
		studioStorageInvalidName(c)
		return
	}
	forwardStudioStorage(c, "/blobs/"+key, nil, 0)
}

func GetStudioStorageUsage(c *gin.Context) {
	forwardStudioStorage(c, "/usage", nil, 0)
}

// forwardStudioStorage sends the request to the authenticated user's part of
// the storage service and streams the answer back. resource is the path below
// the user and must be built from validated names only. body is nil for a
// request without one; contentLength is negative when the length is unknown.
func forwardStudioStorage(c *gin.Context, resource string, body io.Reader, contentLength int64) {
	userID := c.GetInt("id")
	if userID <= 0 {
		studioStorageError(c, http.StatusUnauthorized, "studio_storage_unauthenticated", "Unauthorized")
		return
	}
	target := common.StudioStorageURL + "/v1/users/" + strconv.Itoa(userID) + resource
	req, err := http.NewRequestWithContext(c.Request.Context(), c.Request.Method, target, body)
	if err != nil {
		common.SysError(common.LogText("studio storage request could not be built: user_id=%d method=%s", userID, c.Request.Method))
		studioStorageError(c, http.StatusBadGateway, "studio_storage_unavailable", "Studio storage is unavailable")
		return
	}
	if body != nil {
		req.ContentLength = contentLength
	}
	req.Header.Set("Authorization", "Bearer "+common.StudioStorageToken)
	forwarded := []string{"Content-Type", "Range"}
	// The browser may keep a blob it read but asks before each reuse, so an
	// unchanged one costs a 304 instead of a download. If-Range goes with
	// Range: without it a resumed read could join two versions of a blob.
	blobRead := c.Request.Method == http.MethodGet && strings.HasPrefix(resource, "/blobs/")
	if blobRead {
		forwarded = append(forwarded, "If-None-Match", "If-Modified-Since", "If-Range")
	}
	for _, name := range forwarded {
		if value := c.GetHeader(name); value != "" {
			req.Header.Set(name, value)
		}
	}

	resp, err := studioStorageClient.Do(req)
	if err != nil {
		if c.Request.Context().Err() != nil {
			// The browser went away; there is nobody to answer.
			c.Abort()
			return
		}
		// Log the cause without the request URL.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		common.SysError(common.LogText("studio storage request failed: user_id=%d method=%s err=%v", userID, c.Request.Method, err))
		studioStorageError(c, http.StatusBadGateway, "studio_storage_unavailable", "Studio storage is unavailable")
		return
	}
	defer resp.Body.Close()

	// A redirect or an authentication failure is about the gateway's own
	// configuration. Passing 401 through would look like an expired session
	// to the dashboard. A 304 is the answer to a blob revalidation.
	notModified := blobRead && resp.StatusCode == http.StatusNotModified
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden ||
		(resp.StatusCode >= 300 && resp.StatusCode < 400 && !notModified) {
		common.SysError(common.LogText("studio storage refused the gateway: user_id=%d method=%s status=%d", userID, c.Request.Method, resp.StatusCode))
		studioStorageError(c, http.StatusBadGateway, "studio_storage_unavailable", "Studio storage is unavailable")
		return
	}

	for _, name := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "ETag", "Last-Modified"} {
		if value := resp.Header.Get(name); value != "" {
			c.Header(name, value)
		}
	}
	// Only a blob itself is kept by the browser; records, usage and errors are not.
	if blobRead && (notModified || resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent) {
		c.Header("Cache-Control", "private, no-cache")
	} else {
		c.Header("Cache-Control", "private, no-store")
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Status(resp.StatusCode)
	c.Writer.WriteHeaderNow()
	// The status is already sent, so a failure from here on can only end the
	// body early; Content-Length tells the browser a blob is incomplete.
	_, _ = io.Copy(c.Writer, resp.Body)
}
