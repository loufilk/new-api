package isolation

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
)

// This source-only admission check is not imported by the application. It
// neither opens a process/listener nor authenticates a caller, proves that a
// database is isolated, or assigns any worker/DB permissions.
const (
	adminReadPilotRole    = "admin-read-pilot"
	adminReadPilotScope   = "isolated-rehearsal-only"
	adminReadHandlerScope = "github.com/QuantumNous/new-api/controller."
	// A change to the manifest, even with the same row count, requires a
	// separate review before it can widen this prototype's allowlist.
	reviewedAdminReadDigest = "eab1e9638c3cd45e4be4e8423386cfc791a0cd39125d38302c8eeda677afeca3"
)

//go:embed admin-read-routes.json
var reviewedAdminReads string

var (
	errAdminReadAdmission = errors.New("invalid isolated admin read admission")
	adminReadRevision     = regexp.MustCompile(`^[0-9a-f]{40}$`)
	adminReadLiteralPath  = regexp.MustCompile(`^/[A-Za-z0-9_/-]+$`)
	adminReadHandlerName  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)
)

type adminReadManifest struct {
	SourceRevision string `json:"source_revision"`
	Scope          string `json:"scope"`
	Routes         []struct {
		Method  string `json:"method"`
		Path    string `json:"path"`
		Handler string `json:"handler"`
	} `json:"routes"`
}

type adminReadAdmission struct {
	handlersByPath map[string]string
}

func newAdminReadAdmission(role, scope string) (adminReadAdmission, error) {
	if role != adminReadPilotRole || scope != adminReadPilotScope {
		return adminReadAdmission{}, errAdminReadAdmission
	}
	return readAdminReadAdmission(reviewedAdminReads)
}

func readAdminReadAdmission(raw string) (adminReadAdmission, error) {
	digest := sha256.Sum256([]byte(raw))
	if hex.EncodeToString(digest[:]) != reviewedAdminReadDigest {
		return adminReadAdmission{}, errAdminReadAdmission
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	var manifest adminReadManifest
	var trailing any
	if decoder.Decode(&manifest) != nil || decoder.Decode(&trailing) != io.EOF ||
		manifest.Scope != adminReadPilotScope || !adminReadRevision.MatchString(manifest.SourceRevision) || len(manifest.Routes) == 0 {
		return adminReadAdmission{}, errAdminReadAdmission
	}
	bound := make(map[string]string, len(manifest.Routes))
	for _, route := range manifest.Routes {
		if route.Method != http.MethodGet || !adminReadLiteralPath.MatchString(route.Path) || strings.Contains(route.Path, "//") ||
			!adminReadHandlerName.MatchString(route.Handler) || bound[route.Path] != "" {
			return adminReadAdmission{}, errAdminReadAdmission
		}
		bound[route.Path] = adminReadHandlerScope + route.Handler
	}
	return adminReadAdmission{handlersByPath: bound}, nil
}

// permits consumes the original, uncleaned RequestURI and the handler identity
// independently resolved from a trusted registered route (not from any HTTP
// header or user input). A future adapter must reject before redirects/fallback
// and still use the original auth/scope middleware. The query has no bearing
// on route admission and must pass through unchanged; this does not authorize
// the query or prove that any handler is free of ancillary writes.
func (p adminReadAdmission) permits(method, requestURI, registeredHandler string) bool {
	if method != http.MethodGet || strings.ContainsAny(requestURI, " \t\r\n\x00#") {
		return false
	}
	path, _, _ := strings.Cut(requestURI, "?")
	matched := p.handlersByPath[path]
	return matched != "" && matched == registeredHandler
}
