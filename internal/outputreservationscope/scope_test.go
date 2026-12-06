package outputreservationscope

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/types"
)

func TestParseRejectsInsteadOfPartiallyEnabling(t *testing.T) {
	tooMany := make([]string, maxEntries+1)
	for i := range tooMany {
		tooMany[i] = strconv.Itoa(i+1) + ":chat"
	}
	for _, raw := range []string{
		"7:chat,8:gemini", "7:chat,7:chat", "7:chat,", "7:chat, ",
		"7", "0:chat", "07:chat", "-7:chat", "+7:chat", " 7:chat",
		"*:chat", "7:*", "7:CHAT", "7:chat:responses", "7:/v1/chat/completions",
		"7:chat\n", "７:chat", "999999999999999999999999999999:chat",
		strings.Join(tooMany, ","), strings.Repeat("x", maxBytes+1),
	} {
		scope, err := Parse(raw)
		if !errors.Is(err, ErrInvalidTargets) {
			t.Errorf("invalid fixture did not return bounded error")
		}
		if mode, selected := scope.Select("off", 7, Chat); mode != "off" || selected {
			t.Errorf("invalid fixture enabled a prefix target")
		}
	}
}

func TestSelectIsAnExactPairAndDoesNotOverrideGlobalModes(t *testing.T) {
	scope, err := Parse("7:chat,7:responses,18:claude")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, global, wantMode string
		id                     int
		endpoint               Endpoint
		selected               bool
	}{
		{"implicit off eligible", "", "enforce", 7, Chat, true},
		{"explicit off eligible", "off", "enforce", 7, Responses, true},
		{"another endpoint", "off", "off", 7, Claude, false},
		{"another account", "off", "off", 17, Chat, false},
		{"not a cross product", "off", "off", 18, Chat, false},
		{"claude pair", "off", "enforce", 18, Claude, true},
		{"unknown endpoint", "off", "off", 7, "", false},
		{"unauthenticated", "off", "off", 0, Chat, false},
		{"observe unchanged for matching account", "observe", "observe", 7, Chat, false},
		{"enforce unchanged for unmatched account", "enforce", "enforce", 17, Chat, false},
		{"invalid global behavior unchanged", "unknown", "unknown", 7, Chat, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mode, selected := scope.Select(tc.global, tc.id, tc.endpoint)
			if mode != tc.wantMode || selected != tc.selected {
				t.Errorf("mode=%q selected=%v, want mode=%q selected=%v", mode, selected, tc.wantMode, tc.selected)
			}
		})
	}
	empty, err := Parse("")
	if err != nil {
		t.Fatal(err)
	}
	if mode, selected := empty.Select("", 7, Chat); mode != "" || selected {
		t.Fatalf("empty config selected mode=%q selected=%v", mode, selected)
	}
}

func TestEndpointForIngressRequiresMethodExactRegisteredRouteAndFormat(t *testing.T) {
	for _, tc := range []struct {
		method, route string
		format        types.RelayFormat
		want          Endpoint
	}{
		{"POST", "/v1/chat/completions", "openai", Chat},
		{"POST", "/v1/responses", "openai_responses", Responses},
		{"POST", "/v1/messages", "claude", Claude},
		{"GET", "/v1/responses", "openai_responses", ""},
		{"POST", "/v1/chat/completions/", "openai", ""},
		{"POST", "/v1/responses/compact", "openai_responses", ""},
		{"POST", "/v1/messages/count_tokens", "claude", ""},
		{"POST", "/pg/chat/completions", "openai", ""},
		{"POST", "/api/user/playground/chat", "openai", ""},
		{"POST", "/v1/completions", "openai", ""},
		{"POST", "/v1/chat/completions", "claude", ""},
		{"POST", "/v1/responses", "openai", ""},
		{"POST", "", "openai", ""},
	} {
		if result := EndpointForIngress(tc.method, tc.route, tc.format); result != tc.want {
			t.Errorf("%s %s (%s): got %q, want %q", tc.method, tc.route, tc.format, result, tc.want)
		}
	}
}
