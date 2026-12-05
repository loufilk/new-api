package isolation

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// This is a source drift check, not discovery of live workers. It doesn't
// import the application, execute scanned code, or open a network connection.
func TestDeclaredWorkerOwnershipMatchesRegistrationSource(t *testing.T) {
	raw, err := os.ReadFile("worker-ownership.tsv")
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join("..", "..", "..")
	scopes := map[string]bool{}
	total := 0
	for line := range strings.SplitSeq(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		if len(fields) < 3 || !filepath.IsLocal(fields[0]) {
			t.Fatalf("invalid worker inventory row %q", line)
		}
		path, function := fields[0], fields[1]
		scope := path + ":" + function
		if scopes[scope] {
			t.Fatalf("duplicate scope %s", scope)
		}
		scopes[scope] = true
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, path), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		var body *ast.BlockStmt
		for _, decl := range f.Decls {
			if fun, ok := decl.(*ast.FuncDecl); ok && fun.Name.Name == function {
				if body != nil {
					t.Fatalf("ambiguous worker registration scope %s", scope)
				}
				body = fun.Body
			}
		}
		if body == nil {
			t.Fatalf("missing worker registration scope %s", scope)
		}
		got := map[string]bool{}
		isServiceStartup := scope == "service/runtime_workers.go:StartRuntimeWorkers"
		masterOnly := false
		for _, stmt := range body.List {
			if isServiceStartup && isLegacyWorkerReturn(stmt) {
				if masterOnly {
					t.Fatal("duplicate master-role return in service worker startup")
				}
				masterOnly = true
				continue
			}
			ast.Inspect(stmt, func(node ast.Node) bool {
				if _, nested := node.(*ast.FuncLit); nested {
					return false // callbacks are not direct registration statements
				}
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				arg := -1
				switch fn := call.Fun.(type) {
				case *ast.SelectorExpr:
					if fn.Sel.Name == "Go" {
						arg = 0
					}
				case *ast.Ident:
					if fn.Name == "startAccountingWorker" {
						arg = 1
					}
				}
				if arg < 0 {
					return true
				}
				if len(call.Args) <= arg {
					t.Fatalf("unrecognized registration shape in %s", scope)
				}
				lit, ok := call.Args[arg].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					t.Fatalf("non-literal registration name in %s; update the inventory extractor", scope)
				}
				name, err := strconv.Unquote(lit.Value)
				if _, duplicate := got[name]; err != nil || name == "" || duplicate {
					t.Fatalf("invalid/duplicate registration in %s", scope)
				}
				got[name] = masterOnly
				return true
			})
		}
		if isServiceStartup && !masterOnly {
			t.Fatal("service startup master-only gate not recognized")
		}
		for _, entry := range fields[2:] {
			name, class, ok := strings.Cut(entry, "=")
			if !ok || (class != "node-local" && class != "shared-durable" && class != "legacy-master" && class != "request-attached") {
				t.Fatalf("bad owner class in %s for %q", scope, entry)
			}
			isMaster, found := got[name]
			if !found || isMaster != (class == "legacy-master") {
				t.Fatalf("registration/legacy master placement drift in %s for %q", scope, name)
			}
			delete(got, name)
			total++
		}
		if len(got) != 0 {
			t.Fatalf("unclassified direct worker registrations in %s: %v", scope, got)
		}
	}
	if len(scopes) < 7 || total < 32 {
		t.Fatalf("worker inventory unexpectedly shrank: %d scopes, %d registrations", len(scopes), total)
	}
}

func isLegacyWorkerReturn(stmt ast.Stmt) bool {
	guard, ok := stmt.(*ast.IfStmt)
	if !ok || guard.Init != nil || guard.Else != nil || len(guard.Body.List) != 1 {
		return false
	}
	ret, ok := guard.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 0 {
		return false
	}
	negation, ok := guard.Cond.(*ast.UnaryExpr)
	if !ok || negation.Op != token.NOT {
		return false
	}
	flag, ok := negation.X.(*ast.SelectorExpr)
	if !ok || flag.Sel.Name != "IsMasterNode" {
		return false
	}
	pkg, ok := flag.X.(*ast.Ident)
	return ok && pkg.Name == "common"
}
