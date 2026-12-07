// Package outputreservationscope selects the optional bounded text-reservation
// pilot. It does not certify a billable bound, reserve funds, or change prices.
package outputreservationscope

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/types"
)

const EnvKey = "BILLING_TEXT_OUTPUT_RESERVATION_TARGETS"

const (
	maxEntries = 128
	maxBytes   = 4096
)

// Endpoint identifies an exact ingress route and its server-selected protocol.
type Endpoint string

const (
	Chat      Endpoint = "chat"
	Responses Endpoint = "responses"
	Claude    Endpoint = "claude"
)

type target struct {
	account  int
	endpoint Endpoint
}

// Scope is immutable after Parse. Its zero value selects no request.
type Scope struct {
	targets map[target]struct{}
}

// ErrInvalidTargets deliberately contains no tokens or account identifiers.
var ErrInvalidTargets = errors.New(EnvKey + ": expected at most 128 distinct positive-account:chat|responses|claude entries, comma-separated")

// Parse accepts an empty value or explicit account/endpoint pairs. It rejects
// wildcard accounts/paths, independent account and endpoint lists, aliases,
// leading zeroes, duplicate entries, and partial parses.
func Parse(raw string) (Scope, error) {
	if raw == "" {
		return Scope{}, nil
	}
	if len(raw) > maxBytes {
		return Scope{}, ErrInvalidTargets
	}
	entries := strings.Split(raw, ",")
	if len(entries) > maxEntries {
		return Scope{}, ErrInvalidTargets
	}
	s := Scope{targets: make(map[target]struct{}, len(entries))}
	for _, entry := range entries {
		account, endpoint, ok := strings.Cut(entry, ":")
		if !ok || account == "" || account[0] == '0' {
			return Scope{}, ErrInvalidTargets
		}
		for i := range len(account) {
			if account[i] < '0' || account[i] > '9' {
				return Scope{}, ErrInvalidTargets
			}
		}
		id, err := strconv.Atoi(account)
		if err != nil || id <= 0 {
			return Scope{}, ErrInvalidTargets
		}
		e := Endpoint(endpoint)
		switch e {
		case Chat, Responses, Claude:
		default:
			return Scope{}, ErrInvalidTargets
		}
		t := target{id, e}
		if _, duplicate := s.targets[t]; duplicate {
			return Scope{}, ErrInvalidTargets
		}
		s.targets[t] = struct{}{}
	}
	return s, nil
}

// EndpointForIngress is given the registered route pattern and server-chosen
// relay format, never a model name, forwarded path, header, or payload field.
// A shared prefix (playground, compaction, WebSocket, diagnostics) is not enough.
func EndpointForIngress(method, route string, format types.RelayFormat) Endpoint {
	if method != http.MethodPost {
		return ""
	}
	switch {
	case route == "/v1/chat/completions" && format == types.RelayFormatOpenAI:
		return Chat
	case route == "/v1/responses" && format == types.RelayFormatOpenAIResponses:
		return Responses
	case route == "/v1/messages" && format == types.RelayFormatClaude:
		return Claude
	default:
		return ""
	}
}

// Select only changes the global off/empty path. Existing global observe and
// enforce modes, including any existing invalid mode, keep their exact
// semantics. selected is eligibility, NOT successful reservation: a caller
// must run the existing enforce checks, reject unsupported requests, and pin
// the chosen mode across all attempts for this request.
func (s Scope) Select(globalMode string, authenticatedAccount int, endpoint Endpoint) (mode string, selected bool) {
	if globalMode != "" && globalMode != "off" {
		return globalMode, false
	}
	if _, ok := s.targets[target{authenticatedAccount, endpoint}]; ok {
		return "enforce", true
	}
	return globalMode, false
}
