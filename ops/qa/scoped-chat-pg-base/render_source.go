//go:build scoped_chat_pg_base_source_qa

// This command renders fixed schema SOURCE only. It has no database target,
// installer authority, SQL execution, subprocess, listener, or network API.
// Its output is a JSON review artifact, deliberately not a psql input file.
package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

//go:embed source-manifest.json
var sourceManifest []byte

var errRender = errors.New("fixed scoped PostgreSQL schema source render refused")

type manifest struct {
	Format             string            `json:"format"`
	SourceCommit       string            `json:"source_commit"`
	PostgresVersionNum string            `json:"postgres_version_num"`
	GoVersion          string            `json:"go_version"`
	Dependencies       map[string]string `json:"dependencies"`
	SHA256             map[string]string `json:"sha256"`
}

type relationSource struct {
	Relation string   `json:"relation"`
	Model    string   `json:"model"`
	DDL      []string `json:"ddl"`
}

type artifact struct {
	Kind              string           `json:"kind"`
	ExecutedSQL       bool             `json:"executed_sql"`
	QualifiedDatabase bool             `json:"qualified_database"`
	Source            manifest         `json:"source"`
	Base              []relationSource `json:"base"`
	Interception      relationSource   `json:"external_only_extension"`
	DispatchDDL       string           `json:"dispatch_ddl_source"`
	OptionsRowLockDDL string           `json:"options_row_lock_ddl"`
	GuardBody         string           `json:"guard_prosrc"`
	GuardSHA256       string           `json:"guard_prosrc_sha256"`
}

// Not a mock database returning invented query results. EVERY database method
// panics before doing anything. Even accidental loss of DryRun cannot execute
// SQL or open a connection. A renderer error produces no partial artifact.
type noDatabase struct{}

func (noDatabase) PrepareContext(context.Context, string) (*sql.Stmt, error) {
	panic(errRender)
}
func (noDatabase) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	panic(errRender)
}
func (noDatabase) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	panic(errRender)
}
func (noDatabase) QueryRowContext(context.Context, string, ...any) *sql.Row {
	panic(errRender)
}

// Plain, single-table btree indexes are the only index shape of the locked
// models. Pinned postgres CreateIndex adds IF NOT EXISTS even for these.
// Permit only its exact grammar, preserving the approved tail byte-for-byte.
var sourceIndexTail = regexp.MustCompile(`^"[a-z_][a-z0-9_]*" ON "public"\."([a-z_][a-z0-9_]*)" \("[a-z_][a-z0-9_]*"(,"[a-z_][a-z0-9_]*")*\)$`)
var sourceConditional = regexp.MustCompile(`(?i)\bIF[[:space:]]+(NOT[[:space:]]+)?EXISTS\b`)

// A fixture-only inert column gives the original options FOR SHARE its
// required minimum UPDATE permission without allowing policy value changes.
// It is not included in the exact original model CREATE TABLE output.
const optionsRowLockDDL = `ALTER TABLE public.options ADD COLUMN qa_row_lock boolean CONSTRAINT scoped_chat_qa_row_lock_null CHECK (qa_row_lock IS NULL)`

func normalizeCreateSource(s, relation string) (string, error) {
	if len(s) == 0 || len(s) > 65536 || strings.ContainsAny(s, ";\r\n\x00") ||
		strings.Contains(s, "--") || strings.Contains(s, "/*") {
		return "", errRender
	}
	if strings.HasPrefix(s, `CREATE TABLE "public"."`+relation+`" (`) && strings.HasSuffix(s, ")") && !sourceConditional.MatchString(s) {
		return s, nil
	}
	// Do not replace matching tokens elsewhere in the statement. Options,
	// expressions, predicates and unexpected targets require new review.
	for _, prefix := range []string{"CREATE INDEX ", "CREATE UNIQUE INDEX "} {
		tail, found := strings.CutPrefix(s, prefix+"IF NOT EXISTS ")
		if !found {
			continue
		}
		parts := sourceIndexTail.FindStringSubmatch(tail)
		if parts == nil || parts[1] != relation {
			return "", errRender
		}
		return prefix + tail, nil
	}
	return "", errRender
}

type sourceLog struct {
	relation   string
	statements []string
}

func (l *sourceLog) LogMode(logger.LogLevel) logger.Interface { return l }
func (*sourceLog) Info(context.Context, string, ...any)       {}
func (*sourceLog) Warn(context.Context, string, ...any)       { panic(errRender) }
func (*sourceLog) Error(context.Context, string, ...any)      { panic(errRender) }
func (l *sourceLog) Trace(_ context.Context, _ time.Time, statement func() (string, int64), err error) {
	if err != nil || len(l.statements) >= 64 {
		panic(errRender)
	}
	raw, _ := statement()
	s, normalizeErr := normalizeCreateSource(raw, l.relation)
	if normalizeErr != nil {
		panic(errRender)
	}
	l.statements = append(l.statements, s)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, errRender.Error())
		os.Exit(2)
	}
}

