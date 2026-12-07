//go:build scoped_chat_pg_base_source_qa

package main

import "testing"

// These tests are pure string contracts. They never run the renderer, compile
// a DB target, start a server, obtain credentials, or execute SQL.
func TestNormalizeCreateSource(t *testing.T) {
	const table = `CREATE TABLE "public"."tokens" ("id" bigserial,"key" varchar(128),PRIMARY KEY ("id"))`
	for _, tc := range []struct{ name, input, want string }{
		{"original_table", table, table},
		{"ordinary_index", `CREATE INDEX IF NOT EXISTS "idx_tokens_user_id" ON "public"."tokens" ("user_id")`, `CREATE INDEX "idx_tokens_user_id" ON "public"."tokens" ("user_id")`},
		{"unique_order_preserved", `CREATE UNIQUE INDEX IF NOT EXISTS "idx_tokens_key" ON "public"."tokens" ("key","id")`, `CREATE UNIQUE INDEX "idx_tokens_key" ON "public"."tokens" ("key","id")`},
		{"conditional_table", `CREATE TABLE IF NOT EXISTS "public"."tokens" ("id" bigint)`, ""},
		{"foreign_table", `CREATE TABLE "public"."users" ("id" bigint)`, ""},
		{"unexpected_keyword_case", `CREATE INDEX if not exists "idx_tokens_key" ON "public"."tokens" ("key")`, ""},
		{"unexpected_nonconditional_input", `CREATE INDEX "idx_tokens_key" ON "public"."tokens" ("key")`, ""},
		{"concurrent_index", `CREATE INDEX CONCURRENTLY IF NOT EXISTS "idx_tokens_key" ON "public"."tokens" ("key")`, ""},
		{"different_schema", `CREATE INDEX IF NOT EXISTS "idx_tokens_key" ON "other"."tokens" ("key")`, ""},
		{"different_relation", `CREATE INDEX IF NOT EXISTS "idx_tokens_key" ON "public"."users" ("key")`, ""},
		{"schema_qualified_index_name", `CREATE INDEX IF NOT EXISTS "public"."idx_tokens_key" ON "public"."tokens" ("key")`, ""},
		{"conditional_tail", `CREATE INDEX IF NOT EXISTS "idx_tokens_key" ON "public"."tokens" ("key") IF NOT EXISTS`, ""},
		{"predicate", `CREATE INDEX IF NOT EXISTS "idx_tokens_key" ON "public"."tokens" ("key") WHERE "key" IS NOT NULL`, ""},
		{"operator_class", `CREATE INDEX IF NOT EXISTS "idx_tokens_key" ON "public"."tokens" ("key" text_pattern_ops)`, ""},
		{"comment", `CREATE INDEX /* source */ IF NOT EXISTS "idx_tokens_key" ON "public"."tokens" ("key")`, ""},
		{"multiple_statements", table + `; CREATE TABLE "public"."other" ("id" bigint)`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeCreateSource(tc.input, "tokens")
			if got != tc.want || (err == nil) != (tc.want != "") {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}
