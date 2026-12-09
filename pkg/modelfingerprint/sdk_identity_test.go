package modelfingerprint

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The gateway and daemon are separate Go modules. Read the daemon's actual
// advertised identity instead of copying the gateway constant into its fixture.
func TestClientAndServiceSDKIdentity(t *testing.T) {
	serviceFile := filepath.Join("..", "..", "tools", "fingerprint-service", "fingerprint.go")
	source, err := parser.ParseFile(token.NewFileSet(), serviceFile, nil, 0)
	require.NoError(t, err)
	var serviceSDKCommit string
	declarations := 0
	for _, declaration := range source.Decls {
		group, ok := declaration.(*ast.GenDecl)
		if !ok || group.Tok != token.CONST {
			continue
		}
		for _, specification := range group.Specs {
			value, ok := specification.(*ast.ValueSpec)
			require.True(t, ok)
			for i, name := range value.Names {
				if name.Name != "SDKCommit" {
					continue
				}
				require.Greater(t, len(value.Values), i, "the daemon must declare its SDK identity explicitly")
				literal, ok := value.Values[i].(*ast.BasicLit)
				require.True(t, ok, "the daemon SDK identity must be a pinned string")
				require.Equal(t, token.STRING, literal.Kind)
				serviceSDKCommit, err = strconv.Unquote(literal.Value)
				require.NoError(t, err)
				declarations++
			}
		}
	}
	require.Equal(t, 1, declarations, "the daemon must advertise exactly one SDK identity")
	require.Regexp(t, "^[0-9a-f]{40}$", serviceSDKCommit)
	require.Equal(t, serviceSDKCommit, SDKCommit, "upgrade the gateway and independent scoring service together")

	samples := testSamples()
	want := testResult(samples, true)
	want.SDKCommit = serviceSDKCommit
	testService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/ready":
			assert.Equal(t, http.MethodGet, r.Method)
			health := testHealth()
			health["sdk_commit"] = serviceSDKCommit
			writeTestJSON(t, w, health)
		case "/v1/analyze":
			assert.Equal(t, http.MethodPost, r.Method)
			writeTestJSON(t, w, want)
		default:
			t.Errorf("unexpected scoring service path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	require.NoError(t, Ready(), "the gateway must accept the independently declared daemon identity")
	got, err := Analyze(samples, true)
	require.NoError(t, err)
	assert.Equal(t, want, got)
}