func run() (err error) {
	defer func() {
		if recover() != nil {
			err = errRender
		}
	}()
	if len(os.Args) != 2 || os.Args[1] != "--render-source-only" {
		return errRender
	}
	// Refuse a DB-bearing shell even though this program cannot connect. This
	// catches accidental use inside the application/container environment.
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "PG") || strings.Contains(key, "DSN") || key == "DATABASE_URL" ||
			strings.HasPrefix(key, "REDIS_") || strings.HasPrefix(key, "TEST_SCOPED_CHAT_") || key == "GOFLAGS" {
			return errRender
		}
	}
	var locked manifest
	if common.Unmarshal(sourceManifest, &locked) != nil || len(locked.SHA256) != 24 ||
		locked.Format != "newapi-scoped-original-pg-base-source-v1" || locked.PostgresVersionNum != "180006" ||
		runtime.Version() != locked.GoVersion {
		return errRender
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return errRender
	}
	for name, version := range locked.Dependencies {
		found := false
		for _, dep := range info.Deps {
			if dep.Path == name {
				found = dep.Version == version && dep.Replace == nil
			}
		}
		if !found {
			return errRender
		}
	}
	root, err := os.Getwd()
	if err != nil {
		return errRender
	}
	files := make(map[string][]byte, len(locked.SHA256))
	for path, expected := range locked.SHA256 {
		// All names come from embedded review source, not CLI or environment.
		if filepath.IsAbs(path) || filepath.Clean(path) != path || strings.Contains(path, "..") {
			return errRender
		}
		full := filepath.Join(root, path)
		resolved, resolveErr := filepath.EvalSymlinks(full)
		stat, statErr := os.Stat(full)
		if resolveErr != nil || resolved != full || statErr != nil || !stat.Mode().IsRegular() || stat.Size() > 2<<20 {
			return errRender
		}
		data, readErr := os.ReadFile(full)
		if readErr != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != expected {
			return errRender
		}
		files[path] = data
	}
	guardFile, err := parser.ParseFile(token.NewFileSet(), "guard.go", files["model/scoped_chat_claim_isolation.go"], 0)
	if err != nil {
		return errRender
	}
	guard := ""
	for _, decl := range guardFile.Decls {
		general, ok := decl.(*ast.GenDecl)
		if !ok || general.Tok != token.CONST {
			continue
		}
		for _, spec := range general.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if !ok || len(value.Names) != 1 || value.Names[0].Name != "scopedChatWriterGuardBody" || len(value.Values) != 1 {
				continue
			}
			literal, ok := value.Values[0].(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING || guard != "" {
				return errRender
			}
			guard, err = strconv.Unquote(literal.Value)
			if err != nil {
				return errRender
			}
		}
	}
	if len(guard) == 0 || len(guard) > 8192 {
		return errRender
	}
	out := artifact{Kind: "review-only-not-an-installer", Source: locked,
		DispatchDDL:       string(files["model/scoped_chat_dispatch_schema.sql"]),
		OptionsRowLockDDL: optionsRowLockDDL,
		GuardBody:         guard, GuardSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(guard)))}
	// Fixed order; no user-selected model, plugin registry or main migration.
	// All GORM defaults, indexes, naming and serial sequences come from the
	// ORIGINAL structs and pinned driver. Never hand-infer column types.
	for _, item := range []struct {
		relation, name string
		value          any
	}{
		{"users", "User", &model.User{}},
		{"tokens", "Token", &model.Token{}},
		{"channels", "Channel", &model.Channel{}},
		{"options", "Option", &model.Option{}},
		{"billing_finalizations", "BillingFinalization", &model.BillingFinalization{}},
		{"balance_ledger_operations", "BalanceLedgerOperation", &model.BalanceLedgerOperation{}},
		{"balance_ledger", "BalanceLedger", &model.BalanceLedger{}},
		{"bonus_source_lots", "BonusSourceLot", &model.BonusSourceLot{}},
		{"bonus_source_states", "BonusSourceState", &model.BonusSourceState{}},
		{"bonus_source_accounts", "BonusSourceAccount", &model.BonusSourceAccount{}},
		{"user_call_interceptions", "UserCallInterception", &model.UserCallInterception{}},
	} {
		capture := &sourceLog{relation: item.relation}
		db, openErr := gorm.Open(postgres.New(postgres.Config{Conn: noDatabase{}, PreferSimpleProtocol: true}),
			&gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true, Logger: capture})
		if openErr != nil || db == nil || !db.DryRun {
			return errRender
		}
		if err := db.Table("public." + item.relation).Migrator().CreateTable(item.value); err != nil || len(capture.statements) == 0 {
			return errRender
		}
		if !strings.HasPrefix(capture.statements[0], `CREATE TABLE "public"."`+item.relation+`" (`) {
			return errRender
		}
		for _, statement := range capture.statements[1:] {
			if strings.HasPrefix(statement, "CREATE TABLE ") {
				return errRender
			}
		}
		// Preserve table-before-index order; eliminate map iteration ordering
		// from an otherwise identical source-only artifact.
		sort.Strings(capture.statements[1:])
		relation := relationSource{Relation: "public." + item.relation, Model: item.name, DDL: capture.statements}
		if item.relation == "user_call_interceptions" {
			out.Interception = relation
		} else {
			out.Base = append(out.Base, relation)
		}
	}
	data, err := common.Marshal(out)
	if err != nil || len(data) > 512<<10 {
		return errRender
	}
	_, err = os.Stdout.Write(append(data, '\n'))
	return err
}
