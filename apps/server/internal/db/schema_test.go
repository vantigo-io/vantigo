package db_test

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/vantigo-io/vantigo/server/internal/db"
	"github.com/vantigo-io/vantigo/server/internal/testdb"
)

// moduleSchemas are the PostgreSQL schemas owned by one module each. The
// platform schema is deliberately not one of these: internal/ratelimit
// reaches it from outside its own module, by design (Global Constraints).
var moduleSchemas = []string{"identity", "customers", "products", "energy", "communications", "projects", "time", "expenses", "invoices", "staff", "planning", "inventory", "orders", "manufacturing", "accounting", "purchasing", "knowledge", "calendar", "entra", "google", "meta", "assistant", "agents"}

// schemaOwnedFile is one migration or query file, with the module that owns
// it and its full text.
type schemaOwnedFile struct {
	path  string
	owner string
	body  string
}

// migrationOwner returns the module a migration belongs to, from its
// NNNNN_<module>_<name>.sql file name (00001_platform_init.sql is "platform").
func migrationOwner(name string) string {
	parts := strings.SplitN(strings.TrimSuffix(name, ".sql"), "_", 3)
	if len(parts) < 2 {
		return ""
	}
	return parts[1]
}

// collectSchemaOwnedFiles reads every embedded migration and every
// internal/*/queries/*.sql query file, alongside the module that owns each.
func collectSchemaOwnedFiles(t *testing.T) []schemaOwnedFile {
	t.Helper()
	var files []schemaOwnedFile

	entries, err := fs.ReadDir(db.MigrationsFS, "migrations")
	if err != nil {
		t.Fatalf("read migrations: %v", err)
	}
	for _, e := range entries {
		body, err := fs.ReadFile(db.MigrationsFS, "migrations/"+e.Name())
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		files = append(files, schemaOwnedFile{
			path:  "migrations/" + e.Name(),
			owner: migrationOwner(e.Name()),
			body:  string(body),
		})
	}

	// internal/db/schema_test.go runs from internal/db, so
	// internal/*/queries/*.sql is reached via "../*/queries/*.sql".
	queryFiles, err := filepath.Glob("../*/queries/*.sql")
	if err != nil {
		t.Fatalf("glob queries: %v", err)
	}
	for _, path := range queryFiles {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		// path == ../<module>/queries/<name>.sql: the owner is <module>.
		parts := strings.Split(filepath.ToSlash(path), "/")
		if len(parts) < 3 {
			t.Fatalf("unexpected query path shape: %s", path)
		}
		owner := parts[len(parts)-3]
		files = append(files, schemaOwnedFile{path: path, owner: owner, body: string(body)})
	}

	return files
}

// schemaReference matches schema as SQL qualifies a name with it: the whole
// word, then a dot, then the start of an identifier — in any case, with the
// schema or the name double-quoted or not, and with whitespace around the
// dot, since Postgres accepts every one of those spellings. The word boundary
// and the identifier keep an English word that happens to name a schema from
// counting ("SELECT runtime.x"); comments, where "time" ends sentences and
// prefixes Go types, are stripped before it runs (sqlComments).
func schemaReference(schema string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)(^|[^a-z0-9_])"?` + regexp.QuoteMeta(schema) + `"?\s*\.\s*"?[a-z_]`)
}

// sqlComments matches SQL's two comment forms: a -- line comment up to the
// end of its line, and a /* */ block comment across lines. Nested block
// comments are not modelled; none of the scanned files uses one.
var sqlComments = regexp.MustCompile(`(?s)--[^\n]*|/\*.*?\*/`)

// workSourceKinds matches the invoiced-work source kinds invoices names as
// SQL string literals — contracts.WorkSourceKind's values, which
// invoices.line_sources stores and CHECKs (invoices work design D2; orders
// design O38's 'orders.allocation'). 'time.entry' is a contract value, not a
// qualified name, so it is blanked like a comment; any other literal, a
// 'time.entries'::regclass among them, is still scanned.
var workSourceKinds = regexp.MustCompile(`'(time\.entry|expenses\.entry|projects\.milestone|orders\.allocation)'`)

// scannedSQL is body as the cross-schema scan reads it: its comments and its
// work-source kind literals each replaced by a space rather than removed, so
// neither can join the words on either side of it into a reference.
func scannedSQL(body string) string {
	return workSourceKinds.ReplaceAllString(sqlComments.ReplaceAllString(body, " "), " ")
}

// referencesSchema reports whether body — a migration or query file —
// qualifies a name with schema anywhere outside a comment or a work-source
// kind literal.
func referencesSchema(schema, body string) bool {
	return schemaReference(schema).MatchString(scannedSQL(body))
}

// TestNoModuleReferencesAnotherModulesSchema is the cross-schema scan: no
// migration or query file owned by one module may reference another
// module's schema.
func TestNoModuleReferencesAnotherModulesSchema(t *testing.T) {
	t.Parallel()
	files := collectSchemaOwnedFiles(t)
	if len(files) == 0 {
		t.Fatal("no schema-owned files found")
	}
	for _, schema := range moduleSchemas {
		for _, f := range files {
			if f.owner == schema {
				continue
			}
			if referencesSchema(schema, f.body) {
				match := schemaReference(schema).FindString(scannedSQL(f.body))
				t.Errorf("%s (owned by %q) references schema %q via %q", f.path, f.owner, schema, match)
			}
		}
	}
}

// TestSchemaReference_MatchesQualifiedNamesOnly pins what the cross-schema
// scan counts as a reference, so tightening it for an English-word schema
// name never quietly stops it catching a real one.
func TestSchemaReference_MatchesQualifiedNamesOnly(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		schema, text string
		want         bool
	}{
		{"time", "SELECT * FROM time.entries", true},
		{"time", "(time.settings)", true},
		{"time", "time.entries at the start of a file", true},
		{"customers", "JOIN customers.customers c ON", true},
		{"time", "-- must not be queued a second time.", false},
		{"time", "-- so sqlc maps the Go parameter to time.Time", false},
		{"time", "-- the start time.\n-- next line", false},
		{"time", "SELECT runtime.x", false},
		{"time", `SELECT * FROM time."entries"`, true},
		{"time", "SELECT * FROM time.Entries", true},
		{"time", `SELECT * FROM "time".entries`, true},
		{"time", "SELECT * FROM TIME.entries", true},
		{"time", "SELECT * FROM time . entries", true},
		{"time", "SELECT 1 /* time.Time */", false},
		{"time", "SELECT 1 /* a\nsecond time.\n */ FROM x", false},
		{"time", "SELECT 1 -- a second time.\nFROM x", false},
		{"time", "CHECK (source_kind IN ('time.entry', 'expenses.entry'))", false},
		{"projects", "WHERE source_kind = 'projects.milestone'", false},
		{"orders", "WHEN u.kind = 'orders.allocation' THEN", false},
		{"orders", "SELECT 'orders.allocations'::regclass", true},
		{"time", "SELECT 'time.entries'::regclass", true},
		{"time", "SELECT 'time.entry' FROM time.entries", true},
	} {
		if got := referencesSchema(tc.schema, tc.text); got != tc.want {
			t.Errorf("referencesSchema(%q, %q) = %v, want %v", tc.schema, tc.text, got, tc.want)
		}
	}
}

// sqlcSchemaFiles returns the migration file names a module's sqlc.yaml
// declares under its `schema:` list, in order.
func sqlcSchemaFiles(t *testing.T, module string) []string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", module, "sqlc.yaml"))
	if err != nil {
		t.Fatalf("read %s/sqlc.yaml: %v", module, err)
	}
	var files []string
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(line, "- ../db/migrations/"); ok {
			files = append(files, rest)
		}
	}
	return files
}

// TestSqlcSchemaListsOnlyTheModulesOwnMigrations proves each module's sqlc
// config compiles against its own migrations and nothing else. Pointing sqlc
// at the whole migrations directory makes every module's generated store carry
// every other module's table types — a boundary hole neither depguard (an
// import check) nor the cross-schema text scan above (SQL files only) would
// catch, because the foreign type lives in the module's own package.
func TestSqlcSchemaListsOnlyTheModulesOwnMigrations(t *testing.T) {
	t.Parallel()
	entries, err := fs.ReadDir(db.MigrationsFS, "migrations")
	if err != nil {
		t.Fatalf("read migrations: %v", err)
	}
	owned := map[string][]string{}
	for _, e := range entries {
		owner := migrationOwner(e.Name())
		owned[owner] = append(owned[owner], e.Name())
	}
	for _, module := range moduleSchemas {
		want := owned[module]
		if len(want) == 0 {
			t.Errorf("%s: no migration named NNNNN_%s_*.sql", module, module)
			continue
		}
		got := sqlcSchemaFiles(t, module)
		if !equalStrings(got, want) {
			t.Errorf("%s/sqlc.yaml schema list = %v, want exactly its own migrations %v", module, got, want)
		}
	}
}

// TestIdentityBaseline_AppliesAndSeedsBuiltInRoles proves
// 00002_identity_baseline.sql applies cleanly and that the three built-in
// roles it seeds exist with their fixed ids.
func TestIdentityBaseline_AppliesAndSeedsBuiltInRoles(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.Migrated(t)
	ctx := context.Background()

	want := map[string]string{
		"00000000-0000-4000-8000-000000000001": "SystemAdmin",
		"00000000-0000-4000-8000-000000000002": "Owner",
		"00000000-0000-4000-8000-000000000003": "User",
	}

	rows, err := pool.Query(ctx, "SELECT id::text, name FROM identity.roles WHERE is_built_in ORDER BY name")
	if err != nil {
		t.Fatalf("query built-in roles: %v", err)
	}
	defer rows.Close()

	got := map[string]string{}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got[id] = name
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}

	if len(got) != len(want) {
		t.Fatalf("got %d built-in roles %v, want %d %v", len(got), got, len(want), want)
	}
	for id, name := range want {
		if got[id] != name {
			t.Errorf("role %s = %q, want %q", id, got[id], name)
		}
	}
}

// applyUpDownUp applies every migration, rolls all the way back down to
// (and including) the migration numbered version — goose's version is a
// migration file's leading number, so 00003_customers_baseline.sql is
// version 3 — and applies everything again, proving that migration's down
// path is a clean inverse of its up path.
//
// Callers pass testdb.MigratedURL, a copy of the template that already ran
// every migration from empty, so the first Up has nothing left to do. Starting
// from an empty database instead cost every one of these tests a full run of
// the whole chain, which grew with every migration added and made this the
// slowest package in the suite.
//
// It uses DownTo(version-1) rather than a single Down(), deliberately:
// Down() only ever rolls back the single most-recently-applied migration,
// so calling it once genuinely exercises version's own down script only
// while version happens to be the newest migration in the tree. The moment
// a later migration lands on top, a bare Down() would roll back that later
// migration instead, and version's down path would silently stop being
// tested — exactly the blind spot a caller adding a baseline in this style
// must not inherit. DownTo(version-1) rolls back every migration from the
// current head down through version, in descending order, so version's own
// down runs (and is proven to compose with whatever sits above it)
// regardless of how many migrations that is.
func applyUpDownUp(t *testing.T, databaseURL string, version int64) {
	t.Helper()
	defer holdMigrator()()
	ctx := context.Background()

	cfg, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		t.Fatalf("parse connection string: %v", err)
	}
	sqlDB := sql.OpenDB(stdlib.GetConnector(*cfg))
	defer func() { _ = sqlDB.Close() }()

	dir, err := fs.Sub(db.MigrationsFS, "migrations")
	if err != nil {
		t.Fatalf("embedded migrations: %v", err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, dir)
	if err != nil {
		t.Fatalf("goose provider: %v", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("up: %v", err)
	}
	if _, err := provider.DownTo(ctx, version-1); err != nil {
		t.Fatalf("down to version %d: %v", version-1, err)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("up again: %v", err)
	}
}

// TestCustomersBaseline_AppliesAndIsIdempotent proves
// 00003_customers_baseline.sql applies, rolls back, and re-applies cleanly,
// and that the tenant drop landed exactly where the inventory says it
// should: customer_number unique alone, the revisions pair unique alone,
// the customers_contacts PK without tenant_id, and no tenant_id column
// anywhere in the schema.
func TestCustomersBaseline_AppliesAndIsIdempotent(t *testing.T) {
	t.Parallel()
	url := testdb.MigratedURL(t)
	applyUpDownUp(t, url, 3) // 00003_customers_baseline.sql

	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	wantTables := []string{
		"contacts",
		"counters",
		"customer_addresses",
		"customer_attachments",
		"customer_contact_roles",
		"customer_groups",
		"customer_peppol_lookups",
		"customer_registry_records",
		"customer_tags",
		"customers",
		"customers_contacts",
		"customers_timeline_entries",
		"customers_timeline_entries_revisions",
		"import_rows",
		"imports",
		"object_deletions",
		"registry_feed_cursor",
		"tags",
	}
	rows, err := pool.Query(ctx, `SELECT table_name FROM information_schema.tables WHERE table_schema = 'customers' ORDER BY table_name`)
	if err != nil {
		t.Fatalf("query tables: %v", err)
	}
	var gotTables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan table name: %v", err)
		}
		gotTables = append(gotTables, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	if len(gotTables) != len(wantTables) {
		t.Fatalf("tables = %v, want %v", gotTables, wantTables)
	}
	for i, name := range wantTables {
		if gotTables[i] != name {
			t.Errorf("tables = %v, want %v", gotTables, wantTables)
			break
		}
	}

	if cols := indexColumns(t, ctx, pool, "customers", "ux_customers_customer_number"); len(cols) != 1 || cols[0] != "customer_number" {
		t.Errorf("ux_customers_customer_number columns = %v, want [customer_number]", cols)
	}

	if cols := indexColumns(t, ctx, pool, "customers", "ux_customers_timeline_entries_revisions_entry_revision"); !equalStrings(cols, []string{"customer_timeline_entry_id", "revision_number"}) {
		t.Errorf("ux_customers_timeline_entries_revisions_entry_revision columns = %v, want [customer_timeline_entry_id revision_number]", cols)
	}

	if cols := primaryKeyColumns(t, ctx, pool, "customers", "customers_contacts"); !equalStrings(cols, []string{"customer_id", "contact_id"}) {
		t.Errorf("customers_contacts primary key columns = %v, want [customer_id contact_id]", cols)
	}

	if cols := primaryKeyColumns(t, ctx, pool, "customers", "customer_tags"); !equalStrings(cols, []string{"customer_id", "tag_id"}) {
		t.Errorf("customer_tags primary key columns = %v, want [customer_id tag_id]", cols)
	}

	if cols := primaryKeyColumns(t, ctx, pool, "customers", "customer_contact_roles"); !equalStrings(cols, []string{"customer_id", "contact_id", "role"}) {
		t.Errorf("customer_contact_roles primary key columns = %v, want [customer_id contact_id role]", cols)
	}

	// One primary contact per customer and role (typed contact roles design
	// D2): the same partial unique index the addresses' invariant leans on
	// (ux_customer_addresses_primary), one table over. It is PARTIAL, so its
	// predicate is the load-bearing half — an index on (customer_id, role)
	// without the WHERE would forbid a second holder of a role altogether,
	// which is the opposite of what the design says — and indexColumns above
	// cannot see a predicate, so this reads the definition instead.
	var rolePrimaryIndexDef string
	if err := pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes
	                              WHERE schemaname = 'customers' AND indexname = 'ux_customer_contact_roles_primary'`).Scan(&rolePrimaryIndexDef); err != nil {
		t.Fatalf("read ux_customer_contact_roles_primary definition: %v", err)
	}
	if !strings.Contains(rolePrimaryIndexDef, "UNIQUE") || !strings.Contains(rolePrimaryIndexDef, "WHERE is_primary") {
		t.Errorf("ux_customer_contact_roles_primary = %q, want a UNIQUE index on (customer_id, role) WHERE is_primary", rolePrimaryIndexDef)
	}

	// The association's free text is a TITLE and is nullable (design D1): an
	// association that says who someone is through its roles alone needs no
	// title at all, and the old NOT NULL would have forced the empty string
	// to stand in for "none given".
	var titleNullable, roleColumns string
	if err := pool.QueryRow(ctx, `SELECT coalesce(max(is_nullable), 'MISSING'),
	                                     coalesce(count(*) FILTER (WHERE column_name = 'role'), 0)::text
	                              FROM information_schema.columns
	                              WHERE table_schema = 'customers' AND table_name = 'customers_contacts'
	                                AND column_name IN ('title', 'role')`).Scan(&titleNullable, &roleColumns); err != nil {
		t.Fatalf("read customers_contacts.title: %v", err)
	}
	if titleNullable != "YES" || roleColumns != "0" {
		t.Errorf("customers_contacts: title is_nullable = %q and %s column(s) named role, want \"YES\" and 0", titleNullable, roleColumns)
	}

	// A follow-up is part of the entry, and part of every revision of it
	// (follow-ups design D1) — so history stays point-in-time: a revision that
	// did not carry the follow-up would answer "what did this entry look like
	// then" with today's due date. The three columns are asserted on BOTH
	// tables in one query, because the failure mode this guards is adding them
	// to one and forgetting the other, which nothing else here would notice.
	var followUpColumns []string
	followUpRows, err := pool.Query(ctx, `SELECT table_name || '.' || column_name || ':' || data_type || ':' || is_nullable
	                                      FROM information_schema.columns
	                                      WHERE table_schema = 'customers'
	                                        AND table_name IN ('customers_timeline_entries', 'customers_timeline_entries_revisions')
	                                        AND column_name LIKE 'follow_up%'
	                                      ORDER BY table_name, column_name`)
	if err != nil {
		t.Fatalf("query follow-up columns: %v", err)
	}
	for followUpRows.Next() {
		var s string
		if err := followUpRows.Scan(&s); err != nil {
			t.Fatalf("scan follow-up column: %v", err)
		}
		followUpColumns = append(followUpColumns, s)
	}
	followUpRows.Close()
	if err := followUpRows.Err(); err != nil {
		t.Fatalf("iterate follow-up columns: %v", err)
	}
	wantFollowUpColumns := []string{
		"customers_timeline_entries.follow_up_assignee_user_id:uuid:YES",
		"customers_timeline_entries.follow_up_done_at:timestamp with time zone:YES",
		"customers_timeline_entries.follow_up_on:date:YES",
		"customers_timeline_entries_revisions.follow_up_assignee_user_id:uuid:YES",
		"customers_timeline_entries_revisions.follow_up_done_at:timestamp with time zone:YES",
		"customers_timeline_entries_revisions.follow_up_on:date:YES",
	}
	if !equalStrings(followUpColumns, wantFollowUpColumns) {
		t.Errorf("follow-up columns = %v, want %v", followUpColumns, wantFollowUpColumns)
	}

	// There is deliberately NO foreign key from
	// follow_up_assignee_user_id to identity.users, for migration 00024's own
	// two reasons: this module may not read identity's schema (the test below
	// and depguard both bar it), and design D1 rules that an assignee disabled
	// or removed afterwards KEEPS the follow-up. ON DELETE SET NULL would have
	// silently reassigned it to nobody.
	var assigneeForeignKeys int
	if err := pool.QueryRow(ctx, `SELECT count(*)
	                              FROM information_schema.key_column_usage k
	                              JOIN information_schema.table_constraints c
	                                ON c.constraint_name = k.constraint_name AND c.constraint_schema = k.constraint_schema
	                              WHERE k.table_schema = 'customers'
	                                AND k.column_name = 'follow_up_assignee_user_id'
	                                AND c.constraint_type = 'FOREIGN KEY'`).Scan(&assigneeForeignKeys); err != nil {
		t.Fatalf("count follow-up assignee foreign keys: %v", err)
	}
	if assigneeForeignKeys != 0 {
		t.Errorf("found %d foreign key(s) on follow_up_assignee_user_id, want 0", assigneeForeignKeys)
	}

	// Both follow-up indexes are PARTIAL, and the predicate is the load-bearing
	// half: an unpartitioned index on (follow_up_on, id) would cover every
	// timeline entry ever written, which is overwhelmingly rows with no
	// follow-up at all, to serve a list that only ever wants the few that have
	// one. indexColumns cannot see a predicate, so this reads the definitions.
	for _, name := range []string{
		"ix_customers_timeline_entries_follow_up_open",
		"ix_customers_timeline_entries_follow_up_assignee",
	} {
		var def string
		if err := pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE schemaname = 'customers' AND indexname = $1`, name).Scan(&def); err != nil {
			t.Fatalf("read %s definition: %v", name, err)
		}
		if !strings.Contains(def, "WHERE") || strings.Contains(def, "UNIQUE") {
			t.Errorf("%s = %q, want a non-unique PARTIAL index", name, def)
		}
	}
	var openIndexDef string
	if err := pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes
	                              WHERE schemaname = 'customers' AND indexname = 'ix_customers_timeline_entries_follow_up_open'`).Scan(&openIndexDef); err != nil {
		t.Fatalf("read ix_customers_timeline_entries_follow_up_open definition: %v", err)
	}
	for _, fragment := range []string{"follow_up_on IS NOT NULL", "follow_up_done_at IS NULL", "state)::text = 'active'"} {
		if !strings.Contains(openIndexDef, fragment) {
			t.Errorf("ix_customers_timeline_entries_follow_up_open = %q, want it to contain %q", openIndexDef, fragment)
		}
	}

	// A tag is a vocabulary, so 'VIP' and 'vip' are one word (owner and tags
	// design D2): the uniqueness is on lower(name), which is an EXPRESSION
	// index — indexColumns above joins pg_attribute on i.indkey and therefore
	// reports nothing at all for one, so this reads the definition instead.
	// The customers module's own 409 tag_exists test proves the behaviour;
	// this proves the index that makes it cheap and race-proof is really there.
	var tagNameIndexDef string
	if err := pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes
	                              WHERE schemaname = 'customers' AND indexname = 'ux_customers_tags_name_lower'`).Scan(&tagNameIndexDef); err != nil {
		t.Fatalf("read ux_customers_tags_name_lower definition: %v", err)
	}
	// Postgres normalises a varchar column's expression index with an
	// explicit cast (lower(name) becomes lower((name)::text) in
	// pg_indexes.indexdef), so the substring checked here is the cast form,
	// not the migration's own literal text.
	if !strings.Contains(tagNameIndexDef, "UNIQUE") || !strings.Contains(tagNameIndexDef, "lower((name)") {
		t.Errorf("ux_customers_tags_name_lower = %q, want a UNIQUE index on lower(name)", tagNameIndexDef)
	}

	// A group is a vocabulary word too (customer groups design D1), so its
	// uniqueness is the tag vocabulary's own: an expression index on
	// lower(name), read through pg_indexes because indexColumns cannot see an
	// expression. Same cast normalisation as the tags' index above.
	var groupNameIndexDef string
	if err := pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes
	                              WHERE schemaname = 'customers' AND indexname = 'ux_customers_groups_name_lower'`).Scan(&groupNameIndexDef); err != nil {
		t.Fatalf("read ux_customers_groups_name_lower definition: %v", err)
	}
	if !strings.Contains(groupNameIndexDef, "UNIQUE") || !strings.Contains(groupNameIndexDef, "lower((name)") {
		t.Errorf("ux_customers_groups_name_lower = %q, want a UNIQUE index on lower(name)", groupNameIndexDef)
	}

	// The membership's foreign key is RESTRICT, and that is the design rather
	// than a default (design D2): a group with members is never deleted, and
	// the database is what makes that true even for a writer that raced the
	// handler's own member count. 'r' is RESTRICT; 'a' (NO ACTION), 'c'
	// (CASCADE) and 'n' (SET NULL) would each be a different promise — SET NULL
	// in particular would silently change every member's effective payment term
	// with no record on any customer.
	var groupDeleteRule string
	if err := pool.QueryRow(ctx, `
		SELECT confdeltype FROM pg_constraint c
		JOIN pg_class t ON t.oid = c.conrelid
		JOIN pg_namespace n ON n.oid = t.relnamespace
		WHERE n.nspname = 'customers' AND t.relname = 'customers' AND c.contype = 'f'
		  AND c.conname = 'customers_group_id_fkey'`).Scan(&groupDeleteRule); err != nil {
		t.Fatalf("query the group foreign key: %v", err)
	}
	if groupDeleteRule != "r" {
		t.Errorf("customers.group_id delete rule = %q, want %q (ON DELETE RESTRICT)", groupDeleteRule, "r")
	}

	// ix_customers_group is PARTIAL, for migration 00024's own reason restated:
	// groupId=none is answered by IS NULL and never by an index lookup on a
	// value, so indexing the unassigned majority would be bytes spent on rows
	// this index can never serve. The predicate is the load-bearing half, and
	// indexColumns cannot see one.
	var groupIndexDef string
	if err := pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes
	                              WHERE schemaname = 'customers' AND indexname = 'ix_customers_group'`).Scan(&groupIndexDef); err != nil {
		t.Fatalf("read ix_customers_group definition: %v", err)
	}
	if strings.Contains(groupIndexDef, "UNIQUE") || !strings.Contains(groupIndexDef, "WHERE (group_id IS NOT NULL)") {
		t.Errorf("ix_customers_group = %q, want a non-unique PARTIAL index on group_id IS NOT NULL", groupIndexDef)
	}

	// The CHECK is on the column, not only in Go: 0-365 is the billing
	// profile's own payment-terms rule (validatePaymentTermsDays,
	// billing_values.go), and a default outside it would be inherited by every
	// member of the group. The handler's field error is the message a caller
	// reads; this is the floor under it.
	var groupTermsChecks int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM pg_constraint c
		JOIN pg_class t ON t.oid = c.conrelid
		JOIN pg_namespace n ON n.oid = t.relnamespace
		WHERE n.nspname = 'customers' AND t.relname = 'customer_groups' AND c.contype = 'c'
		  AND pg_get_constraintdef(c.oid) LIKE '%default_payment_terms_days%'`).Scan(&groupTermsChecks); err != nil {
		t.Fatalf("count the group payment-terms check: %v", err)
	}
	if groupTermsChecks != 1 {
		t.Errorf("default_payment_terms_days CHECK constraints = %d, want 1", groupTermsChecks)
	}

	// default_bill_rate (00028) is money at the rate chain's own scale —
	// numeric(12,2), the project default's and time's rates' — and nullable,
	// NULL being "no rate decided here". Another scale would round a rate on
	// its way from one step of the chain to the next.
	var billRateColumn string
	if err := pool.QueryRow(ctx, `SELECT coalesce(max(data_type || ':' || numeric_precision || ',' || numeric_scale || ':' || is_nullable), 'MISSING')
	                              FROM information_schema.columns
	                              WHERE table_schema = 'customers' AND table_name = 'customers' AND column_name = 'default_bill_rate'`).Scan(&billRateColumn); err != nil {
		t.Fatalf("read customers.default_bill_rate: %v", err)
	}
	if billRateColumn != "numeric:12,2:YES" {
		t.Errorf("customers.default_bill_rate = %q, want %q", billRateColumn, "numeric:12,2:YES")
	}

	// merged_into_customer_id (00029) is the merge's marker: an in-module
	// foreign key, RESTRICT because a survivor is never deleted out from under
	// the customers merged into it (customers are archived, never deleted, and
	// the marker is what their page links to), and a partial index — the
	// merged-away customers are a handful among many.
	var mergedIntoDeleteRule string
	if err := pool.QueryRow(ctx, `
		SELECT confdeltype FROM pg_constraint c
		JOIN pg_class t ON t.oid = c.conrelid
		JOIN pg_namespace n ON n.oid = t.relnamespace
		WHERE n.nspname = 'customers' AND t.relname = 'customers' AND c.contype = 'f'
		  AND c.conname = 'customers_merged_into_customer_id_fkey'`).Scan(&mergedIntoDeleteRule); err != nil {
		t.Fatalf("query the merge marker's foreign key: %v", err)
	}
	if mergedIntoDeleteRule != "r" {
		t.Errorf("customers.merged_into_customer_id delete rule = %q, want %q (ON DELETE RESTRICT)", mergedIntoDeleteRule, "r")
	}
	var mergedIntoIndexDef string
	if err := pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes
	                              WHERE schemaname = 'customers' AND indexname = 'ix_customers_merged_into'`).Scan(&mergedIntoIndexDef); err != nil {
		t.Fatalf("read ix_customers_merged_into definition: %v", err)
	}
	if strings.Contains(mergedIntoIndexDef, "UNIQUE") || !strings.Contains(mergedIntoIndexDef, "WHERE (merged_into_customer_id IS NOT NULL)") {
		t.Errorf("ix_customers_merged_into = %q, want a non-unique PARTIAL index on merged_into_customer_id IS NOT NULL", mergedIntoIndexDef)
	}
	// anonymise_on and anonymised_at (00030) are customers GDPR design D4's
	// schedule and its outcome: a date and an instant, both nullable — most
	// customers are never scheduled — and the worker's one lookup, the due
	// customers, has a partial index holding only the scheduled and not yet
	// anonymised. COLLATE "C": the underscore must sort as a character here, not
	// be skipped the way a linguistic collation skips it.
	var anonymisationColumns string
	if err := pool.QueryRow(ctx, `SELECT coalesce(string_agg(column_name || ':' || data_type || ':' || is_nullable, ',' ORDER BY column_name COLLATE "C"), 'MISSING')
	                              FROM information_schema.columns
	                              WHERE table_schema = 'customers' AND table_name = 'customers'
	                                AND column_name IN ('anonymise_on', 'anonymised_at')`).Scan(&anonymisationColumns); err != nil {
		t.Fatalf("read the anonymisation columns: %v", err)
	}
	if want := "anonymise_on:date:YES,anonymised_at:timestamp with time zone:YES"; anonymisationColumns != want {
		t.Errorf("anonymisation columns = %q, want %q", anonymisationColumns, want)
	}
	var anonymiseIndexDef string
	if err := pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes
	                              WHERE schemaname = 'customers' AND indexname = 'ix_customers_anonymise_on'`).Scan(&anonymiseIndexDef); err != nil {
		t.Fatalf("read ix_customers_anonymise_on definition: %v", err)
	}
	if strings.Contains(anonymiseIndexDef, "UNIQUE") ||
		!strings.Contains(anonymiseIndexDef, "WHERE ((anonymise_on IS NOT NULL) AND (anonymised_at IS NULL))") {
		t.Errorf("ix_customers_anonymise_on = %q, want a non-unique PARTIAL index on the scheduled, not yet anonymised", anonymiseIndexDef)
	}

	var tenantIDColumns int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'customers' AND column_name = 'tenant_id'`).Scan(&tenantIDColumns); err != nil {
		t.Fatalf("count tenant_id columns: %v", err)
	}
	if tenantIDColumns != 0 {
		t.Errorf("found %d tenant_id column(s) in schema customers, want 0", tenantIDColumns)
	}
}

// TestProductsBaseline_AppliesAndIsIdempotent proves
// 00004_products_baseline.sql applies, rolls back, and re-applies cleanly,
// and that the tenant drop landed exactly where the inventory says it
// should: sku unique alone, no tenant_id column anywhere in the schema.
func TestProductsBaseline_AppliesAndIsIdempotent(t *testing.T) {
	t.Parallel()
	url := testdb.MigratedURL(t)
	applyUpDownUp(t, url, 4) // 00004_products_baseline.sql

	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	wantTables := []string{
		"price_list_customers", // 00225_products_price_lists.sql, with the next four
		"price_list_groups",
		"price_list_merged_customers",
		"price_list_rows",
		"price_lists",
		"product_categories",
		"product_images", // 00131_products_images.sql, Messenger delivery P
		"product_prices",
		"product_variants",
		"products",
		"tax_categories",
		"variant_packagings", // 00109_products_packagings.sql, Inventory's delivery B
	}
	rows, err := pool.Query(ctx, `SELECT table_name FROM information_schema.tables WHERE table_schema = 'products' ORDER BY table_name`)
	if err != nil {
		t.Fatalf("query tables: %v", err)
	}
	var gotTables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan table name: %v", err)
		}
		gotTables = append(gotTables, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	if len(gotTables) != len(wantTables) {
		t.Fatalf("tables = %v, want %v", gotTables, wantTables)
	}
	for i, name := range wantTables {
		if gotTables[i] != name {
			t.Errorf("tables = %v, want %v", gotTables, wantTables)
			break
		}
	}

	if cols := indexColumns(t, ctx, pool, "products", "ux_product_variants_sku"); len(cols) != 1 || cols[0] != "sku" {
		t.Errorf("ux_product_variants_sku columns = %v, want [sku]", cols)
	}

	var tenantIDColumns int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'products' AND column_name = 'tenant_id'`).Scan(&tenantIDColumns); err != nil {
		t.Fatalf("count tenant_id columns: %v", err)
	}
	if tenantIDColumns != 0 {
		t.Errorf("found %d tenant_id column(s) in schema products, want 0", tenantIDColumns)
	}
}

// TestProductCategories_RootSiblingNamesAreNullsNotDistinct proves the
// ux_product_categories_parent_id_name index is NULLS NOT DISTINCT, not a
// plain UNIQUE: two root categories (parent_id IS NULL) sharing a name must
// collide, exactly like two categories under the same non-null parent. A
// plain `UNIQUE (parent_id, name)` would let this insert through silently,
// since Postgres treats every NULL parent_id as distinct from every other —
// that is exactly the mutation this test exists to catch.
func TestProductCategories_RootSiblingNamesAreNullsNotDistinct(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.Migrated(t)
	ctx := context.Background()

	if _, err := pool.Exec(ctx, `INSERT INTO products.product_categories (name, parent_id) VALUES ('Furniture', NULL)`); err != nil {
		t.Fatalf("insert first root category: %v", err)
	}
	_, err := pool.Exec(ctx, `INSERT INTO products.product_categories (name, parent_id) VALUES ('Furniture', NULL)`)
	if !isUniqueViolation(err) {
		t.Fatalf("insert second root category named Furniture: err = %v, want a unique_violation", err)
	}

	// Sanity check the same rule still applies to two categories under a real
	// (non-null) parent, so the test is exercising NULLS NOT DISTINCT
	// specifically, not just uniqueness in general.
	var parentID int32
	if err := pool.QueryRow(ctx, `INSERT INTO products.product_categories (name, parent_id) VALUES ('Seating', NULL) RETURNING id`).Scan(&parentID); err != nil {
		t.Fatalf("insert parent category: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO products.product_categories (name, parent_id) VALUES ('Chairs', $1)`, parentID); err != nil {
		t.Fatalf("insert first child category: %v", err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO products.product_categories (name, parent_id) VALUES ('Chairs', $1)`, parentID)
	if !isUniqueViolation(err) {
		t.Fatalf("insert second child category named Chairs: err = %v, want a unique_violation", err)
	}
}

// TestProductVariants_BarcodeUniqueIsPartial proves ux_product_variants_barcode
// is a partial unique index (WHERE barcode IS NOT NULL): any number of
// variants may leave barcode unset, but two variants sharing the same
// non-null barcode collide.
func TestProductVariants_BarcodeUniqueIsPartial(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.Migrated(t)
	ctx := context.Background()

	productID := insertTestProduct(t, ctx, pool)

	if _, err := pool.Exec(ctx, `INSERT INTO products.product_variants (product_id, sku, barcode, unit, created_at, updated_at) VALUES ($1, 'SKU-1', NULL, 'pcs', now(), now())`, productID); err != nil {
		t.Fatalf("insert first variant with a NULL barcode: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO products.product_variants (product_id, sku, barcode, unit, created_at, updated_at) VALUES ($1, 'SKU-2', NULL, 'pcs', now(), now())`, productID); err != nil {
		t.Fatalf("insert second variant with a NULL barcode: %v, want no error (the unique index is partial)", err)
	}

	if _, err := pool.Exec(ctx, `INSERT INTO products.product_variants (product_id, sku, barcode, unit, created_at, updated_at) VALUES ($1, 'SKU-3', '07012345678902', 'pcs', now(), now())`, productID); err != nil {
		t.Fatalf("insert first variant with a barcode: %v", err)
	}
	_, err := pool.Exec(ctx, `INSERT INTO products.product_variants (product_id, sku, barcode, unit, created_at, updated_at) VALUES ($1, 'SKU-4', '07012345678902', 'pcs', now(), now())`, productID)
	if !isUniqueViolation(err) {
		t.Fatalf("insert second variant with the same barcode: err = %v, want a unique_violation", err)
	}
}

// TestProductPrices_HasNoExclusionConstraint proves product_prices carries no
// exclusion (or other overlap-guarding) constraint: this is deliberate
// (products inventory §3/§4/§7 oddity 6, and the migration's own comment),
// not an oversight, so two prices for the same variant and currency with
// overlapping validity windows must insert without error. If a later change
// ever adds DB-level overlap enforcement here, it must be a conscious
// decision that also updates this test, not a change this test lets through
// by accident.
func TestProductPrices_HasNoExclusionConstraint(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.Migrated(t)
	ctx := context.Background()

	productID := insertTestProduct(t, ctx, pool)
	var variantID int32
	if err := pool.QueryRow(ctx, `INSERT INTO products.product_variants (product_id, sku, unit, created_at, updated_at) VALUES ($1, 'SKU-1', 'pcs', now(), now()) RETURNING id`, productID).Scan(&variantID); err != nil {
		t.Fatalf("insert variant: %v", err)
	}

	if _, err := pool.Exec(ctx, `INSERT INTO products.product_prices (variant_id, currency, amount, valid_from, valid_to) VALUES ($1, 'USD', 10.00, NULL, NULL)`, variantID); err != nil {
		t.Fatalf("insert base price: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO products.product_prices (variant_id, currency, amount, valid_from, valid_to) VALUES ($1, 'USD', 8.00, NULL, NULL)`, variantID); err != nil {
		t.Fatalf("insert a second, fully overlapping open-ended price: %v, want no error (no exclusion constraint exists on this table)", err)
	}

	var exclusionConstraints int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_constraint c JOIN pg_class t ON t.oid = c.conrelid JOIN pg_namespace n ON n.oid = t.relnamespace WHERE n.nspname = 'products' AND t.relname = 'product_prices' AND c.contype = 'x'`).Scan(&exclusionConstraints); err != nil {
		t.Fatalf("count exclusion constraints: %v", err)
	}
	if exclusionConstraints != 0 {
		t.Errorf("found %d exclusion constraint(s) on products.product_prices, want 0", exclusionConstraints)
	}
}

// TestProductCategories_ParentIsRestrict proves product_categories.parent_id
// is a Restrict FK (products inventory §3): a category that is still a
// parent cannot be deleted. A Cascade FK here would silently delete an
// entire subtree instead.
//
// Postgres's literal RESTRICT keyword (unlike the FK default, NO ACTION)
// raises SQLSTATE 23001 (restrict_violation), not 23503
// (foreign_key_violation) — confirmed empirically writing this test. The
// products inventory's §4 discussion of "Restrict-FK races are unmapped to
// 409" talks about 23503; whichever later task wires the 409 mapping needs
// to know the actual code a literal SQL RESTRICT clause raises is 23001, so
// it maps the code Postgres really sends, not the one a EF-Core-shaped
// mental model predicts.
func TestProductCategories_ParentIsRestrict(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.Migrated(t)
	ctx := context.Background()

	var parentID int32
	if err := pool.QueryRow(ctx, `INSERT INTO products.product_categories (name, parent_id) VALUES ('Furniture', NULL) RETURNING id`).Scan(&parentID); err != nil {
		t.Fatalf("insert parent category: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO products.product_categories (name, parent_id) VALUES ('Chairs', $1)`, parentID); err != nil {
		t.Fatalf("insert child category: %v", err)
	}

	_, err := pool.Exec(ctx, `DELETE FROM products.product_categories WHERE id = $1`, parentID)
	if !isRestrictViolation(err) {
		t.Fatalf("delete a category with a child: err = %v, want a restrict_violation", err)
	}
}

// TestProducts_CategoryAndTaxCategoryAreRestrict proves products.category_id
// and products.tax_category_id are both Restrict FKs (products inventory
// §3): a category or tax category still referenced by a product cannot be
// deleted. A Cascade FK on either would silently delete or orphan products
// instead. See TestProductCategories_ParentIsRestrict's comment on why the
// expected SQLSTATE is 23001, not 23503.
func TestProducts_CategoryAndTaxCategoryAreRestrict(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.Migrated(t)
	ctx := context.Background()

	var categoryID int32
	if err := pool.QueryRow(ctx, `INSERT INTO products.product_categories (name, parent_id) VALUES ('Furniture', NULL) RETURNING id`).Scan(&categoryID); err != nil {
		t.Fatalf("insert category: %v", err)
	}
	var taxCategoryID int32
	if err := pool.QueryRow(ctx, `INSERT INTO products.tax_categories (name, kind, rate, created_at, updated_at) VALUES ('Standard', 'Standard', 0.25, now(), now()) RETURNING id`).Scan(&taxCategoryID); err != nil {
		t.Fatalf("insert tax category: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO products.products (name, category_id, type, status, tax_category_id, created_at, updated_at) VALUES ('Chair', $1, 'Goods', 'Draft', $2, now(), now())`, categoryID, taxCategoryID); err != nil {
		t.Fatalf("insert product: %v", err)
	}

	_, err := pool.Exec(ctx, `DELETE FROM products.product_categories WHERE id = $1`, categoryID)
	if !isRestrictViolation(err) {
		t.Fatalf("delete a category referenced by a product: err = %v, want a restrict_violation", err)
	}
	_, err = pool.Exec(ctx, `DELETE FROM products.tax_categories WHERE id = $1`, taxCategoryID)
	if !isRestrictViolation(err) {
		t.Fatalf("delete a tax category referenced by a product: err = %v, want a restrict_violation", err)
	}
}

// TestProductVariantsAndPrices_CascadeFromTheirParent proves
// product_variants.product_id and product_prices.variant_id are both
// Cascade FKs (products inventory §3): deleting a product deletes its
// variants, and deleting a variant deletes its prices. A Restrict FK on
// either would leave products (or variants) impossible to delete once they
// ever gained a variant (or price) — the opposite of category/tax-category's
// Restrict, and a real behavioral difference this test pins.
func TestProductVariantsAndPrices_CascadeFromTheirParent(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.Migrated(t)
	ctx := context.Background()

	productID := insertTestProduct(t, ctx, pool)
	var variantID int32
	if err := pool.QueryRow(ctx, `INSERT INTO products.product_variants (product_id, sku, unit, created_at, updated_at) VALUES ($1, 'SKU-1', 'pcs', now(), now()) RETURNING id`, productID).Scan(&variantID); err != nil {
		t.Fatalf("insert variant: %v", err)
	}
	var priceID int32
	if err := pool.QueryRow(ctx, `INSERT INTO products.product_prices (variant_id, currency, amount) VALUES ($1, 'USD', 10.00) RETURNING id`, variantID).Scan(&priceID); err != nil {
		t.Fatalf("insert price: %v", err)
	}

	if _, err := pool.Exec(ctx, `DELETE FROM products.products WHERE id = $1`, productID); err != nil {
		t.Fatalf("delete product: %v, want cascade to succeed", err)
	}

	var variants, prices int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM products.product_variants WHERE id = $1`, variantID).Scan(&variants); err != nil {
		t.Fatalf("count remaining variants: %v", err)
	}
	if variants != 0 {
		t.Errorf("variant %d survived deleting its product, want it cascade-deleted", variantID)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM products.product_prices WHERE id = $1`, priceID).Scan(&prices); err != nil {
		t.Fatalf("count remaining prices: %v", err)
	}
	if prices != 0 {
		t.Errorf("price %d survived deleting its product, want it cascade-deleted along with its variant", priceID)
	}
}

// TestEnergyBaseline_AppliesAndIsIdempotent proves
// 00005_energy_baseline.sql applies, rolls back, and re-applies cleanly —
// the extension and the partitioned table make this baseline's down path
// less trivial than the previous three (dropping the schema must also take
// the function, every pre-created monthly partition, and the exclusion
// constraint with it) — and that the tenant drop landed exactly where the
// inventory says it should: no tenant_id column anywhere in the schema, and
// consumption_intervals' primary key carries start alongside id (energy
// inventory §3, the partition-key requirement).
func TestEnergyBaseline_AppliesAndIsIdempotent(t *testing.T) {
	t.Parallel()
	url := testdb.MigratedURL(t)
	applyUpDownUp(t, url, 5) // 00005_energy_baseline.sql

	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	// information_schema.tables lists every pre-created monthly partition as
	// its own table, so the base-table list is read from pg_class instead,
	// filtered to relations that are not themselves a partition
	// (relispartition = false catches consumption_intervals's own children
	// but keeps the partitioned parent itself, relkind 'p').
	// The import's two tables (00049_energy_imports.sql, energy import design
	// D3) are applied with every migration up.
	// The spot prices' two (00065_energy_spot_prices.sql, energy consumption
	// billing design D2) likewise, and the service sync's history walk
	// (00075_energy_spot_price_service.sql, spot-price service design S2),
	// the tariffs' three (00076_energy_tariffs.sql, design D3) and the
	// settlements' two (00077_energy_settlements.sql, design D5).
	wantTables := []string{
		"consumption_intervals",
		"import_rows",
		"imports",
		"metering_points",
		"meters",
		"settlement_lines",
		"settlements",
		"spot_price_fetches",
		"spot_price_history",
		"spot_prices",
		"supply_periods",
		"tariff_components",
		"tariff_versions",
		"tariffs",
	}
	rows, err := pool.Query(ctx, `
		SELECT c.relname
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'energy' AND c.relkind IN ('r', 'p') AND NOT c.relispartition
		ORDER BY c.relname`)
	if err != nil {
		t.Fatalf("query tables: %v", err)
	}
	var gotTables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan table name: %v", err)
		}
		gotTables = append(gotTables, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	if len(gotTables) != len(wantTables) {
		t.Fatalf("tables = %v, want %v", gotTables, wantTables)
	}
	for i, name := range wantTables {
		if gotTables[i] != name {
			t.Errorf("tables = %v, want %v", gotTables, wantTables)
			break
		}
	}

	var extensions int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_extension WHERE extname = 'btree_gist'`).Scan(&extensions); err != nil {
		t.Fatalf("count btree_gist extension: %v", err)
	}
	if extensions != 1 {
		t.Errorf("found %d btree_gist extension(s), want 1", extensions)
	}

	var exclusionConstraints int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM pg_constraint c
		JOIN pg_class t ON t.oid = c.conrelid
		JOIN pg_namespace n ON n.oid = t.relnamespace
		WHERE n.nspname = 'energy' AND t.relname = 'supply_periods' AND c.contype = 'x' AND c.conname = 'supply_periods_no_overlap'`).Scan(&exclusionConstraints); err != nil {
		t.Fatalf("count supply_periods_no_overlap: %v", err)
	}
	if exclusionConstraints != 1 {
		t.Errorf("found %d supply_periods_no_overlap exclusion constraint(s), want 1", exclusionConstraints)
	}

	if cols := indexColumns(t, ctx, pool, "energy", "ux_metering_points_gsrn"); len(cols) != 1 || cols[0] != "gsrn" {
		t.Errorf("ux_metering_points_gsrn columns = %v, want [gsrn]", cols)
	}
	if cols := indexColumns(t, ctx, pool, "energy", "ux_meters_metering_point_id_active"); len(cols) != 1 || cols[0] != "metering_point_id" {
		t.Errorf("ux_meters_metering_point_id_active columns = %v, want [metering_point_id]", cols)
	}
	if cols := primaryKeyColumns(t, ctx, pool, "energy", "consumption_intervals"); !equalStrings(cols, []string{"id", "start"}) {
		t.Errorf("consumption_intervals primary key columns = %v, want [id start] (Postgres requires the partition key in every unique/PK index)", cols)
	}

	var tenantIDColumns int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'energy' AND column_name = 'tenant_id'`).Scan(&tenantIDColumns); err != nil {
		t.Fatalf("count tenant_id columns: %v", err)
	}
	if tenantIDColumns != 0 {
		t.Errorf("found %d tenant_id column(s) in schema energy, want 0", tenantIDColumns)
	}
}

// insertTestMeteringPoint inserts one metering point and returns its id. It
// exists only to satisfy meters/supply_periods/consumption_intervals' NOT
// NULL metering_point_id FK for tests that need a real parent row.
func insertTestMeteringPoint(t *testing.T, ctx context.Context, pool *pgxpool.Pool) int32 {
	t.Helper()
	var id int32
	if err := pool.QueryRow(ctx, `
		INSERT INTO energy.metering_points
			(gsrn, street_address, postal_code, city, country_code, price_area, connection_status, created_at, updated_at)
		VALUES
			('123456789012345678', 'Storgata 1', '0001', 'Oslo', 'NO', 'NO1', 'New', now(), now())
		RETURNING id`).Scan(&id); err != nil {
		t.Fatalf("insert metering point: %v", err)
	}
	return id
}

// TestSupplyPeriods_ExclusionConstraintRejectsOverlappingNonCancelledPeriods
// proves the GiST exclusion constraint's overlap half: two non-Cancelled
// supply periods on the same metering point with overlapping [start, end)
// ranges cannot both exist (energy inventory §3.2, §5 — this is what
// actually decides concurrent-create races, not the application's own
// pre-checks, which this schema-level test deliberately bypasses).
func TestSupplyPeriods_ExclusionConstraintRejectsOverlappingNonCancelledPeriods(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.Migrated(t)
	ctx := context.Background()

	meteringPointID := insertTestMeteringPoint(t, ctx, pool)

	if _, err := pool.Exec(ctx, `
		INSERT INTO energy.supply_periods (metering_point_id, customer_id, start, "end", status)
		VALUES ($1, 1001, '2026-01-01T00:00:00Z', '2026-02-01T00:00:00Z', 'Active')`, meteringPointID); err != nil {
		t.Fatalf("insert first active period: %v", err)
	}

	_, err := pool.Exec(ctx, `
		INSERT INTO energy.supply_periods (metering_point_id, customer_id, start, "end", status)
		VALUES ($1, 1002, '2026-01-15T00:00:00Z', '2026-03-01T00:00:00Z', 'Ended')`, meteringPointID)
	if !isExclusionViolation(err) {
		t.Fatalf("insert overlapping Ended period: err = %v, want an exclusion_violation", err)
	}
}

// TestSupplyPeriods_ExclusionConstraintAllowsOverlappingCancelledPeriods
// proves the constraint's partial WHERE (status <> 'Cancelled') half: two
// overlapping periods on the same metering point are admitted as soon as
// one of them is Cancelled, since a Cancelled row never participates in the
// exclusion index at all (energy inventory §3.2). Together with the
// previous test, this pins both halves of the WHERE clause — losing either
// half (dropping the clause entirely, or inverting it) would flip one of
// these two tests from pass to fail.
func TestSupplyPeriods_ExclusionConstraintAllowsOverlappingCancelledPeriods(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.Migrated(t)
	ctx := context.Background()

	meteringPointID := insertTestMeteringPoint(t, ctx, pool)

	if _, err := pool.Exec(ctx, `
		INSERT INTO energy.supply_periods (metering_point_id, customer_id, start, "end", status)
		VALUES ($1, 1001, '2026-01-01T00:00:00Z', '2026-02-01T00:00:00Z', 'Cancelled')`, meteringPointID); err != nil {
		t.Fatalf("insert cancelled period: %v", err)
	}

	if _, err := pool.Exec(ctx, `
		INSERT INTO energy.supply_periods (metering_point_id, customer_id, start, "end", status)
		VALUES ($1, 1002, '2026-01-15T00:00:00Z', '2026-03-01T00:00:00Z', 'Active')`, meteringPointID); err != nil {
		t.Fatalf("insert overlapping active period against a cancelled one: err = %v, want no error", err)
	}
}

// TestSupplyPeriods_ExclusionConstraintAdmitsAdjacentNonCancelledPeriods
// proves the constraint's half-open '[)' boundary (energy inventory §3.2,
// §2.3's Overlaps predicate; .NET asserts this directly in
// SupplyPeriodTests.cs:8-12, Adjacent_periods_do_not_overlap): a period
// ending exactly when the next one starts does not overlap it, so both may
// exist even though both are non-Cancelled — this is exactly the shape a
// supply-period switch produces (the new period starts precisely where the
// ended one stops, so a strict '[]' boundary would reject every legitimate
// switch). Neither of the two tests above probes the boundary itself —
// mutating '[)' to '[]' leaves both green — so this is the one that must
// flip: the shared instant 2026-02-01T00:00:00Z, inclusive on the first
// period's end and inclusive on the second period's start, only collides
// under '[]'.
func TestSupplyPeriods_ExclusionConstraintAdmitsAdjacentNonCancelledPeriods(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.Migrated(t)
	ctx := context.Background()

	meteringPointID := insertTestMeteringPoint(t, ctx, pool)

	if _, err := pool.Exec(ctx, `
		INSERT INTO energy.supply_periods (metering_point_id, customer_id, start, "end", status)
		VALUES ($1, 1001, '2026-01-01T00:00:00Z', '2026-02-01T00:00:00Z', 'Ended')`, meteringPointID); err != nil {
		t.Fatalf("insert first period: %v", err)
	}

	if _, err := pool.Exec(ctx, `
		INSERT INTO energy.supply_periods (metering_point_id, customer_id, start, "end", status)
		VALUES ($1, 1002, '2026-02-01T00:00:00Z', '2026-03-01T00:00:00Z', 'Active')`, meteringPointID); err != nil {
		t.Fatalf("insert second period starting exactly when the first ends: %v, want no error (half-open '[)' boundary — SupplyPeriodTests.cs's Adjacent_periods_do_not_overlap)", err)
	}
}

// TestMeters_ActiveMeterUniqueIsPartial proves ux_meters_metering_point_id_active
// is a partial unique index (WHERE removed_at IS NULL): at most one live
// (removed_at IS NULL) meter may exist per metering point, but any number of
// removed ones may — and once the live meter is itself removed, a new live
// meter may be installed (energy inventory §2.2/§3).
func TestMeters_ActiveMeterUniqueIsPartial(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.Migrated(t)
	ctx := context.Background()

	meteringPointID := insertTestMeteringPoint(t, ctx, pool)

	if _, err := pool.Exec(ctx, `
		INSERT INTO energy.meters (metering_point_id, meter_number, installed_at, removed_at)
		VALUES ($1, 'M-1', '2026-01-01T00:00:00Z', NULL)`, meteringPointID); err != nil {
		t.Fatalf("insert first live meter: %v", err)
	}
	_, err := pool.Exec(ctx, `
		INSERT INTO energy.meters (metering_point_id, meter_number, installed_at, removed_at)
		VALUES ($1, 'M-2', '2026-02-01T00:00:00Z', NULL)`, meteringPointID)
	if !isUniqueViolation(err) {
		t.Fatalf("insert second live meter: err = %v, want a unique_violation", err)
	}

	// Any number of removed meters may coexist: the partiality of the index
	// is what makes this legal, unlike a plain UNIQUE (metering_point_id).
	if _, err := pool.Exec(ctx, `
		INSERT INTO energy.meters (metering_point_id, meter_number, installed_at, removed_at)
		VALUES ($1, 'M-3', '2025-01-01T00:00:00Z', '2025-06-01T00:00:00Z')`, meteringPointID); err != nil {
		t.Fatalf("insert first removed meter: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO energy.meters (metering_point_id, meter_number, installed_at, removed_at)
		VALUES ($1, 'M-4', '2025-06-01T00:00:00Z', '2025-12-01T00:00:00Z')`, meteringPointID); err != nil {
		t.Fatalf("insert second removed meter: %v, want no error (the unique index is partial)", err)
	}

	// Removing the live meter frees the slot for a new one.
	if _, err := pool.Exec(ctx, `UPDATE energy.meters SET removed_at = '2026-03-01T00:00:00Z' WHERE metering_point_id = $1 AND removed_at IS NULL`, meteringPointID); err != nil {
		t.Fatalf("remove the live meter: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO energy.meters (metering_point_id, meter_number, installed_at, removed_at)
		VALUES ($1, 'M-5', '2026-03-01T00:00:00Z', NULL)`, meteringPointID); err != nil {
		t.Fatalf("insert a new live meter after removing the old one: %v, want no error", err)
	}
}

// TestConsumptionIntervals_EnsurePartitionCreatesMonthlyPartition proves
// energy.ensure_consumption_partition (energy inventory §3.3, ported
// verbatim from the .NET migration) creates a real, correctly-bounded
// monthly partition on demand, and that a row whose start falls in that
// month can then be written. 2031-03 is chosen because it falls well
// outside the ±12 month window the migration itself pre-creates around the
// real clock (energy inventory §3.3), so this test can only pass if the
// function itself works, not because the partition already existed.
func TestConsumptionIntervals_EnsurePartitionCreatesMonthlyPartition(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.Migrated(t)
	ctx := context.Background()

	if _, err := pool.Exec(ctx, `SELECT energy.ensure_consumption_partition('2031-03-10'::date)`); err != nil {
		t.Fatalf("ensure_consumption_partition: %v", err)
	}
	// Idempotent: a second call for the same month must not error (the
	// function's own CREATE TABLE IF NOT EXISTS).
	if _, err := pool.Exec(ctx, `SELECT energy.ensure_consumption_partition('2031-03-25'::date)`); err != nil {
		t.Fatalf("ensure_consumption_partition, second call for the same month: %v", err)
	}

	var bound string
	err := pool.QueryRow(ctx, `
		SELECT pg_get_expr(c.relpartbound, c.oid)
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'energy' AND c.relname = 'consumption_intervals_2031_03'`).Scan(&bound)
	if err != nil {
		t.Fatalf("find partition consumption_intervals_2031_03: %v (want a partition table with this exact name — YYYY_MM of the truncated month)", err)
	}
	if !strings.Contains(bound, "2031-03-01") || !strings.Contains(bound, "2031-04-01") {
		t.Errorf("consumption_intervals_2031_03 bound = %q, want it to span [2031-03-01, 2031-04-01)", bound)
	}

	meteringPointID := insertTestMeteringPoint(t, ctx, pool)
	if _, err := pool.Exec(ctx, `
		INSERT INTO energy.consumption_intervals (metering_point_id, start, "end", quantity_kwh, quality, source, received_at)
		VALUES ($1, '2031-03-10T00:00:00Z', '2031-03-10T01:00:00Z', 1.5, 'Measured', 'Elhub', now())`, meteringPointID); err != nil {
		t.Fatalf("insert a consumption interval into the newly created partition: %v", err)
	}

	var rowsInPartition int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM energy.consumption_intervals_2031_03`).Scan(&rowsInPartition); err != nil {
		t.Fatalf("count rows in partition: %v", err)
	}
	if rowsInPartition != 1 {
		t.Errorf("consumption_intervals_2031_03 has %d row(s), want 1 (the written interval should have routed into this partition)", rowsInPartition)
	}
}

// TestCommunicationsBaseline_AppliesAndIsIdempotent proves
// 00006_communications_baseline.sql applies, rolls back, and re-applies
// cleanly, and that the tenant drop landed exactly where the inventory says
// it should: exactly the 19 tables the keep/drop verdict leaves (the
// inventory's 21 entities minus inbound_receipts and inbound_email_jobs,
// communications inventory §7, §9) and no tenant_id column anywhere in the
// schema. The up runs to the head, so the list also holds the two tables
// 00092_communications_inbound.sql adds back in its own shape.
func TestCommunicationsBaseline_AppliesAndIsIdempotent(t *testing.T) {
	t.Parallel()
	url := testdb.MigratedURL(t)
	applyUpDownUp(t, url, 6) // 00006_communications_baseline.sql

	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	wantTables := []string{
		"ai_interactions",
		"attachment_cleanup_records",
		"attachment_uploads",
		"channel_credentials",
		"channel_sync", // 00092's
		"channels",
		"conversation_customer_candidates",
		"conversation_message_mentions", // 00152's
		"conversation_messages",
		"conversation_participants",
		"conversation_read_states",
		"conversation_tags",
		"conversations",
		"idempotency_records",
		"inbound_receipts", // 00092's
		"mailbox_marks",    // 00094's
		"message_attachments",
		"message_deliveries",
		"message_events",
		"messenger_parts",      // 00130's
		"messenger_sync",       // 00130's
		"messenger_watermarks", // 00130's
		"outbox_jobs",
		"participant_contact_hints", // 00139's
		"participant_profiles",      // 00130's
		"participants",
		"suppressions",
		"tags",
	}
	rows, err := pool.Query(ctx, `
		SELECT c.relname
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'communications' AND c.relkind = 'r'
		ORDER BY c.relname`)
	if err != nil {
		t.Fatalf("query tables: %v", err)
	}
	var gotTables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan table name: %v", err)
		}
		gotTables = append(gotTables, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	if !equalStrings(gotTables, wantTables) {
		t.Fatalf("tables = %v, want %v", gotTables, wantTables)
	}

	var tenantIDColumns int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'communications' AND column_name = 'tenant_id'`).Scan(&tenantIDColumns); err != nil {
		t.Fatalf("count tenant_id columns: %v", err)
	}
	if tenantIDColumns != 0 {
		t.Errorf("found %d tenant_id column(s) in schema communications, want 0", tenantIDColumns)
	}
}

// insertTestChannel inserts one minimal SMTP channel and returns its id.
// The address is derived from the id so repeat calls within one test never
// collide with ux_channels_type_address.
func insertTestChannel(t *testing.T, ctx context.Context, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := pool.Exec(ctx, `
		INSERT INTO communications.channels (id, type, address, created_at)
		VALUES ($1, 'email', $2, now())`, id, id.String()+"@example.com"); err != nil {
		t.Fatalf("insert channel: %v", err)
	}
	return id
}

// insertTestConversation inserts one minimal conversation on channelID and
// returns its id.
func insertTestConversation(t *testing.T, ctx context.Context, pool *pgxpool.Pool, channelID uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := pool.Exec(ctx, `
		INSERT INTO communications.conversations (id, channel_id, last_activity_at, created_at)
		VALUES ($1, $2, now(), now())`, id, channelID); err != nil {
		t.Fatalf("insert conversation: %v", err)
	}
	return id
}

// insertTestConversationMessage inserts one minimal outbound message on
// conversationID and returns its id.
func insertTestConversationMessage(t *testing.T, ctx context.Context, pool *pgxpool.Pool, conversationID uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := pool.Exec(ctx, `
		INSERT INTO communications.conversation_messages (id, conversation_id, direction, occurred_at, created_at)
		VALUES ($1, $2, 'outbound', now(), now())`, id, conversationID); err != nil {
		t.Fatalf("insert conversation message: %v", err)
	}
	return id
}

// TestCommunicationsBaseline_ConversationsFeedIndexIsFullyDescending pins
// spec D6 and dispatch correction 1: the .NET index is
// (tenant_id ASC, status DESC, last_activity_at DESC) with a *positional*
// descending-flag array keyed by column position, not name. Dropping the
// leading tenant_id column means the remaining flags must shift left too —
// the natural-looking mistranslation "(status, last_activity_at DESC)"
// (status left ascending) is wrong. This reads the direction bits straight
// from pg_index (not the migration's DDL text), so it fails if either
// column's DESC flag is ever dropped or the two columns are reordered.
func TestCommunicationsBaseline_ConversationsFeedIndexIsFullyDescending(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.Migrated(t)
	ctx := context.Background()

	cols := indexColumns(t, ctx, pool, "communications", "ix_conversations_status_last_activity_at")
	if !equalStrings(cols, []string{"status", "last_activity_at"}) {
		t.Fatalf("ix_conversations_status_last_activity_at columns = %v, want [status last_activity_at]", cols)
	}
	directions := indexColumnDirections(t, ctx, pool, "communications", "ix_conversations_status_last_activity_at")
	if len(directions) != 2 || !directions[0] || !directions[1] {
		t.Errorf("ix_conversations_status_last_activity_at descending flags = %v, want [true true] (both status and last_activity_at descending, per D6)", directions)
	}
}

// TestCommunicationsBaseline_MessageEventsDeliveryIdIsRestrict pins
// dispatch correction 2 and inventory §10 item 8, §12.1, §19.1 item 6:
// message_events.delivery_id → message_deliveries is the only RESTRICT FK
// between the two tables retention batch-deletes together, and it dictates
// delete order — message_events before message_deliveries. A delivery
// still referenced by an event cannot be deleted; porting this FK as
// Cascade would silently corrupt the event log during retention, and NO
// ACTION (the FK default) would raise a different SQLSTATE than a literal
// RESTRICT does (see isRestrictViolation's comment) — either mistake trips
// this test.
func TestCommunicationsBaseline_MessageEventsDeliveryIdIsRestrict(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.Migrated(t)
	ctx := context.Background()

	channelID := insertTestChannel(t, ctx, pool)
	conversationID := insertTestConversation(t, ctx, pool, channelID)
	messageID := insertTestConversationMessage(t, ctx, pool, conversationID)

	deliveryID := uuid.New()
	if _, err := pool.Exec(ctx, `
		INSERT INTO communications.message_deliveries (id, message_id, recipient_address, recipient_type, attempts, created_at)
		VALUES ($1, $2, 'customer@example.com', 'to', 0, now())`, deliveryID, messageID); err != nil {
		t.Fatalf("insert message delivery: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO communications.message_events (id, message_id, delivery_id, event_type, occurred_at)
		VALUES ($1, $2, $3, 'accepted', now())`, uuid.New(), messageID, deliveryID); err != nil {
		t.Fatalf("insert message event: %v", err)
	}

	_, err := pool.Exec(ctx, `DELETE FROM communications.message_deliveries WHERE id = $1`, deliveryID)
	if !isRestrictViolation(err) {
		t.Fatalf("delete a delivery referenced by an event: err = %v, want a restrict_violation", err)
	}
}

// TestCommunicationsBaseline_ChannelRestrictsProtectHistory pins the
// schema's other two RESTRICT FKs, which the brief undercounted (dispatch
// correction 2): conversations.channel_id and participants.channel_id →
// channels are also RESTRICT, so a channel with any conversation or
// participant history cannot be deleted — channels are deactivated via
// is_active = false instead (inventory §10 item 9).
func TestCommunicationsBaseline_ChannelRestrictsProtectHistory(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.Migrated(t)
	ctx := context.Background()

	channelWithConversation := insertTestChannel(t, ctx, pool)
	insertTestConversation(t, ctx, pool, channelWithConversation)
	_, err := pool.Exec(ctx, `DELETE FROM communications.channels WHERE id = $1`, channelWithConversation)
	if !isRestrictViolation(err) {
		t.Fatalf("delete a channel with a conversation: err = %v, want a restrict_violation", err)
	}

	channelWithParticipant := insertTestChannel(t, ctx, pool)
	if _, err := pool.Exec(ctx, `
		INSERT INTO communications.participants (id, channel_id, address, created_at)
		VALUES ($1, $2, 'someone@example.com', now())`, uuid.New(), channelWithParticipant); err != nil {
		t.Fatalf("insert participant: %v", err)
	}
	_, err = pool.Exec(ctx, `DELETE FROM communications.channels WHERE id = $1`, channelWithParticipant)
	if !isRestrictViolation(err) {
		t.Fatalf("delete a channel with a participant: err = %v, want a restrict_violation", err)
	}
}

// TestCommunicationsBaseline_MessageDirectionAcceptsDotNetsFullDomain pins
// the CHECK on conversation_messages.direction — new in this port; .NET has
// no CHECK here at all (inventory §10 item 7) — against .NET's own
// Direction domain: {inbound, outbound, internal_note}, all three accepted,
// anything else rejected.
//
// Task 7 fix round 2 correction (design doc §1.1's correction): an earlier
// version of this test (then named
// TestCommunicationsBaseline_MessageDirectionRejectsInbound) asserted the
// opposite of its last assertion — that "inbound" must be *rejected*,
// because this port's own writers (the composer's reply and note paths)
// never produce it. That reasoning was wrong: narrowing the CHECK to this
// port's current writers, rather than matching .NET's declared domain, made
// an inbound row impossible to insert even from a test fixture, which in
// turn made the real recipient-resolution query
// (GetLatestInboundParticipantAddress) permanently unexercisable on its
// success branch — no fixture could ever drive it there, so a test seam
// added to compensate only relocated the blindness. This port still never
// writes "inbound" in production (design doc §1.1: the inbound worker was
// the only writer and it is out of scope, so recipients_missing still fires
// for every conversation this port's own API can create) — but a fixture
// now can, which is exactly what conversations_reply_test.go's own fixtures
// rely on.
func TestCommunicationsBaseline_MessageDirectionAcceptsDotNetsFullDomain(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.Migrated(t)
	ctx := context.Background()

	channelID := insertTestChannel(t, ctx, pool)
	conversationID := insertTestConversation(t, ctx, pool, channelID)

	for _, direction := range []string{"outbound", "internal_note", "inbound"} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO communications.conversation_messages (id, conversation_id, direction, occurred_at, created_at)
			VALUES ($1, $2, $3, now(), now())`, uuid.New(), conversationID, direction); err != nil {
			t.Errorf("insert a %q message: %v, want no error", direction, err)
		}
	}

	_, err := pool.Exec(ctx, `
		INSERT INTO communications.conversation_messages (id, conversation_id, direction, occurred_at, created_at)
		VALUES ($1, $2, 'bogus', now(), now())`, uuid.New(), conversationID)
	if !isCheckViolation(err) {
		t.Fatalf("insert a bogus-direction message: err = %v, want a check_violation", err)
	}
}

// TestCommunicationsBaseline_DDLDefaultsMatchDotNetInitialisers pins spec
// D4 (and D2's attachment_uploads.scan_status ruling): every column whose
// only .NET default was a C# property initialiser with no DDL counterpart
// gets a real DDL default here, so a Go insert that omits the column gets
// the value every real write path produces instead of a NOT NULL violation
// (inventory §10 item 10, §19.1 item 4).
func TestCommunicationsBaseline_DDLDefaultsMatchDotNetInitialisers(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.Migrated(t)
	ctx := context.Background()

	channelID := insertTestChannel(t, ctx, pool)

	var conversationStatus string
	if err := pool.QueryRow(ctx, `
		INSERT INTO communications.conversations (id, channel_id, last_activity_at, created_at)
		VALUES ($1, $2, now(), now()) RETURNING status`, uuid.New(), channelID).Scan(&conversationStatus); err != nil {
		t.Fatalf("insert conversation without status: %v", err)
	}
	if conversationStatus != "open" {
		t.Errorf("conversations.status default = %q, want %q", conversationStatus, "open")
	}

	conversationID := insertTestConversation(t, ctx, pool, channelID)
	messageID := insertTestConversationMessage(t, ctx, pool, conversationID)

	var deliveryStatus string
	if err := pool.QueryRow(ctx, `
		INSERT INTO communications.message_deliveries (id, message_id, recipient_address, recipient_type, attempts, created_at)
		VALUES ($1, $2, 'customer@example.com', 'to', 0, now()) RETURNING status`, uuid.New(), messageID).Scan(&deliveryStatus); err != nil {
		t.Fatalf("insert message delivery without status: %v", err)
	}
	if deliveryStatus != "queued" {
		t.Errorf("message_deliveries.status default = %q, want %q", deliveryStatus, "queued")
	}

	var outboxStatus string
	if err := pool.QueryRow(ctx, `
		INSERT INTO communications.outbox_jobs (id, message_id, attempts, next_attempt_at, created_at)
		VALUES ($1, $2, 0, now(), now()) RETURNING status`, uuid.New(), messageID).Scan(&outboxStatus); err != nil {
		t.Fatalf("insert outbox job without status: %v", err)
	}
	if outboxStatus != "pending" {
		t.Errorf("outbox_jobs.status default = %q, want %q", outboxStatus, "pending")
	}

	var cleanupStatus string
	if err := pool.QueryRow(ctx, `
		INSERT INTO communications.attachment_cleanup_records (id, storage_key, attempts, next_attempt_at, created_at)
		VALUES ($1, 'attachments/x', 0, now(), now()) RETURNING status`, uuid.New()).Scan(&cleanupStatus); err != nil {
		t.Fatalf("insert attachment cleanup record without status: %v", err)
	}
	if cleanupStatus != "pending" {
		t.Errorf("attachment_cleanup_records.status default = %q, want %q", cleanupStatus, "pending")
	}

	participantID := uuid.New()
	if _, err := pool.Exec(ctx, `
		INSERT INTO communications.participants (id, channel_id, address, created_at)
		VALUES ($1, $2, 'someone@example.com', now())`, participantID, channelID); err != nil {
		t.Fatalf("insert participant: %v", err)
	}
	var role string
	if err := pool.QueryRow(ctx, `
		INSERT INTO communications.conversation_participants (conversation_id, participant_id)
		VALUES ($1, $2) RETURNING role`, conversationID, participantID).Scan(&role); err != nil {
		t.Fatalf("insert conversation participant without role: %v", err)
	}
	if role != "participant" {
		t.Errorf("conversation_participants.role default = %q, want %q", role, "participant")
	}

	var uploadScanStatus string
	if err := pool.QueryRow(ctx, `
		INSERT INTO communications.attachment_uploads (id, conversation_id, uploaded_by_user_id, file_name, content_type, size_bytes, content_hash, storage_key, is_inline, idempotency_key, expires_at, created_at)
		VALUES ($1, $2, $3, 'invoice.pdf', 'application/pdf', 1024, 'deadbeef', 'attachments/y', false, 'idem-key-1', now() + interval '24 hours', now())
		RETURNING scan_status`, uuid.New(), conversationID, uuid.New()).Scan(&uploadScanStatus); err != nil {
		t.Fatalf("insert attachment upload without scan_status: %v", err)
	}
	if uploadScanStatus != "clean" {
		t.Errorf("attachment_uploads.scan_status default = %q, want %q (D2: nothing to scan post-port, so uploads are born ready)", uploadScanStatus, "clean")
	}

	var attachmentScanStatus string
	if err := pool.QueryRow(ctx, `
		INSERT INTO communications.message_attachments (id, message_id, file_name, content_type, size_bytes, content_hash, storage_key, is_inline, created_at)
		VALUES ($1, $2, 'invoice.pdf', 'application/pdf', 1024, 'deadbeef', 'attachments/z', false, now())
		RETURNING scan_status`, uuid.New(), messageID).Scan(&attachmentScanStatus); err != nil {
		t.Fatalf("insert message attachment without scan_status: %v", err)
	}
	if attachmentScanStatus != "clean" {
		t.Errorf("message_attachments.scan_status default = %q, want %q (kept consistent with attachment_uploads: the composer's reply promotion is the only surviving writer, and it always writes \"clean\")", attachmentScanStatus, "clean")
	}
}

// isCheckViolation reports whether err is Postgres SQL state 23514
// (check_violation), what a CHECK constraint raises.
func isCheckViolation(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	return pgErr.Code == "23514"
}

// isExclusionViolation reports whether err is Postgres SQL state 23P01
// (exclusion_violation), what a GiST EXCLUDE USING constraint raises.
func isExclusionViolation(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	return pgErr.Code == "23P01"
}

// isRestrictViolation reports whether err is Postgres SQL state 23001
// (restrict_violation), what a literal `ON DELETE RESTRICT` FK raises —
// distinct from 23503 (foreign_key_violation), which is what the FK default
// (NO ACTION) raises instead.
func isRestrictViolation(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	return pgErr.Code == "23001"
}

// insertTestProduct inserts one tax category, one product referencing it, and
// returns the product's id. It exists only to satisfy products' NOT NULL/
// Restrict tax_category_id FK for tests that need a real product row.
func insertTestProduct(t *testing.T, ctx context.Context, pool *pgxpool.Pool) int32 {
	t.Helper()
	var taxCategoryID int32
	if err := pool.QueryRow(ctx, `INSERT INTO products.tax_categories (name, kind, rate, created_at, updated_at) VALUES ('Standard', 'Standard', 0.25, now(), now()) RETURNING id`).Scan(&taxCategoryID); err != nil {
		t.Fatalf("insert tax category: %v", err)
	}
	var productID int32
	if err := pool.QueryRow(ctx, `INSERT INTO products.products (name, type, status, tax_category_id, created_at, updated_at) VALUES ('Test product', 'Goods', 'Draft', $1, now(), now()) RETURNING id`, taxCategoryID).Scan(&productID); err != nil {
		t.Fatalf("insert product: %v", err)
	}
	return productID
}

// TestTimeBaseline_AppliesAndIsIdempotent proves 00010_time_baseline.sql
// applies, rolls back and re-applies cleanly — its schema is named after a
// SQL keyword, so the unquoted `time.` qualifier is itself under test here —
// and that a person's rate card is unique per (user, valid_from).
func TestTimeBaseline_AppliesAndIsIdempotent(t *testing.T) {
	t.Parallel()
	url := testdb.MigratedURL(t)
	applyUpDownUp(t, url, 10) // 00010_time_baseline.sql

	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	rows, err := pool.Query(ctx, `SELECT table_name FROM information_schema.tables WHERE table_schema = 'time' ORDER BY table_name`)
	if err != nil {
		t.Fatalf("query tables: %v", err)
	}
	gotTables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect tables: %v", err)
	}
	if want := []string{"entries", "person_rates", "settings", "week_announced", "week_submissions"}; !equalStrings(gotTables, want) {
		t.Errorf("tables = %v, want %v", gotTables, want)
	}

	if cols := indexColumns(t, ctx, pool, "time", "ux_person_rates_user_id_valid_from"); !equalStrings(cols, []string{"user_id", "valid_from"}) {
		t.Errorf("ux_person_rates_user_id_valid_from columns = %v, want [user_id valid_from]", cols)
	}
	if cols := primaryKeyColumns(t, ctx, pool, "time", "week_submissions"); !equalStrings(cols, []string{"user_id", "week_start"}) {
		t.Errorf("week_submissions primary key columns = %v, want [user_id week_start]", cols)
	}
}

// TestProjectsMilestones_AppliesAndIsIdempotent proves
// 00011_projects_milestones.sql applies, rolls back and re-applies cleanly:
// projects.billing_milestones exists with its two indexes (design §3.2's
// manual order and the partial one over the two open statuses), and
// projects.billing_lines gained its own budget columns (§3.1).
func TestProjectsMilestones_AppliesAndIsIdempotent(t *testing.T) {
	t.Parallel()
	url := testdb.MigratedURL(t)
	applyUpDownUp(t, url, 11) // 00011_projects_milestones.sql

	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	var hasTable bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM information_schema.tables
		WHERE table_schema = 'projects' AND table_name = 'billing_milestones')`).Scan(&hasTable); err != nil {
		t.Fatalf("check billing_milestones exists: %v", err)
	}
	if !hasTable {
		t.Fatal("projects.billing_milestones does not exist")
	}

	if cols := indexColumns(t, ctx, pool, "projects", "ix_billing_milestones_project_id_position"); !equalStrings(cols, []string{"project_id", "position"}) {
		t.Errorf("ix_billing_milestones_project_id_position columns = %v, want [project_id position]", cols)
	}
	if cols := indexColumns(t, ctx, pool, "projects", "ix_billing_milestones_project_id_planned_date_open"); !equalStrings(cols, []string{"project_id", "planned_date"}) {
		t.Errorf("ix_billing_milestones_project_id_planned_date_open columns = %v, want [project_id planned_date]", cols)
	}
	var predicate string
	if err := pool.QueryRow(ctx, `
		SELECT pg_get_expr(i.indpred, i.indrelid)
		FROM pg_index i
		JOIN pg_class ic ON ic.oid = i.indexrelid
		JOIN pg_namespace n ON n.oid = ic.relnamespace
		WHERE n.nspname = 'projects' AND ic.relname = 'ix_billing_milestones_project_id_planned_date_open'`).Scan(&predicate); err != nil {
		t.Fatalf("query partial index predicate: %v", err)
	}
	if want := "((status)::text = ANY ((ARRAY['planned'::character varying, 'ready'::character varying])::text[]))"; predicate != want {
		t.Errorf("partial index predicate = %q, want %q", predicate, want)
	}

	for _, col := range []string{"budget_hours", "budget_amount"} {
		var hasColumn bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_schema = 'projects' AND table_name = 'billing_lines' AND column_name = $1)`, col).Scan(&hasColumn); err != nil {
			t.Fatalf("check billing_lines.%s exists: %v", col, err)
		}
		if !hasColumn {
			t.Errorf("projects.billing_lines has no %s column", col)
		}
	}

	// A flat amount remembers the currency it was entered in (design §3.2): a
	// cancelled milestone is exempt from the project's currency guard and can
	// outlive a currency change, so the column is what keeps its number
	// meaning what it meant. char(3), like the project's own currency.
	var dataType, maxLength string
	if err := pool.QueryRow(ctx, `
		SELECT data_type, coalesce(character_maximum_length::text, '')
		FROM information_schema.columns
		WHERE table_schema = 'projects' AND table_name = 'billing_milestones'
		  AND column_name = 'amount_currency'`).Scan(&dataType, &maxLength); err != nil {
		t.Fatalf("check billing_milestones.amount_currency: %v", err)
	}
	if dataType != "character" || maxLength != "3" {
		t.Errorf("amount_currency is %s(%s), want character(3)", dataType, maxLength)
	}
}

// TestProjectsWorkTypes_AppliesAndIsIdempotent proves
// 00031_projects_work_types.sql applies, rolls back and re-applies cleanly,
// and pins what the work types design (D1) rests on: both percentages at
// numeric(6,2) — greater than zero and at most 1000 with two decimals is Go's
// rule, the column is what holds it — the in-module foreign key to the
// project, and the unique index on the project and the name's lower case,
// whose 23505 is the duplicate-name 409. A plain (project_id, name) index
// would let "Overtid" and "overtid" both in.
func TestProjectsWorkTypes_AppliesAndIsIdempotent(t *testing.T) {
	t.Parallel()
	url := testdb.MigratedURL(t)
	applyUpDownUp(t, url, 31) // 00031_projects_work_types.sql

	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	var columns string
	if err := pool.QueryRow(ctx, `
		SELECT coalesce(string_agg(column_name || ':' || data_type
		       || CASE WHEN data_type = 'numeric' THEN '(' || numeric_precision || ',' || numeric_scale || ')'
		               WHEN data_type = 'character varying' THEN '(' || character_maximum_length || ')'
		               ELSE '' END
		       || ':' || is_nullable, ',' ORDER BY ordinal_position), 'MISSING')
		FROM information_schema.columns
		WHERE table_schema = 'projects' AND table_name = 'work_types'`).Scan(&columns); err != nil {
		t.Fatalf("read projects.work_types columns: %v", err)
	}
	want := "id:integer:NO,project_id:integer:NO,name:character varying(100):NO," +
		"bill_multiplier_percent:numeric(6,2):NO,cost_multiplier_percent:numeric(6,2):NO," +
		"active:boolean:NO,created_at:timestamp with time zone:NO,updated_at:timestamp with time zone:NO"
	if columns != want {
		t.Errorf("projects.work_types columns = %q, want %q", columns, want)
	}

	var projectKeys int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM pg_constraint c
		JOIN pg_class t ON t.oid = c.conrelid
		JOIN pg_namespace n ON n.oid = t.relnamespace
		JOIN pg_class r ON r.oid = c.confrelid
		WHERE n.nspname = 'projects' AND t.relname = 'work_types' AND c.contype = 'f' AND r.relname = 'projects'`).Scan(&projectKeys); err != nil {
		t.Fatalf("count the work types' foreign keys: %v", err)
	}
	if projectKeys != 1 {
		t.Errorf("foreign keys from work_types to projects = %d, want 1", projectKeys)
	}

	def := indexDefinition(t, ctx, pool, "projects", "ux_work_types_project_id_name")
	if !strings.Contains(def, "CREATE UNIQUE INDEX") || !strings.Contains(def, "(project_id, lower((name)::text))") {
		t.Errorf("ux_work_types_project_id_name = %q, want UNIQUE on (project_id, lower(name))", def)
	}
}

// TestTimeWorkTypes_AppliesAndIsIdempotent proves 00032_time_work_types.sql
// applies, rolls back and re-applies cleanly, and pins the entry's work-type
// snapshot (work types design D3): the type's opaque id, its name at the
// name column's width, and the two multipliers at the scale projects stores
// them in — all nullable, NULL being "ordinary hours". COLLATE "C": the
// underscore must sort as a character, not be skipped.
func TestTimeWorkTypes_AppliesAndIsIdempotent(t *testing.T) {
	t.Parallel()
	url := testdb.MigratedURL(t)
	applyUpDownUp(t, url, 32) // 00032_time_work_types.sql

	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	var columns string
	if err := pool.QueryRow(ctx, `
		SELECT coalesce(string_agg(column_name || ':' || data_type
		       || CASE WHEN data_type = 'numeric' THEN '(' || numeric_precision || ',' || numeric_scale || ')'
		               WHEN data_type = 'character varying' THEN '(' || character_maximum_length || ')'
		               ELSE '' END
		       || ':' || is_nullable, ',' ORDER BY column_name COLLATE "C"), 'MISSING')
		FROM information_schema.columns
		WHERE table_schema = 'time' AND table_name = 'entries'
		  AND column_name IN ('work_type_id', 'work_type_name', 'bill_multiplier_percent', 'cost_multiplier_percent')`).Scan(&columns); err != nil {
		t.Fatalf("read the work-type snapshot columns: %v", err)
	}
	want := "bill_multiplier_percent:numeric(6,2):YES,cost_multiplier_percent:numeric(6,2):YES," +
		"work_type_id:integer:YES,work_type_name:character varying(100):YES"
	if columns != want {
		t.Errorf("snapshot columns = %q, want %q", columns, want)
	}
}

// TestExpensesBaseline_AppliesAndIsIdempotent proves
// 00012_expenses_baseline.sql applies, rolls back and re-applies cleanly, with
// the five tables of design §3.1–3.5, the two unique indexes the module's
// refusals key on, and the seeds an installation starts with: the eight
// categories in order, the two state mileage rates, and the single settings
// row. Re-applying after a rollback re-seeds, which is what makes the down
// migration safe to use on a live database.
func TestExpensesBaseline_AppliesAndIsIdempotent(t *testing.T) {
	t.Parallel()
	url := testdb.MigratedURL(t)
	applyUpDownUp(t, url, 12) // 00012_expenses_baseline.sql

	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	rows, err := pool.Query(ctx, `SELECT table_name FROM information_schema.tables WHERE table_schema = 'expenses' ORDER BY table_name`)
	if err != nil {
		t.Fatalf("query tables: %v", err)
	}
	gotTables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect tables: %v", err)
	}
	// claims is 00013's, and counters and journal_facts 00184's, and
	// applyUpDownUp ends with every migration applied, so they stand here
	// beside the five this one creates.
	if want := []string{"attachments", "categories", "claims", "counters", "entries", "journal_facts", "rates", "settings"}; !equalStrings(gotTables, want) {
		t.Errorf("tables = %v, want %v", gotTables, want)
	}

	if cols := indexColumns(t, ctx, pool, "expenses", "ux_rates_kind_valid_from"); !equalStrings(cols, []string{"kind", "valid_from"}) {
		t.Errorf("ux_rates_kind_valid_from columns = %v, want [kind valid_from]", cols)
	}

	// The two partial indexes the tracks after approval read through. Their
	// predicates are pinned as well as their columns: an index whose WHERE no
	// longer matches the queries' own is an index Postgres silently stops
	// using, and the first symptom is a sequential scan on every dashboard
	// paint. The payroll one is the only index that serves
	// StatsReimbursementsWaiting, which has no user predicate at all.
	//
	// applyUpDownUp ends with every migration applied, so the invoicing one is
	// 00014's predicate here, not the one this migration created — see
	// TestExpensesToInvoiceIndex_ReplacesTheOneNoReadCouldUse for why it was
	// replaced.
	for _, want := range []struct {
		name      string
		columns   []string
		predicate string
	}{
		{
			"ix_entries_reimbursement_waiting", []string{"user_id", "entry_date"},
			"WHERE (((status)::text = 'approved'::text) AND (reimbursed_at IS NULL))",
		},
		{
			"ix_entries_to_invoice", []string{"project_id", "entry_date"},
			"WHERE (billable AND (invoiced_at IS NULL))",
		},
	} {
		if cols := indexColumns(t, ctx, pool, "expenses", want.name); !equalStrings(cols, want.columns) {
			t.Errorf("%s columns = %v, want %v", want.name, cols, want.columns)
		}
		var def string
		if err := pool.QueryRow(ctx, `
			SELECT pg_get_indexdef(i.indexrelid)
			FROM pg_index i
			JOIN pg_class ic ON ic.oid = i.indexrelid
			JOIN pg_namespace n ON n.oid = ic.relnamespace
			WHERE n.nspname = 'expenses' AND ic.relname = $1`, want.name).Scan(&def); err != nil {
			t.Fatalf("query %s: %v", want.name, err)
		}
		if !strings.HasSuffix(def, want.predicate) {
			t.Errorf("%s = %q, want it to end in %q", want.name, def, want.predicate)
		}
	}

	// The category name is unique on lower(name), so the index is over an
	// expression rather than a column and reads back as one unnamed member.
	var nameIndex string
	if err := pool.QueryRow(ctx, `
		SELECT pg_get_indexdef(i.indexrelid)
		FROM pg_index i
		JOIN pg_class ic ON ic.oid = i.indexrelid
		JOIN pg_namespace n ON n.oid = ic.relnamespace
		WHERE n.nspname = 'expenses' AND ic.relname = 'ux_categories_name_lower'`).Scan(&nameIndex); err != nil {
		t.Fatalf("query ux_categories_name_lower: %v", err)
	}
	if !strings.Contains(nameIndex, "UNIQUE") || !strings.Contains(nameIndex, "lower((name)::text)") {
		t.Errorf("ux_categories_name_lower = %q, want a unique index over lower(name)", nameIndex)
	}

	seededRows, err := pool.Query(ctx, `SELECT name FROM expenses.categories ORDER BY position`)
	if err != nil {
		t.Fatalf("query categories: %v", err)
	}
	gotCategories, err := pgx.CollectRows(seededRows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect categories: %v", err)
	}
	wantCategories := []string{"Materials", "Subcontractor", "Equipment hire", "Travel", "Accommodation", "Meals", "Phone and internet", "Other"}
	if !equalStrings(gotCategories, wantCategories) {
		t.Errorf("seeded categories = %v, want %v", gotCategories, wantCategories)
	}

	var rateCount, settingsCount int
	// This migration's own seeds are the two mileage rates; 00013 adds the per
	// diem ones, which the test of that migration pins.
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM expenses.rates
		WHERE source = 'State rate' AND kind IN ('mileage', 'mileage_passenger')`).Scan(&rateCount); err != nil {
		t.Fatalf("count seeded rates: %v", err)
	}
	if rateCount != 2 {
		t.Errorf("seeded rates = %d, want the two state mileage rates", rateCount)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM expenses.settings`).Scan(&settingsCount); err != nil {
		t.Fatalf("count settings: %v", err)
	}
	if settingsCount != 1 {
		t.Errorf("settings rows = %d, want the single row", settingsCount)
	}
	// And "one row" is the table's own rule: a second row is refused by the
	// database, not merely never written by the module.
	if _, err := pool.Exec(ctx, `
		INSERT INTO expenses.settings (id, default_currency, default_markup_percent, updated_at)
		VALUES (2, 'NOK', 0, now())`); !isUniqueViolation(err) {
		t.Errorf("a second settings row: %v, want a unique violation from ux_settings_single_row", err)
	}
}

// TestExpensesClaims_AppliesAndIsIdempotent proves 00013_expenses_claims.sql
// applies, rolls back and re-applies cleanly, with the travel claim table of
// design §3.6, the four indexes it reads through, the cascade that takes a
// claim's lines with it, and the six per diem rates the state agreement sets.
func TestExpensesClaims_AppliesAndIsIdempotent(t *testing.T) {
	t.Parallel()
	url := testdb.MigratedURL(t)
	applyUpDownUp(t, url, 13) // 00013_expenses_claims.sql

	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	rows, err := pool.Query(ctx, `SELECT table_name FROM information_schema.tables WHERE table_schema = 'expenses' ORDER BY table_name`)
	if err != nil {
		t.Fatalf("query tables: %v", err)
	}
	gotTables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect tables: %v", err)
	}
	// counters and journal_facts are 00184's: every migration is applied.
	if want := []string{"attachments", "categories", "claims", "counters", "entries", "journal_facts", "rates", "settings"}; !equalStrings(gotTables, want) {
		t.Errorf("tables = %v, want %v", gotTables, want)
	}

	// The business time zone 00013 gave this module is the workspace's since
	// 00054 (TestWorkspaceTimeZone_AppliesAndIsIdempotent pins the move): no
	// column of that name remains here.
	var zoneColumns int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
		WHERE table_schema = 'expenses' AND table_name = 'settings' AND column_name = 'time_zone'`).
		Scan(&zoneColumns); err != nil {
		t.Fatalf("count the settings' time zone column: %v", err)
	}
	if zoneColumns != 0 {
		t.Errorf("expenses.settings still has a time_zone column; the zone is the workspace's since 00054")
	}

	// The claim indexes, predicates included, mirroring 00012's for the
	// entries: a claim is a unit of approval and of payroll exactly as a
	// standalone line is, and the queries that page each of those tracks read
	// through these.
	for _, want := range []struct {
		name      string
		columns   []string
		predicate string
	}{
		{"ix_claims_user_id_departure_at", []string{"user_id", "departure_at"}, ""},
		{"ix_claims_project_id_departure_at", []string{"project_id", "departure_at"}, ""},
		{"ix_claims_submitted", []string{"status"}, "WHERE ((status)::text = 'submitted'::text)"},
		{
			"ix_claims_reimbursement_waiting", []string{"user_id", "departure_at"},
			"WHERE (((status)::text = 'approved'::text) AND (reimbursed_at IS NULL))",
		},
		// One per diem day per claim per date, guarded in Go under the claim's
		// row lock and here as the backstop. Partial: a trip may hold any
		// number of outlays and mileage lines on one date.
		{
			"ux_entries_claim_per_diem_day", []string{"claim_id", "entry_date"},
			"WHERE ((kind)::text = 'per_diem'::text)",
		},
	} {
		if cols := indexColumns(t, ctx, pool, "expenses", want.name); !equalStrings(cols, want.columns) {
			t.Errorf("%s columns = %v, want %v", want.name, cols, want.columns)
		}
		var def string
		if err := pool.QueryRow(ctx, `
			SELECT pg_get_indexdef(i.indexrelid)
			FROM pg_index i
			JOIN pg_class ic ON ic.oid = i.indexrelid
			JOIN pg_namespace n ON n.oid = ic.relnamespace
			WHERE n.nspname = 'expenses' AND ic.relname = $1`, want.name).Scan(&def); err != nil {
			t.Fatalf("query %s: %v", want.name, err)
		}
		if want.predicate != "" && !strings.HasSuffix(def, want.predicate) {
			t.Errorf("%s = %q, want it to end in %q", want.name, def, want.predicate)
		}
		if want.predicate == "" && strings.Contains(def, " WHERE ") {
			t.Errorf("%s = %q, want no predicate", want.name, def)
		}
	}

	// A claim's lines are the claim's: deleting it takes them, and their
	// receipts follow through the cascade 00012 already gave attachments.
	var deleteRule string
	if err := pool.QueryRow(ctx, `
		SELECT confdeltype FROM pg_constraint c
		JOIN pg_class t ON t.oid = c.conrelid
		JOIN pg_namespace n ON n.oid = t.relnamespace
		WHERE n.nspname = 'expenses' AND t.relname = 'entries' AND c.contype = 'f'
		  AND c.conname = 'fk_entries_claim_id'`).Scan(&deleteRule); err != nil {
		t.Fatalf("query the claim foreign key: %v", err)
	}
	if deleteRule != "c" {
		t.Errorf("entries.claim_id delete rule = %q, want %q (ON DELETE CASCADE)", deleteRule, "c")
	}

	// The seeds of design §3.4 (delivery B), verified against the state's
	// agreement. per_diem_overnight_other is deliberately not among them.
	seeded, err := pool.Query(ctx, `
		SELECT kind, value::text, coalesce(currency, ''), valid_from::text
		FROM expenses.rates WHERE source = 'State rate' AND kind <> 'mileage' AND kind <> 'mileage_passenger'
		ORDER BY kind`)
	if err != nil {
		t.Fatalf("query the per diem seeds: %v", err)
	}
	type seededRate struct {
		Kind      string
		Value     string
		Currency  string
		ValidFrom string
	}
	got, err := pgx.CollectRows(seeded, pgx.RowToStructByPos[seededRate])
	if err != nil {
		t.Fatalf("collect the per diem seeds: %v", err)
	}
	want := []seededRate{
		{"meal_breakfast_percent", "20.00", "", "2026-01-01"},
		{"meal_dinner_percent", "50.00", "", "2026-01-01"},
		{"meal_lunch_percent", "30.00", "", "2026-01-01"},
		{"per_diem_6_12", "397.00", "NOK", "2026-01-01"},
		{"per_diem_over_12", "736.00", "NOK", "2026-01-01"},
		{"per_diem_overnight_hotel", "1012.00", "NOK", "2026-01-01"},
	}
	if len(got) != len(want) {
		t.Fatalf("seeded per diem rates = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("seeded rate %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// TestExpensesClaims_AppliesOverACompanysOwnPerDiemRate is the migration
// meeting a database the product has already been used on. Delivery A shipped
// POST /rates accepting every per diem and meal kind, so an administrator
// preparing for travel claims can already have entered the very rows this
// migration seeds — on 2026-01-01, which is when the agreement took effect and
// therefore the obvious day to enter. ux_rates_kind_valid_from admits one row
// per kind and day, so a plain INSERT would abort the migration and leave the
// tenant's server refusing to start, fixable only by hand in the database.
//
// The company's own figure wins: it is a rate an administrator entered on
// purpose, and POST /rates/reset is the door that puts the shipped one back on
// request.
func TestExpensesClaims_AppliesOverACompanysOwnPerDiemRate(t *testing.T) {
	t.Parallel()
	url := testdb.URL(t)
	ctx := context.Background()

	migrateTo(t, url, 12)
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	// One money kind and one percentage kind, because the seeds are of both.
	if _, err := pool.Exec(ctx, `
		INSERT INTO expenses.rates (kind, valid_from, value, currency, source, created_at, updated_at) VALUES
		    ('per_diem_6_12',       DATE '2026-01-01', 410.00, 'NOK', 'Vår egen sats', now(), now()),
		    ('meal_lunch_percent',  DATE '2026-01-01',  25.00, NULL,  'Vår egen sats', now(), now())`); err != nil {
		t.Fatalf("enter the company's own per diem rates on delivery A: %v", err)
	}

	migrateTo(t, url, 13)

	// Their figures stand, under their own label.
	for _, want := range []struct{ kind, value, source string }{
		{"per_diem_6_12", "410.00", "Vår egen sats"},
		{"meal_lunch_percent", "25.00", "Vår egen sats"},
	} {
		var value, source string
		if err := pool.QueryRow(ctx, `
			SELECT value::text, source FROM expenses.rates
			WHERE kind = $1 AND valid_from = DATE '2026-01-01'`, want.kind).Scan(&value, &source); err != nil {
			t.Fatalf("read %s after the migration: %v", want.kind, err)
		}
		if value != want.value || source != want.source {
			t.Errorf("%s = %s (%s), want the company's own %s (%s) left alone",
				want.kind, value, source, want.value, want.source)
		}
	}
	// And the kinds they had not entered were seeded as usual.
	var shipped int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM expenses.rates
		WHERE source = 'State rate' AND kind LIKE 'per_diem%' OR source = 'State rate' AND kind LIKE 'meal%'`).
		Scan(&shipped); err != nil {
		t.Fatalf("count the seeds: %v", err)
	}
	if shipped != 4 {
		t.Errorf("%d shipped per diem rates, want the four kinds the company had not entered", shipped)
	}
}

// TestExpensesClaims_TheDownMigrationKeepsACompanysOwnRates pins what the down
// migration's seed identity actually means. It deletes the rows it wrote by
// (kind, valid_from, source), so:
//
//   - a rate the company entered on a day of its own survives, whatever kind it
//     is — that is the case the identity exists for;
//   - a shipped row the company **edited in place but left labelled "State
//     rate"** goes with the rest, because ux_rates_kind_valid_from admits only
//     one row per kind and day and nothing else distinguishes it. Relabelling it
//     as their own is what spares it, which is the same signal
//     POST /rates/reset reads.
//
// The second half is a documented consequence rather than a wish, so it is
// pinned here: a later change to either the delete or the label would fail with
// the reason written down beside it.
func TestExpensesClaims_TheDownMigrationKeepsACompanysOwnRates(t *testing.T) {
	t.Parallel()
	url := testdb.URL(t)
	ctx := context.Background()

	migrateTo(t, url, 13)
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	// A company's own rate, on a day the product does not ship, and a shipped
	// row they have overwritten without relabelling.
	if _, err := pool.Exec(ctx, `
		INSERT INTO expenses.rates (kind, valid_from, value, currency, source, created_at, updated_at)
		VALUES ('per_diem_6_12', DATE '2026-02-01', 410.00, 'NOK', 'Vår egen sats', now(), now())`); err != nil {
		t.Fatalf("insert the company's own rate: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE expenses.rates SET value = 500.00
		WHERE kind = 'per_diem_6_12' AND valid_from = DATE '2026-01-01'`); err != nil {
		t.Fatalf("edit the shipped rate: %v", err)
	}

	migrateTo(t, url, 12)

	var own string
	if err := pool.QueryRow(ctx, `
		SELECT value::text FROM expenses.rates
		WHERE kind = 'per_diem_6_12' AND valid_from = DATE '2026-02-01'`).Scan(&own); err != nil {
		t.Fatalf("the company's own rate did not survive the rollback: %v", err)
	}
	if own != "410.00" {
		t.Errorf("the company's own rate = %s, want 410.00 untouched", own)
	}
	var shipped int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM expenses.rates
		WHERE kind = 'per_diem_6_12' AND valid_from = DATE '2026-01-01'`).Scan(&shipped); err != nil {
		t.Fatalf("count the shipped row: %v", err)
	}
	if shipped != 0 {
		t.Errorf("the edited shipped row is still there, want the rollback to take it with the rest of its seeds")
	}
}

// TestExpensesToInvoiceIndex_ReplacesTheOneNoReadCouldUse proves
// 00014_expenses_to_invoice_index.sql applies, rolls back and re-applies
// cleanly, and pins both predicates: the one the reads can use, and 00012's,
// which a rollback has to put back exactly.
//
// The predicate is the whole point of the migration. 00012's named `status`,
// which on a travel claim's line is the default 'draft' nobody reads — every
// read of this module judges a line by its *unit*, COALESCE(claim.status,
// entry.status) — so an approved trip's billable line is ready to invoice
// while its own column says otherwise, and the index could not find it. The
// planner did not choose it at all: measured on a 206 000-row table, dropping
// it changed neither the plan nor the buffers, while the predicate below cut
// the candidate rows from 6 100 to 1 357 and the heap blocks from 226 to 149.
// If a later change puts `status` back into this predicate, it is dead weight
// again and this test is what says so.
func TestExpensesToInvoiceIndex_ReplacesTheOneNoReadCouldUse(t *testing.T) {
	t.Parallel()
	url := testdb.MigratedURL(t)
	applyUpDownUp(t, url, 14) // 00014_expenses_to_invoice_index.sql

	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	if cols := indexColumns(t, ctx, pool, "expenses", "ix_entries_to_invoice"); !equalStrings(cols, []string{"project_id", "entry_date"}) {
		t.Errorf("ix_entries_to_invoice columns = %v, want [project_id entry_date]", cols)
	}
	if def := indexDefinition(t, ctx, pool, "expenses", "ix_entries_to_invoice"); !strings.HasSuffix(def, "WHERE (billable AND (invoiced_at IS NULL))") {
		t.Errorf("ix_entries_to_invoice = %q, want it to end in WHERE (billable AND (invoiced_at IS NULL))", def)
	}

	// Down puts 00012's index back exactly, so an installation that rolls this
	// migration back is the installation 00012 described.
	migrateTo(t, url, 13)
	want := "WHERE (((status)::text = 'approved'::text) AND billable AND (invoiced_at IS NULL))"
	if def := indexDefinition(t, ctx, pool, "expenses", "ix_entries_to_invoice"); !strings.HasSuffix(def, want) {
		t.Errorf("after the rollback ix_entries_to_invoice = %q, want it to end in %q", def, want)
	}
}

// TestExpensesSupplierInvoices_AppliesAndIsIdempotent proves
// 00033_expenses_supplier_invoices.sql applies, rolls back and re-applies
// cleanly, and pins what the supplier invoices design (D1) rests on: the two
// columns at their widths, and expenses.owes_employee — IMMUTABLE, boolean,
// and the whole truth table of the rule every owes-the-employee query calls
// instead of writing it out. The Down is pinned as well: a supplier invoice
// left behind becomes the company-paid outlay the old inline predicate owes
// nobody for, and the function and the columns are gone.
func TestExpensesSupplierInvoices_AppliesAndIsIdempotent(t *testing.T) {
	t.Parallel()
	url := testdb.MigratedURL(t)
	applyUpDownUp(t, url, 33) // 00033_expenses_supplier_invoices.sql

	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	var columns string
	if err := pool.QueryRow(ctx, `
		SELECT coalesce(string_agg(column_name || ':' || data_type
		       || CASE WHEN data_type = 'character varying' THEN '(' || character_maximum_length || ')'
		               ELSE '' END
		       || ':' || is_nullable, ',' ORDER BY column_name COLLATE "C"), 'MISSING')
		FROM information_schema.columns
		WHERE table_schema = 'expenses' AND table_name = 'entries'
		  AND column_name IN ('supplier_invoice_number', 'supplier_due_date')`).Scan(&columns); err != nil {
		t.Fatalf("read the supplier invoice columns: %v", err)
	}
	if want := "supplier_due_date:date:YES,supplier_invoice_number:character varying(100):YES"; columns != want {
		t.Errorf("supplier invoice columns = %q, want %q", columns, want)
	}

	var volatility, returns string
	if err := pool.QueryRow(ctx, `
		SELECT p.provolatile::text, pg_catalog.format_type(p.prorettype, NULL)
		FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE n.nspname = 'expenses' AND p.proname = 'owes_employee'`).Scan(&volatility, &returns); err != nil {
		t.Fatalf("read expenses.owes_employee: %v", err)
	}
	if volatility != "i" || returns != "boolean" {
		t.Errorf("expenses.owes_employee is volatility %q returning %q, want IMMUTABLE (i) returning boolean", volatility, returns)
	}

	employee, company := "employee", "company"
	for _, c := range []struct {
		kind   string
		paidBy *string
		want   bool
	}{
		{"outlay", &employee, true},
		{"outlay", &company, false},
		{"outlay", nil, false},
		{"mileage", nil, true},
		{"per_diem", nil, true},
		{"supplier_invoice", &company, false},
		{"supplier_invoice", &employee, false},
		{"supplier_invoice", nil, false},
	} {
		var got bool
		if err := pool.QueryRow(ctx, `SELECT expenses.owes_employee($1, $2)`, c.kind, c.paidBy).Scan(&got); err != nil {
			t.Fatalf("expenses.owes_employee(%s): %v", c.kind, err)
		}
		if got != c.want {
			payer := "NULL"
			if c.paidBy != nil {
				payer = *c.paidBy
			}
			t.Errorf("expenses.owes_employee(%s, %s) = %v, want %v", c.kind, payer, got, c.want)
		}
	}

	// A supplier invoice recorded before a rollback is still nobody's money
	// after it: the Down makes it the company-paid outlay it would have been.
	if _, err := pool.Exec(ctx, `
		INSERT INTO expenses.entries (user_id, created_by_user_id, kind, entry_date, description,
		    currency, gross_amount, paid_by, supplier, supplier_invoice_number, project_id,
		    created_at, updated_at)
		VALUES ($1, $1, 'supplier_invoice', DATE '2026-03-10', 'Rørleggerarbeid', 'NOK', 1000.00,
		    'company', 'Rør & Varme AS', 'F-1', 1001, now(), now())`, uuid.New()); err != nil {
		t.Fatalf("seed a supplier invoice: %v", err)
	}
	migrateTo(t, url, 32)
	var kind, paidBy string
	if err := pool.QueryRow(ctx, `SELECT kind, paid_by FROM expenses.entries WHERE description = 'Rørleggerarbeid'`).Scan(&kind, &paidBy); err != nil {
		t.Fatalf("read the rolled-back invoice: %v", err)
	}
	if kind != "outlay" || paidBy != "company" {
		t.Errorf("after the rollback the invoice is kind %q paid by %q, want a company-paid outlay", kind, paidBy)
	}
	var functions, left int
	if err := pool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		        WHERE n.nspname = 'expenses' AND p.proname = 'owes_employee'),
		       (SELECT count(*) FROM information_schema.columns
		        WHERE table_schema = 'expenses' AND table_name = 'entries'
		          AND column_name IN ('supplier_invoice_number', 'supplier_due_date'))`).Scan(&functions, &left); err != nil {
		t.Fatalf("read what the rollback left: %v", err)
	}
	if functions != 0 || left != 0 {
		t.Errorf("after the rollback %d owes_employee functions and %d supplier columns remain, want none", functions, left)
	}
}

// TestInvoicesBaseline_AppliesAndIsIdempotent proves
// 00034_invoices_baseline.sql applies, rolls back and re-applies cleanly, and
// pins what the invoices foundation design rests on: the seven tables, the one
// settings row and its CHECK, no counter row until something is issued (D2),
// the nine seeded VAT codes with one open 2026 period each — 6 as E and 7 as O
// — and the rules the database holds itself: the rate periods' exclusion (D3),
// the draft/number CHECK and the delivery CHECK (D4), and the three
// immutability triggers (D9).
func TestInvoicesBaseline_AppliesAndIsIdempotent(t *testing.T) {
	t.Parallel()
	url := testdb.MigratedURL(t)
	applyUpDownUp(t, url, 34) // 00034_invoices_baseline.sql

	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	rows, err := pool.Query(ctx, `SELECT table_name FROM information_schema.tables WHERE table_schema = 'invoices' ORDER BY table_name`)
	if err != nil {
		t.Fatalf("query tables: %v", err)
	}
	gotTables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect tables: %v", err)
	}
	// deliveries, erased_customers and payments are 00035's,
	// access_point_credentials and transmissions 00036's, line_releases,
	// line_sources and timesheet_rows 00040's, and the bank, rate, reminder,
	// charge, hold and hand-off tables 00041's, and the payment credentials,
	// settings, pay links, attempts and day reconciliations 00046's, and the
	// billing runs and their items 00079's, and tax_category_vat_codes 00118's, and the bank feed's connection and accounts 00178's, and journal_facts 00180's, and write_offs 00182's, and the customer's credit 00197's, and the consumer provider's credentials, lookups, mandates and claims 00201's, and send all's batches and jobs 00205's; applyUpDownUp ends with every migration applied, so they stand here
	// beside the seven this one creates.
	if want := []string{"access_point_credentials", "avtalegiro_claims", "avtalegiro_mandates", "bank_feed_accounts", "bank_feed_connections", "bank_files", "bank_import_accounts", "bank_transaction_events",
		"bank_transactions", "billing_run_items", "billing_runs", "charge_payments", "charge_waivers", "collection_handoffs", "collection_rates",
		"consumer_lookups", "consumer_provider_credentials", "counters",
		"credit_merges", "credit_refunds", "customer_credits", "customer_reminder_policies", "deliveries", "erased_customers", "exchange_differences", "exchange_rates", "invoice_holds", "invoices", "journal_facts", "line_releases",
		"line_sources", "lines", "manual_deliveries", "order_allocations_taken", "overdue_announced", "pay_links", "payment_attempts", "payment_provider_credentials",
		"payment_settings", "payments", "quick_requests", "rate_fetches", "reminder_print_batches", "reminder_runs",
		"reminder_settings", "reminders", "send_batches", "send_jobs", "settings", "tax_category_vat_codes", "timesheet_rows", "transmissions", "vat_code_rates", "vat_codes",
		"vat_summaries", "vipps_day_reconciliations", "write_offs"}; !equalStrings(gotTables, want) {
		t.Errorf("tables = %v, want %v", gotTables, want)
	}

	var settingsRows, counterRows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM invoices.settings WHERE id = 1 AND legal_name = '' AND series_start = 1 AND default_payment_terms_days = 14 AND default_currency = 'NOK'`).Scan(&settingsRows); err != nil {
		t.Fatalf("count settings: %v", err)
	}
	if settingsRows != 1 {
		t.Errorf("settings rows = %d, want the one empty row", settingsRows)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO invoices.settings (id, updated_at) VALUES (2, now())`); !isCheckViolation(err) {
		t.Errorf("a second settings row: %v, want a check violation from ck_settings_single_row", err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM invoices.counters`).Scan(&counterRows); err != nil {
		t.Fatalf("count counters: %v", err)
	}
	if counterRows != 0 {
		t.Errorf("counter rows = %d, want none until something is issued", counterRows)
	}

	codeRows, err := pool.Query(ctx, `
		SELECT c.code || ':' || c.ehf_category || ':' || c.saf_t_code || ':' || r.rate_percent::text || ':' || r.valid_from::text || ':' || coalesce(r.valid_to::text, 'open')
		FROM invoices.vat_codes c JOIN invoices.vat_code_rates r ON r.vat_code_id = c.id
		ORDER BY c.id`)
	if err != nil {
		t.Fatalf("query codes: %v", err)
	}
	gotCodes, err := pgx.CollectRows(codeRows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect codes: %v", err)
	}
	wantCodes := []string{
		"3:S:3:25.00:2026-01-01:open", "31:S:31:15.00:2026-01-01:open", "32:S:32:11.11:2026-01-01:open",
		"33:S:33:12.00:2026-01-01:open", "5:Z:5:0.00:2026-01-01:open", "51:AE:51:0.00:2026-01-01:open",
		"52:G:52:0.00:2026-01-01:open", "6:E:6:0.00:2026-01-01:open", "7:O:7:0.00:2026-01-01:open",
		// 00078's: the north's household exemption (energy consumption billing design D8).
		"5N:Z:5:0.00:2026-01-01:open",
	}
	if !equalStrings(gotCodes, wantCodes) {
		t.Errorf("seeded codes = %v, want %v", gotCodes, wantCodes)
	}

	// The rate periods of one code never overlap, inclusive at both ends.
	if _, err := pool.Exec(ctx, `INSERT INTO invoices.vat_code_rates (vat_code_id, rate_percent, valid_from, created_at) VALUES (1, 26, DATE '2027-01-01', now())`); !isExclusionViolation(err) {
		t.Errorf("an overlapping period: %v, want an exclusion violation", err)
	}
	// A reason is required unless the category is S; the category is UNCL5305's.
	if _, err := pool.Exec(ctx, `INSERT INTO invoices.vat_codes (code, name, saf_t_code, ehf_category, created_at, updated_at) VALUES ('X', 'X', '5', 'Z', now(), now())`); !isCheckViolation(err) {
		t.Errorf("a Z code without a reason: %v, want a check violation", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO invoices.vat_codes (code, name, saf_t_code, ehf_category, created_at, updated_at) VALUES ('Y', 'Y', '3', 'Q', now(), now())`); !isCheckViolation(err) {
		t.Errorf("an unknown category: %v, want a check violation", err)
	}
	// The code label is unique ignoring case.
	if _, err := pool.Exec(ctx, `INSERT INTO invoices.vat_codes (code, name, saf_t_code, ehf_category, created_at, updated_at) VALUES ('3', 'Again', '3', 'S', now(), now())`); !isUniqueViolation(err) {
		t.Errorf("a second code 3: %v, want a unique violation", err)
	}

	// A draft has no number; a number is an issued document's; delivery is a
	// day, a period with from <= to, or nothing.
	for _, bad := range []string{
		`INSERT INTO invoices.invoices (kind, status, number, customer_id, created_by_user_id, created_at, updated_at) VALUES ('invoice', 'draft', 7, 1, gen_random_uuid(), now(), now())`,
		`INSERT INTO invoices.invoices (kind, status, customer_id, created_by_user_id, created_at, updated_at) VALUES ('invoice', 'issued', 1, gen_random_uuid(), now(), now())`,
		`INSERT INTO invoices.invoices (kind, customer_id, delivery_date, delivery_from, created_by_user_id, created_at, updated_at) VALUES ('invoice', 1, DATE '2026-09-01', DATE '2026-09-01', gen_random_uuid(), now(), now())`,
		`INSERT INTO invoices.invoices (kind, customer_id, delivery_from, delivery_to, created_by_user_id, created_at, updated_at) VALUES ('invoice', 1, DATE '2026-09-02', DATE '2026-09-01', gen_random_uuid(), now(), now())`,
		`INSERT INTO invoices.invoices (kind, customer_id, created_by_user_id, created_at, updated_at) VALUES ('credit_note', 1, gen_random_uuid(), now(), now())`,
		// An issued document without its snapshot's names, and an issued
		// invoice without a due date — or a draft with one.
		`INSERT INTO invoices.invoices (kind, status, number, customer_id, issue_date, due_date, exchange_rate_date, seller_legal_name, issued_at, created_by_user_id, created_at, updated_at) VALUES ('invoice', 'issued', 8, 1, DATE '2026-09-12', DATE '2026-09-26', DATE '2026-09-12', 'Selger AS', now(), gen_random_uuid(), now(), now())`,
		`INSERT INTO invoices.invoices (kind, status, number, customer_id, issue_date, exchange_rate_date, seller_legal_name, buyer_name, issued_at, created_by_user_id, created_at, updated_at) VALUES ('invoice', 'issued', 9, 1, DATE '2026-09-12', DATE '2026-09-12', 'Selger AS', 'Kunde AS', now(), gen_random_uuid(), now(), now())`,
		`INSERT INTO invoices.invoices (kind, customer_id, due_date, created_by_user_id, created_at, updated_at) VALUES ('invoice', 1, DATE '2026-09-26', gen_random_uuid(), now(), now())`,
	} {
		if _, err := pool.Exec(ctx, bad); !isCheckViolation(err) {
			t.Errorf("%s: %v, want a check violation", bad, err)
		}
	}

	// The buyer snapshot is as wide as what customers lets a customer hold — a
	// name, a legal name and an address line are up to 255 there — so a valid
	// customer never fails an issue on length (22001).
	widthRows, err := pool.Query(ctx, `
		SELECT column_name || ':' || character_maximum_length::text
		FROM information_schema.columns
		WHERE table_schema = 'invoices' AND table_name = 'invoices'
		  AND column_name IN ('buyer_name', 'buyer_address_line1', 'buyer_address_line2')
		ORDER BY column_name`)
	if err != nil {
		t.Fatalf("query buyer widths: %v", err)
	}
	gotWidths, err := pgx.CollectRows(widthRows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect buyer widths: %v", err)
	}
	if want := []string{"buyer_address_line1:255", "buyer_address_line2:255", "buyer_name:255"}; !equalStrings(gotWidths, want) {
		t.Errorf("buyer snapshot widths = %v, want %v", gotWidths, want)
	}

	triggerRows, err := pool.Query(ctx, `
		SELECT c.relname || ':' || t.tgname
		FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'invoices' AND NOT t.tgisinternal
		ORDER BY 1`)
	if err != nil {
		t.Fatalf("query triggers: %v", err)
	}
	gotTriggers, err := pgx.CollectRows(triggerRows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect triggers: %v", err)
	}
	// The four on deliveries and payments are 00035's, the two on
	// transmissions 00036's, the three on line_releases, line_sources and
	// timesheet_rows 00040's, the twenty on the receivables' tables 00041's,
	// and the seven on the payments port's tables 00046's, as above;
	// tr_payments_received is 00150's, the journal's five and
	// tr_payments_removed 00180's, the four on write_offs 00182's, and send all's two 00205's.
	if want := []string{
		"avtalegiro_claims:tr_avtalegiro_claims_immutable",
		"bank_files:tr_bank_files_immutable", "bank_import_accounts:tr_bank_import_accounts_immutable",
		"bank_transaction_events:tr_bank_transaction_events_immutable", "bank_transactions:tr_bank_transactions_immutable",
		"charge_payments:tr_charge_payments_immutable", "charge_payments:tr_charge_payments_journal_registered",
		"charge_payments:tr_charge_payments_journal_removed", "charge_payments:tr_charge_payments_parent",
		"charge_waivers:tr_charge_waivers_immutable", "charge_waivers:tr_charge_waivers_parent",
		"collection_handoffs:tr_collection_handoffs_immutable", "collection_handoffs:tr_collection_handoffs_parent",
		"collection_rates:tr_collection_rates_append_only",
		"credit_merges:tr_credit_merges_changed", "credit_merges:tr_credit_merges_immutable", "credit_merges:tr_credit_merges_journal",
		"credit_refunds:tr_credit_refunds_guard", "credit_refunds:tr_credit_refunds_immutable",
		"customer_credits:tr_customer_credits_changed", "customer_credits:tr_customer_credits_guard",
		"customer_credits:tr_customer_credits_immutable", "customer_credits:tr_customer_credits_journal",
		"deliveries:tr_deliveries_immutable", "deliveries:tr_deliveries_parent",
		"exchange_differences:tr_exchange_differences_immutable", "exchange_differences:tr_exchange_differences_journal",
		"exchange_rates:tr_exchange_rates_fetched", "exchange_rates:tr_exchange_rates_overwrite",
		"invoice_holds:tr_invoice_holds_immutable", "invoice_holds:tr_invoice_holds_parent",
		"invoices:tr_invoices_immutable", "journal_facts:tr_journal_facts_immutable",
		"line_releases:tr_line_releases_immutable", "line_sources:tr_line_sources_immutable",
		"lines:tr_lines_immutable",
		"manual_deliveries:tr_manual_deliveries_immutable", "manual_deliveries:tr_manual_deliveries_parent",
		"pay_links:tr_pay_links_immutable", "pay_links:tr_pay_links_parent",
		"payment_attempts:tr_payment_attempts_immutable", "payment_attempts:tr_payment_attempts_parent",
		"payment_attempts:tr_payment_attempts_reference", "payment_settings:tr_payment_settings_kept",
		"payments:tr_payments_amount_nok", "payments:tr_payments_immutable", "payments:tr_payments_journal_registered", "payments:tr_payments_journal_removed",
		"payments:tr_payments_parent", "payments:tr_payments_received", "payments:tr_payments_removed", "quick_requests:tr_quick_requests_immutable",
		"reminder_print_batches:tr_reminder_print_batches_immutable", "reminder_runs:tr_reminder_runs_immutable",
		"reminder_settings:tr_reminder_settings_kept",
		"reminders:tr_reminders_immutable", "reminders:tr_reminders_parent",
		"send_batches:tr_send_batches_immutable", "send_jobs:tr_send_jobs_immutable",
		"timesheet_rows:tr_timesheet_rows_immutable",
		"transmissions:tr_transmissions_immutable", "transmissions:tr_transmissions_parent",
		"vat_summaries:tr_vat_summaries_immutable",
		"vipps_day_reconciliations:tr_vipps_day_reconciliations_immutable",
		"write_offs:tr_write_offs_amount_nok", "write_offs:tr_write_offs_immutable", "write_offs:tr_write_offs_journal_made",
		"write_offs:tr_write_offs_journal_undone",
		"write_offs:tr_write_offs_parent",
	}; !equalStrings(gotTriggers, want) {
		t.Errorf("triggers = %v, want %v", gotTriggers, want)
	}
}

// invoicesPhase1BObjects is what 00035 adds to the invoices schema, as found:
// its tables, its triggers (table:trigger:function), its two CHECKs, its
// functions with their volatility, parallel safety and return type, and its
// indexes as Postgres prints them (name:definition).
func invoicesPhase1BObjects(t *testing.T, ctx context.Context, pool *pgxpool.Pool) (tables, triggers, checks, functions, indexes []string) {
	t.Helper()
	collect := func(what, sql string) []string {
		t.Helper()
		rows, err := pool.Query(ctx, sql)
		if err != nil {
			t.Fatalf("query %s: %v", what, err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatalf("collect %s: %v", what, err)
		}
		return got
	}
	tables = collect("tables", `
		SELECT table_name FROM information_schema.tables
		WHERE table_schema = 'invoices' AND table_name IN ('payments', 'deliveries', 'erased_customers')
		ORDER BY table_name`)
	triggers = collect("triggers", `
		SELECT c.relname || ':' || t.tgname || ':' || p.proname
		FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_proc p ON p.oid = t.tgfoid
		WHERE n.nspname = 'invoices' AND NOT t.tgisinternal AND c.relname IN ('payments', 'deliveries')
		  AND t.tgname <> 'tr_payments_received' -- 00150's, not this migration's
		  AND t.tgname NOT IN ('tr_payments_journal_registered', 'tr_payments_journal_removed',
		      'tr_payments_removed') -- 00180's, pinned by its own test
		ORDER BY 1`)
	checks = collect("checks", `
		SELECT conname FROM pg_constraint
		WHERE connamespace = 'invoices'::regnamespace AND conname IN ('ck_payments_amount', 'ck_payments_removal')
		ORDER BY 1`)
	functions = collect("functions", `
		SELECT p.proname || ':' || p.provolatile::text || ':' || p.proparallel::text || ':' || pg_catalog.format_type(p.prorettype, NULL)
		FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE n.nspname = 'invoices' AND p.proname IN ('document_state', 'refuse_payment_change',
		    'refuse_payment_on_unissued', 'refuse_delivery_change', 'guard_delivery_insert')
		ORDER BY 1`)
	indexes = collect("indexes", `
		SELECT indexname || ':' || indexdef FROM pg_indexes
		WHERE schemaname = 'invoices' AND tablename IN ('payments', 'deliveries') AND indexname LIKE 'ix\_%'
		  AND indexname <> 'ix_payments_bank_transaction' -- 00041's, pinned by its own test
		  AND indexname <> 'ix_payments_vipps_paid_on' -- 00046's, pinned by its own test
		  AND indexname <> 'ix_payments_write_off' -- 00182's
		ORDER BY 1`)
	return tables, triggers, checks, functions, indexes
}

// checkViolationOf reports whether err is a check violation (SQLSTATE 23514)
// raised by the constraint named constraint.
func checkViolationOf(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23514" && pgErr.ConstraintName == constraint
}

// refusedWith reports whether err is the invoices triggers' refusal: SQLSTATE
// P0001 carrying exactly message.
func refusedWith(err error, message string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "P0001" && pgErr.Message == message
}

// TestInvoicesPaymentsDelivery_AppliesAndIsIdempotent proves
// 00035_invoices_payments_delivery.sql applies, rolls back and re-applies
// cleanly, and pins what the payments and delivery design rests on: the three
// tables, the four triggers with their functions and their messages (D2, D4),
// the payments' two CHECKs, the erased-customer marker the delivery insert
// reads after its lock wait (D6), and invoices.document_state (D3) — which the
// Down drops with the rest.
func TestInvoicesPaymentsDelivery_AppliesAndIsIdempotent(t *testing.T) {
	t.Parallel()
	url := testdb.MigratedURL(t)
	applyUpDownUp(t, url, 35) // 00035_invoices_payments_delivery.sql

	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	wantTables := []string{"deliveries", "erased_customers", "payments"}
	wantTriggers := []string{
		"deliveries:tr_deliveries_immutable:refuse_delivery_change",
		"deliveries:tr_deliveries_parent:guard_delivery_insert",
		"payments:tr_payments_immutable:refuse_payment_change",
		"payments:tr_payments_parent:refuse_payment_on_unissued",
	}
	// After every migration, payments also carry 00197's amount_nok default
	// (invoices phase 6, delivery B-1); at 00035 alone they do not.
	latestTriggers := append(append(append([]string{}, wantTriggers[:2]...), "payments:tr_payments_amount_nok:guard_payment_amount_nok"), wantTriggers[2:]...)
	wantChecks := []string{"ck_payments_amount", "ck_payments_removal"}
	wantFunctions := []string{
		"document_state:i:s:text", "guard_delivery_insert:v:u:trigger", "refuse_delivery_change:v:u:trigger",
		"refuse_payment_change:v:u:trigger", "refuse_payment_on_unissued:v:u:trigger",
	}
	wantIndexes := []string{
		"ix_deliveries_invoice:CREATE INDEX ix_deliveries_invoice ON invoices.deliveries USING btree (invoice_id)",
		"ix_payments_invoice:CREATE INDEX ix_payments_invoice ON invoices.payments USING btree (invoice_id)",
		"ix_payments_invoice_live:CREATE INDEX ix_payments_invoice_live ON invoices.payments USING btree (invoice_id) WHERE (removed_at IS NULL)",
	}
	expectAll := func(when string, wantTriggers []string) {
		t.Helper()
		tables, triggers, checks, functions, indexes := invoicesPhase1BObjects(t, ctx, pool)
		if !equalStrings(tables, wantTables) {
			t.Errorf("%s: tables = %v, want %v", when, tables, wantTables)
		}
		if !equalStrings(triggers, wantTriggers) {
			t.Errorf("%s: triggers = %v, want %v", when, triggers, wantTriggers)
		}
		if !equalStrings(checks, wantChecks) {
			t.Errorf("%s: checks = %v, want %v", when, checks, wantChecks)
		}
		if !equalStrings(functions, wantFunctions) {
			t.Errorf("%s: functions = %v, want %v", when, functions, wantFunctions)
		}
		if !equalStrings(indexes, wantIndexes) {
			t.Errorf("%s: indexes = %v, want %v", when, indexes, wantIndexes)
		}
	}
	expectAll("after up", latestTriggers)

	// One draft and one issued invoice of customer 7, and a credit note of
	// the invoice.
	var draft, invoice, credit int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO invoices.invoices (kind, customer_id, created_by_user_id, created_at, updated_at)
		VALUES ('invoice', 7, gen_random_uuid(), now(), now()) RETURNING id`).Scan(&draft); err != nil {
		t.Fatalf("seed a draft: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO invoices.invoices (kind, status, number, customer_id, issue_date, due_date, exchange_rate_date,
		    seller_legal_name, buyer_name, gross_total, issued_at, created_by_user_id, created_at, updated_at)
		VALUES ('invoice', 'issued', 1, 7, DATE '2026-09-12', DATE '2026-09-26', DATE '2026-09-12',
		    'Selger AS', 'Kunde AS', 1000, now(), gen_random_uuid(), now(), now()) RETURNING id`).Scan(&invoice); err != nil {
		t.Fatalf("seed an issued invoice: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO invoices.invoices (kind, status, number, customer_id, credits_invoice_id, issue_date, exchange_rate_date,
		    seller_legal_name, buyer_name, gross_total, issued_at, created_by_user_id, created_at, updated_at)
		VALUES ('credit_note', 'issued', 2, 7, $1, DATE '2026-09-13', DATE '2026-09-13',
		    'Selger AS', 'Kunde AS', 400, now(), gen_random_uuid(), now(), now()) RETURNING id`, invoice).Scan(&credit); err != nil {
		t.Fatalf("seed an issued credit note: %v", err)
	}

	const insertPayment = `
		INSERT INTO invoices.payments (invoice_id, paid_on, amount, currency, registered_by_user_id, registered_at)
		VALUES ($1, DATE '2026-09-20', $2, 'NOK', gen_random_uuid(), now()) RETURNING id`
	const paymentNeedsIssued = "invoices: a payment needs an issued invoice"
	const paymentImmutable = "invoices: a payment registration is immutable"

	// A payment belongs to an issued invoice: never a draft's, never a
	// credit note's; and it is more than nothing.
	for name, parent := range map[string]int64{"a draft": draft, "a credit note": credit} {
		if _, err := pool.Exec(ctx, insertPayment, parent, 100); !refusedWith(err, paymentNeedsIssued) {
			t.Errorf("a payment under %s: %v, want P0001 %q", name, err, paymentNeedsIssued)
		}
	}
	if _, err := pool.Exec(ctx, insertPayment, invoice, 0); !checkViolationOf(err, "ck_payments_amount") {
		t.Errorf("a payment of 0: %v, want a check violation from ck_payments_amount", err)
	}
	var payment int64
	if err := pool.QueryRow(ctx, insertPayment, invoice, 300).Scan(&payment); err != nil {
		t.Fatalf("a payment under an issued invoice: %v", err)
	}

	// A registration is never deleted and never edited; its one write is the
	// removal, all three columns together with a reason, once.
	if _, err := pool.Exec(ctx, `DELETE FROM invoices.payments WHERE id = $1`, payment); !refusedWith(err, paymentImmutable) {
		t.Errorf("deleting a payment: %v, want P0001 %q", err, paymentImmutable)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.payments SET amount = 200 WHERE id = $1`, payment); !refusedWith(err, paymentImmutable) {
		t.Errorf("changing a payment's amount: %v, want P0001 %q", err, paymentImmutable)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.payments SET removed_at = now(), removed_by_user_id = gen_random_uuid(), removal_reason = 'Feil', amount = 200 WHERE id = $1`, payment); !refusedWith(err, paymentImmutable) {
		t.Errorf("a removal that also changes the amount: %v, want P0001 %q", err, paymentImmutable)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.payments SET removed_at = now(), removed_by_user_id = gen_random_uuid() WHERE id = $1`, payment); !checkViolationOf(err, "ck_payments_removal") {
		t.Errorf("a removal without a reason: %v, want a check violation from ck_payments_removal", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.payments SET removed_at = now(), removed_by_user_id = gen_random_uuid(), removal_reason = '' WHERE id = $1`, payment); !checkViolationOf(err, "ck_payments_removal") {
		t.Errorf("a removal with an empty reason: %v, want a check violation from ck_payments_removal", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.payments SET removed_at = now(), removed_by_user_id = gen_random_uuid(), removal_reason = 'Registrert to ganger' WHERE id = $1`, payment); err != nil {
		t.Errorf("removing a payment: %v, want it allowed", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.payments SET removal_reason = 'Feil faktura' WHERE id = $1`, payment); !refusedWith(err, paymentImmutable) {
		t.Errorf("removing a payment twice: %v, want P0001 %q", err, paymentImmutable)
	}

	// Its other write is the anonymisation's (D6): note to '', alone, on a
	// live or a removed registration, or in the removal's own statement. A
	// note is never otherwise changed, and its blanking changes nothing else.
	const insertNoted = `
		INSERT INTO invoices.payments (invoice_id, paid_on, amount, currency, note, registered_by_user_id, registered_at)
		VALUES ($1, DATE '2026-09-20', 10, 'NOK', 'Ringte fra privaten', gen_random_uuid(), now()) RETURNING id`
	var noted, removedNoted, removedAndBlanked int64
	for _, id := range []*int64{&noted, &removedNoted, &removedAndBlanked} {
		if err := pool.QueryRow(ctx, insertNoted, invoice).Scan(id); err != nil {
			t.Fatalf("a payment with a note: %v", err)
		}
	}
	for what, sql := range map[string]string{
		"changing a payment's note":                  `UPDATE invoices.payments SET note = 'Endret' WHERE id = $1`,
		"a blanking that also changes the amount":    `UPDATE invoices.payments SET note = '', amount = 20 WHERE id = $1`,
		"a blanking that also changes the reference": `UPDATE invoices.payments SET note = '', reference = 'Kari Nordmann' WHERE id = $1`,
	} {
		if _, err := pool.Exec(ctx, sql, noted); !refusedWith(err, paymentImmutable) {
			t.Errorf("%s: %v, want P0001 %q", what, err, paymentImmutable)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.payments SET note = '' WHERE id = $1`, noted); err != nil {
		t.Errorf("blanking a live payment's note: %v, want it allowed", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.payments SET note = 'Igjen' WHERE id = $1`, noted); !refusedWith(err, paymentImmutable) {
		t.Errorf("writing a blanked note again: %v, want P0001 %q", err, paymentImmutable)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.payments SET removed_at = now(), removed_by_user_id = gen_random_uuid(), removal_reason = 'Feil' WHERE id = $1`, removedNoted); err != nil {
		t.Fatalf("removing a payment with a note: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.payments SET note = '', removal_reason = 'Annen grunn' WHERE id = $1`, removedNoted); !refusedWith(err, paymentImmutable) {
		t.Errorf("a blanking that also changes the removal: %v, want P0001 %q", err, paymentImmutable)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.payments SET note = '' WHERE id = $1`, removedNoted); err != nil {
		t.Errorf("blanking a removed payment's note: %v, want it allowed", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.payments SET note = '', removed_at = now(), removed_by_user_id = gen_random_uuid(), removal_reason = 'Feil' WHERE id = $1`, removedAndBlanked); err != nil {
		t.Errorf("a removal that blanks the note in the same statement: %v, want it allowed", err)
	}
	var notes int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM invoices.payments WHERE id = ANY($1) AND note = ''`, []int64{noted, removedNoted, removedAndBlanked}).Scan(&notes); err != nil || notes != 3 {
		t.Errorf("%d of the three notes blanked (%v), want all three", notes, err)
	}

	const insertDelivery = `
		INSERT INTO invoices.deliveries (invoice_id, recipient, subject, message_id, pdf_sha256, sent_at, sent_by_user_id)
		VALUES ($1, 'kari@example.invalid', 'Faktura 1 fra Selger AS', 'a@vantigo.invalid', repeat('a', 64), now(), gen_random_uuid())
		RETURNING id, recipient`
	const deliveryNeedsIssued = "invoices: a delivery needs an issued document"
	const deliveryImmutable = "invoices: a delivery is immutable"

	// A delivery is an issued document's — an invoice's or a credit note's.
	if _, err := pool.Exec(ctx, insertDelivery, draft); !refusedWith(err, deliveryNeedsIssued) {
		t.Errorf("a delivery of a draft: %v, want P0001 %q", err, deliveryNeedsIssued)
	}
	var delivery, toCredit int64
	var recipient string
	if err := pool.QueryRow(ctx, insertDelivery, invoice).Scan(&delivery, &recipient); err != nil || recipient != "kari@example.invalid" {
		t.Fatalf("a delivery of an issued invoice: %v, recipient %q, want it written as sent", err, recipient)
	}
	if err := pool.QueryRow(ctx, insertDelivery, credit).Scan(&toCredit, &recipient); err != nil {
		t.Fatalf("a delivery of an issued credit note: %v", err)
	}

	// A delivery is never deleted, and its one write is the anonymisation's.
	if _, err := pool.Exec(ctx, `DELETE FROM invoices.deliveries WHERE id = $1`, delivery); !refusedWith(err, deliveryImmutable) {
		t.Errorf("deleting a delivery: %v, want P0001 %q", err, deliveryImmutable)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.deliveries SET subject = 'Endret' WHERE id = $1`, delivery); !refusedWith(err, deliveryImmutable) {
		t.Errorf("changing a delivery's subject: %v, want P0001 %q", err, deliveryImmutable)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.deliveries SET recipient = 'ola@example.invalid' WHERE id = $1`, delivery); !refusedWith(err, deliveryImmutable) {
		t.Errorf("changing a delivery's recipient: %v, want P0001 %q", err, deliveryImmutable)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.deliveries SET recipient = '', subject = 'Endret' WHERE id = $1`, delivery); !refusedWith(err, deliveryImmutable) {
		t.Errorf("a blanking that also changes the subject: %v, want P0001 %q", err, deliveryImmutable)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.deliveries SET recipient = '' WHERE id = $1`, delivery); err != nil {
		t.Errorf("blanking a delivery's recipient: %v, want it allowed", err)
	}

	// Once the customer is marked erased, a delivery written for one of its
	// documents keeps no address (D6).
	if _, err := pool.Exec(ctx, `INSERT INTO invoices.erased_customers (customer_id, erased_at) VALUES (7, now())`); err != nil {
		t.Fatalf("mark customer 7 erased: %v", err)
	}
	if err := pool.QueryRow(ctx, insertDelivery, invoice).Scan(&delivery, &recipient); err != nil || recipient != "" {
		t.Errorf("a delivery after the erase: %v, recipient %q, want it written with the address blanked", err, recipient)
	}
	// And a payment registered for one of its invoices keeps no staff note.
	var lateNote string
	if err := pool.QueryRow(ctx, `
		INSERT INTO invoices.payments (invoice_id, paid_on, amount, currency, note, registered_by_user_id, registered_at)
		VALUES ($1, DATE '2026-09-21', 10, 'NOK', 'Ringte fra privaten', gen_random_uuid(), now()) RETURNING note`, invoice).Scan(&lateNote); err != nil || lateNote != "" {
		t.Errorf("a payment after the erase: %v, note %q, want it written with the note blanked", err, lateNote)
	}

	// 00180's Down refuses while the sales journal holds a fact, and the
	// payments above wrote some: the log is emptied by hand first, past its
	// append-only trigger, as only a test may.
	for _, sql := range []string{
		`ALTER TABLE invoices.journal_facts DISABLE TRIGGER tr_journal_facts_immutable`,
		`DELETE FROM invoices.journal_facts`,
		`DELETE FROM invoices.counters WHERE counter_name = 'journal'`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("empty the journal: %v", err)
		}
	}

	// Down drops all of it, document_state included, and leaves 1A's schema.
	migrateTo(t, url, 34)
	tables, triggers, checks, functions, indexes := invoicesPhase1BObjects(t, ctx, pool)
	if len(tables) != 0 || len(triggers) != 0 || len(checks) != 0 || len(functions) != 0 || len(indexes) != 0 {
		t.Errorf("after down: tables %v, triggers %v, checks %v, functions %v, indexes %v remain, want none", tables, triggers, checks, functions, indexes)
	}
	var invoicesLeft int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM invoices.invoices`).Scan(&invoicesLeft); err != nil || invoicesLeft != 3 {
		t.Errorf("after down: %d documents (%v), want the three 1A rows kept", invoicesLeft, err)
	}
	migrateTo(t, url, 35)
	expectAll("after up again", wantTriggers)
}

// invoicesEhfKidObjects is what 00036 adds to the invoices schema, as found:
// its columns on the existing tables (table.column), its tables, its triggers
// (table:trigger:function), its CHECKs, its functions and its indexes as
// Postgres prints them (name:definition).
func invoicesEhfKidObjects(t *testing.T, ctx context.Context, pool *pgxpool.Pool) (columns, tables, triggers, checks, functions, indexes []string) {
	t.Helper()
	collect := func(what, sql string) []string {
		t.Helper()
		rows, err := pool.Query(ctx, sql)
		if err != nil {
			t.Fatalf("query %s: %v", what, err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatalf("collect %s: %v", what, err)
		}
		return got
	}
	columns = collect("columns", `
		SELECT table_name || '.' || column_name || ':' || data_type || ':' || coalesce(character_maximum_length::text, '') || ':' || is_nullable
		FROM information_schema.columns
		WHERE table_schema = 'invoices'
		  AND ((table_name = 'settings' AND column_name IN ('peppol_id', 'kid_length', 'kid_algorithm'))
		    OR (table_name = 'invoices' AND column_name IN ('kid', 'kid_algorithm')))
		ORDER BY 1`)
	tables = collect("tables", `
		SELECT table_name FROM information_schema.tables
		WHERE table_schema = 'invoices' AND table_name IN ('access_point_credentials', 'transmissions')
		ORDER BY table_name`)
	triggers = collect("triggers", `
		SELECT c.relname || ':' || t.tgname || ':' || p.proname
		FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_proc p ON p.oid = t.tgfoid
		WHERE n.nspname = 'invoices' AND NOT t.tgisinternal AND c.relname IN ('access_point_credentials', 'transmissions')
		ORDER BY 1`)
	checks = collect("checks", `
		SELECT conname FROM pg_constraint
		WHERE connamespace = 'invoices'::regnamespace AND contype = 'c'
		  AND (conname IN ('ck_settings_kid', 'ck_invoices_kid', 'ck_invoices_kid_algorithm', 'ck_invoices_kid_kind')
		    OR conname LIKE 'ck\_access\_point\_%' OR conname LIKE 'ck\_transmissions\_%')
		ORDER BY 1`)
	functions = collect("functions", `
		SELECT p.proname || ':' || p.provolatile::text || ':' || pg_catalog.format_type(p.prorettype, NULL)
		FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE n.nspname = 'invoices' AND p.proname IN ('guard_transmission_insert', 'refuse_transmission_change')
		ORDER BY 1`)
	indexes = collect("indexes", `
		SELECT indexname || ':' || indexdef FROM pg_indexes
		WHERE schemaname = 'invoices' AND tablename = 'transmissions' AND (indexname LIKE 'ix\_%' OR indexname LIKE 'ux\_%')
		ORDER BY 1`)
	return columns, tables, triggers, checks, functions, indexes
}

// TestInvoicesEhfKid_AppliesAndIsIdempotent proves
// 00036_invoices_ehf_kid.sql applies, rolls back and re-applies cleanly, and
// pins what the EHF and KID design rests on: the seller's Peppol id and the
// KID agreement on the settings with the pair's CHECK, and the backfill from
// a valid organisation number (D2, D3); the document's KID and its algorithm,
// all-or-none and on an invoice only, frozen at issue by 00034's trigger (D3);
// the credentials' one row (D7); the transmissions table with its two
// triggers and their messages, the partial unique index that blocks a second
// send and the due index that keeps a delivered row claimable until its
// evidence is stored (D9).
func TestInvoicesEhfKid_AppliesAndIsIdempotent(t *testing.T) {
	t.Parallel()
	url := testdb.MigratedURL(t)
	applyUpDownUp(t, url, 36) // 00036_invoices_ehf_kid.sql

	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	wantColumns := []string{
		"invoices.kid:character varying:25:YES", "invoices.kid_algorithm:character varying:5:YES",
		"settings.kid_algorithm:character varying:5:YES", "settings.kid_length:smallint::YES",
		"settings.peppol_id:character varying:60:YES",
	}
	wantTables := []string{"access_point_credentials", "transmissions"}
	wantTriggers := []string{
		"transmissions:tr_transmissions_immutable:refuse_transmission_change",
		"transmissions:tr_transmissions_parent:guard_transmission_insert",
	}
	wantChecks := []string{
		"ck_access_point_provider", "ck_access_point_single_row",
		"ck_invoices_kid", "ck_invoices_kid_algorithm", "ck_invoices_kid_kind", "ck_settings_kid",
		"ck_transmissions_channel", "ck_transmissions_channel_value",
		"ck_transmissions_evidence", "ck_transmissions_provider", "ck_transmissions_resolution",
		"ck_transmissions_stamps", "ck_transmissions_status",
	}
	wantFunctions := []string{"guard_transmission_insert:v:trigger", "refuse_transmission_change:v:trigger"}
	wantIndexes := []string{
		"ix_transmissions_due:CREATE INDEX ix_transmissions_due ON invoices.transmissions USING btree (status, next_attempt_at) WHERE (((status)::text = ANY ((ARRAY['queued'::character varying, 'submitted'::character varying, 'unconfirmed'::character varying])::text[])) OR (((status)::text = 'delivered'::text) AND (evidence_object_key IS NULL) AND (provider_ref IS NOT NULL)))",
		// 00201 keys it by the channel as well.
		"ux_transmissions_active:CREATE UNIQUE INDEX ux_transmissions_active ON invoices.transmissions USING btree (invoice_id, channel) WHERE ((status)::text = ANY ((ARRAY['queued'::character varying, 'submitted'::character varying, 'delivered'::character varying, 'unconfirmed'::character varying])::text[]))",
	}
	expectAll := func(when string) {
		t.Helper()
		columns, tables, triggers, checks, functions, indexes := invoicesEhfKidObjects(t, ctx, pool)
		for _, c := range []struct {
			what      string
			got, want []string
		}{
			{"columns", columns, wantColumns}, {"tables", tables, wantTables}, {"triggers", triggers, wantTriggers},
			{"checks", checks, wantChecks}, {"functions", functions, wantFunctions}, {"indexes", indexes, wantIndexes},
		} {
			if !equalStrings(c.got, c.want) {
				t.Errorf("%s: %s = %v, want %v", when, c.what, c.got, c.want)
			}
		}
	}
	expectAll("after up")

	// The KID agreement is a pair or nothing: 4-25 digits, MOD10 or MOD11.
	for _, bad := range []string{
		`UPDATE invoices.settings SET kid_length = 3, kid_algorithm = 'mod10'`,
		`UPDATE invoices.settings SET kid_length = 26, kid_algorithm = 'mod10'`,
		`UPDATE invoices.settings SET kid_length = 10, kid_algorithm = 'mod12'`,
		`UPDATE invoices.settings SET kid_length = 10`,
		`UPDATE invoices.settings SET kid_algorithm = 'mod11'`,
	} {
		if _, err := pool.Exec(ctx, bad); !checkViolationOf(err, "ck_settings_kid") {
			t.Errorf("%s: %v, want a check violation from ck_settings_kid", bad, err)
		}
	}
	for _, good := range []string{
		`UPDATE invoices.settings SET kid_length = 4, kid_algorithm = 'mod10'`,
		`UPDATE invoices.settings SET kid_length = 25, kid_algorithm = 'mod11'`,
		`UPDATE invoices.settings SET kid_length = NULL, kid_algorithm = NULL`,
	} {
		if _, err := pool.Exec(ctx, good); err != nil {
			t.Errorf("%s: %v, want it allowed", good, err)
		}
	}

	// One draft and one issued invoice of customer 7, an issued credit note
	// of it, and an issued invoice of customer 8.
	const insertIssued = `
		INSERT INTO invoices.invoices (kind, status, number, customer_id, credits_invoice_id, issue_date, due_date, exchange_rate_date,
		    seller_legal_name, buyer_name, gross_total, kid, kid_algorithm, issued_at, created_by_user_id, created_at, updated_at)
		VALUES ($1, 'issued', $2, $3, $4, DATE '2026-09-12', $5, DATE '2026-09-12',
		    'Selger AS', 'Kunde AS', 1000, $6, $7, now(), gen_random_uuid(), now(), now()) RETURNING id`
	due := "2026-09-26"
	var draft, invoice, credit, other int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO invoices.invoices (kind, customer_id, created_by_user_id, created_at, updated_at)
		VALUES ('invoice', 7, gen_random_uuid(), now(), now()) RETURNING id`).Scan(&draft); err != nil {
		t.Fatalf("seed a draft: %v", err)
	}
	if err := pool.QueryRow(ctx, insertIssued, "invoice", 1, 7, nil, due, "00000000018", "mod10").Scan(&invoice); err != nil {
		t.Fatalf("seed an issued invoice with a KID: %v", err)
	}
	if err := pool.QueryRow(ctx, insertIssued, "credit_note", 2, 7, invoice, nil, nil, nil).Scan(&credit); err != nil {
		t.Fatalf("seed an issued credit note: %v", err)
	}
	if err := pool.QueryRow(ctx, insertIssued, "invoice", 3, 8, nil, due, nil, nil).Scan(&other); err != nil {
		t.Fatalf("seed an issued invoice without a KID: %v", err)
	}

	// The document's KID and its algorithm are all-or-none, the algorithm one
	// of the two, and only on an invoice.
	for _, c := range []struct {
		kind, kid, algorithm, constraint string
		number                           int64
	}{
		{"invoice", "00000000042", "", "ck_invoices_kid", 10},
		{"invoice", "", "mod10", "ck_invoices_kid", 11},
		{"invoice", "00000000042", "mod12", "ck_invoices_kid_algorithm", 12},
		{"credit_note", "00000000133", "mod10", "ck_invoices_kid_kind", 13},
	} {
		var credits any
		var dueDate any = due
		if c.kind == "credit_note" {
			credits, dueDate = invoice, nil
		}
		nullable := func(s string) any {
			if s == "" {
				return nil
			}
			return s
		}
		if _, err := pool.Exec(ctx, insertIssued, c.kind, c.number, 7, credits, dueDate, nullable(c.kid), nullable(c.algorithm)); !checkViolationOf(err, c.constraint) {
			t.Errorf("%s kid %q algorithm %q: %v, want a check violation from %s", c.kind, c.kid, c.algorithm, err, c.constraint)
		}
	}
	// 00034's trigger freezes the KID with the rest of an issued document.
	if _, err := pool.Exec(ctx, `UPDATE invoices.invoices SET kid = '00000000026' WHERE id = $1`, invoice); !refusedWith(err, "invoices: issued document is immutable") {
		t.Errorf("changing an issued invoice's KID: %v, want the 1A trigger's refusal", err)
	}

	const insertTransmission = `
		INSERT INTO invoices.transmissions (invoice_id, provider, idempotency_key, sender_participant, receiver_participant,
		    document_type, process_id, ubl_object_key, ubl_sha256, pdf_sha256, next_attempt_at,
		    lookup_registered, lookup_can_receive, lookup_at, queued_at, created_by_user_id)
		VALUES ($1, 'storecove', gen_random_uuid(), '0192:974760673', '0192:923609016',
		    'busdox-docid-qns::urn:oasis:names:specification:ubl:schema:xsd:Invoice-2', 'urn:fdc:peppol.eu:2017:poacc:billing:01:1.0',
		    'documents/1/1-ubl.xml', repeat('a', 64), repeat('b', 64), now(),
		    true, true, now(), now(), gen_random_uuid()) RETURNING id`
	const needsIssued = "invoices: a transmission needs an issued document"
	const anonymised = "invoices: the customer is anonymised"
	const neverDeleted = "invoices: a transmission is never deleted"
	const immutable = "invoices: a transmission is immutable"

	// A transmission is an issued document's, never a draft's.
	if _, err := pool.Exec(ctx, insertTransmission, draft); !refusedWith(err, needsIssued) {
		t.Errorf("a transmission of a draft: %v, want P0001 %q", err, needsIssued)
	}
	var queued int64
	if err := pool.QueryRow(ctx, insertTransmission, invoice).Scan(&queued); err != nil {
		t.Fatalf("a transmission of an issued invoice: %v", err)
	}
	// The partial unique index: one active transmission per document.
	if _, err := pool.Exec(ctx, insertTransmission, invoice); !isUniqueViolation(err) {
		t.Errorf("a second active transmission: %v, want a unique violation from ux_transmissions_active", err)
	}

	// Never deleted; identity, the UBL's key and hash frozen; the state
	// columns, the lookup's included, change on a live row.
	if _, err := pool.Exec(ctx, `DELETE FROM invoices.transmissions WHERE id = $1`, queued); !refusedWith(err, neverDeleted) {
		t.Errorf("deleting a transmission: %v, want P0001 %q", err, neverDeleted)
	}
	for what, sql := range map[string]string{
		"changing the UBL's hash":      `UPDATE invoices.transmissions SET ubl_sha256 = repeat('c', 64) WHERE id = $1`,
		"changing the receiver":        `UPDATE invoices.transmissions SET receiver_participant = '0192:974760673' WHERE id = $1`,
		"changing the idempotency key": `UPDATE invoices.transmissions SET idempotency_key = gen_random_uuid() WHERE id = $1`,
	} {
		if _, err := pool.Exec(ctx, sql, queued); !refusedWith(err, immutable) {
			t.Errorf("%s: %v, want P0001 %q", what, err, immutable)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.transmissions SET lookup_registered = false, lookup_can_receive = false, lookup_at = now(),
		lease_id = 'w1', lease_until = now(), submit_attempts = 1, next_attempt_at = now(), submit_attempted_at = now() WHERE id = $1`, queued); err != nil {
		t.Errorf("a claim refreshing the lookup on a queued row: %v, want it allowed", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.transmissions SET status = 'submitted' WHERE id = $1`, queued); !checkViolationOf(err, "ck_transmissions_stamps") {
		t.Errorf("submitted without submitted_at: %v, want a check violation from ck_transmissions_stamps", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.transmissions SET status = 'sent' WHERE id = $1`, queued); !checkViolationOf(err, "ck_transmissions_status") {
		t.Errorf("an unknown status: %v, want a check violation from ck_transmissions_status", err)
	}
	// A person's resolution carries a note; the machine's resolves with a
	// note and no user.
	if _, err := pool.Exec(ctx, `UPDATE invoices.transmissions SET resolved_by_user_id = gen_random_uuid() WHERE id = $1`, queued); !checkViolationOf(err, "ck_transmissions_resolution") {
		t.Errorf("who resolved without a note: %v, want a check violation from ck_transmissions_resolution", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.transmissions SET resolution_note = 'Levert, ifølge leverandøren' WHERE id = $1`, queued); err != nil {
		t.Errorf("a note without a user (the machine's resolution): %v, want it allowed", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.transmissions SET resolution_note = NULL WHERE id = $1`, queued); err != nil {
		t.Fatalf("clearing the note: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.transmissions SET evidence_object_key = 'documents/1/1-receipt.json' WHERE id = $1`, queued); !checkViolationOf(err, "ck_transmissions_evidence") {
		t.Errorf("an evidence key without its hash: %v, want a check violation from ck_transmissions_evidence", err)
	}

	// Submitted, then delivered: the delivered row keeps its status and
	// delivered_at, and takes its lease, the cadence and its evidence once.
	if _, err := pool.Exec(ctx, `UPDATE invoices.transmissions SET status = 'submitted', submitted_at = now(), provider_ref = 'guid-1',
		lease_id = NULL, lease_until = NULL WHERE id = $1`, queued); err != nil {
		t.Fatalf("submitting: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.transmissions SET status = 'delivered', delivered_at = now() WHERE id = $1`, queued); err != nil {
		t.Fatalf("delivering: %v", err)
	}
	for what, sql := range map[string]string{
		"a delivered row's status":       `UPDATE invoices.transmissions SET status = 'failed', failed_at = now() WHERE id = $1`,
		"a delivered row's delivered_at": `UPDATE invoices.transmissions SET delivered_at = now() - interval '1 day' WHERE id = $1`,
		"a delivered row's reference":    `UPDATE invoices.transmissions SET provider_ref = 'guid-2' WHERE id = $1`,
	} {
		if _, err := pool.Exec(ctx, sql, queued); !refusedWith(err, immutable) {
			t.Errorf("%s: %v, want P0001 %q", what, err, immutable)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.transmissions SET lease_id = 'w2', lease_until = now(), next_attempt_at = now(),
		poll_attempts = poll_attempts + 1, last_error = 'evidence 404' WHERE id = $1`, queued); err != nil {
		t.Errorf("a delivered row's lease and cadence: %v, want it allowed", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.transmissions SET evidence_object_key = 'documents/1/1-1001-receipt.json',
		evidence_sha256 = repeat('d', 64), lease_id = NULL, lease_until = NULL, last_error = NULL WHERE id = $1`, queued); err != nil {
		t.Errorf("a delivered row's evidence: %v, want it allowed", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.transmissions SET evidence_object_key = 'documents/1/other.json', evidence_sha256 = repeat('e', 64) WHERE id = $1`, queued); !refusedWith(err, immutable) {
		t.Errorf("a delivered row's evidence twice: %v, want P0001 %q", err, immutable)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.transmissions SET lease_id = 'w3' WHERE id = $1`, queued); !refusedWith(err, immutable) {
		t.Errorf("a delivered row with its evidence leased: %v, want P0001 %q", err, immutable)
	}

	// A failed row changes nothing, and its document may be sent again.
	var failed int64
	if err := pool.QueryRow(ctx, insertTransmission, credit).Scan(&failed); err != nil {
		t.Fatalf("a transmission of an issued credit note: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.transmissions SET status = 'failed', failed_at = now(), last_error = 'refused' WHERE id = $1`, failed); err != nil {
		t.Fatalf("failing: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.transmissions SET last_error = 'again' WHERE id = $1`, failed); !refusedWith(err, immutable) {
		t.Errorf("changing a failed row: %v, want P0001 %q", err, immutable)
	}
	var cancelled int64
	if err := pool.QueryRow(ctx, insertTransmission, credit).Scan(&cancelled); err != nil {
		t.Fatalf("a new transmission after a failed one: %v, want it allowed", err)
	}

	// A cancelled row changes nothing either.
	if _, err := pool.Exec(ctx, `UPDATE invoices.transmissions SET status = 'cancelled', cancelled_at = now() WHERE id = $1`, cancelled); err != nil {
		t.Fatalf("cancelling: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.transmissions SET next_attempt_at = now() WHERE id = $1`, cancelled); !refusedWith(err, immutable) {
		t.Errorf("changing a cancelled row: %v, want P0001 %q", err, immutable)
	}

	// An unconfirmed row is a person's to resolve: delivered, with who and why.
	var unconfirmed int64
	if err := pool.QueryRow(ctx, insertTransmission, credit).Scan(&unconfirmed); err != nil {
		t.Fatalf("a transmission after a cancelled one: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.transmissions SET status = 'unconfirmed', submit_attempted_at = now(), next_attempt_at = 'infinity' WHERE id = $1`, unconfirmed); err != nil {
		t.Fatalf("leaving a row unconfirmed: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE invoices.transmissions SET status = 'delivered', delivered_at = now(),
		resolved_by_user_id = gen_random_uuid(), resolution_note = 'Bekreftet hos leverandøren' WHERE id = $1`, unconfirmed); err != nil {
		t.Errorf("resolving an unconfirmed row as delivered: %v, want it allowed", err)
	}

	// The document is never deleted from under its transmissions.
	var onDelete string
	if err := pool.QueryRow(ctx, `SELECT confdeltype::text FROM pg_constraint
		WHERE conrelid = 'invoices.transmissions'::regclass AND contype = 'f'`).Scan(&onDelete); err != nil || onDelete != "r" {
		t.Errorf("transmissions' foreign key ON DELETE = %q (%v), want r (RESTRICT)", onDelete, err)
	}

	// A transmission is refused once the customer is anonymised, the marker
	// read after the document's lock.
	if _, err := pool.Exec(ctx, `INSERT INTO invoices.erased_customers (customer_id, erased_at) VALUES (8, now())`); err != nil {
		t.Fatalf("mark customer 8 erased: %v", err)
	}
	if _, err := pool.Exec(ctx, insertTransmission, other); !refusedWith(err, anonymised) {
		t.Errorf("a transmission for an anonymised customer: %v, want P0001 %q", err, anonymised)
	}

	// The credentials are one row, of a provider this module knows.
	const insertCredentials = `INSERT INTO invoices.access_point_credentials (id, provider, secret_ciphertext, updated_at) VALUES ($1, $2, 'sealed', now())`
	if _, err := pool.Exec(ctx, insertCredentials, 2, "storecove"); !checkViolationOf(err, "ck_access_point_single_row") {
		t.Errorf("a second credentials row: %v, want a check violation from ck_access_point_single_row", err)
	}
	if _, err := pool.Exec(ctx, insertCredentials, 1, "qvalia"); !checkViolationOf(err, "ck_access_point_provider") {
		t.Errorf("an unknown provider: %v, want a check violation from ck_access_point_provider", err)
	}
	if _, err := pool.Exec(ctx, insertCredentials, 1, "storecove"); err != nil {
		t.Errorf("the credentials row: %v, want it allowed", err)
	}

	// Down drops all of it — the rows with the tables, the columns with their
	// values — and leaves 1B's schema.
	migrateTo(t, url, 35)
	columns, tables, triggers, checks, functions, indexes := invoicesEhfKidObjects(t, ctx, pool)
	if len(columns) != 0 || len(tables) != 0 || len(triggers) != 0 || len(checks) != 0 || len(functions) != 0 || len(indexes) != 0 {
		t.Errorf("after down: columns %v, tables %v, triggers %v, checks %v, functions %v, indexes %v remain, want none",
			columns, tables, triggers, checks, functions, indexes)
	}

	// The backfill: a valid organisation number gives the seller its 0192
	// Peppol id; anything else leaves it unset.
	for _, c := range []struct{ organisationNumber, want string }{
		{"974760673", "0192:974760673"},
		{"", ""},
		{"97476067", ""},
	} {
		migrateTo(t, url, 35)
		if _, err := pool.Exec(ctx, `UPDATE invoices.settings SET organisation_number = $1`, c.organisationNumber); err != nil {
			t.Fatalf("plant the organisation number %q: %v", c.organisationNumber, err)
		}
		migrateTo(t, url, 36)
		var got *string
		if err := pool.QueryRow(ctx, `SELECT peppol_id FROM invoices.settings WHERE id = 1`).Scan(&got); err != nil {
			t.Fatalf("read the backfilled Peppol id: %v", err)
		}
		if (got == nil) != (c.want == "") || (got != nil && *got != c.want) {
			t.Errorf("organisation number %q: peppol_id %v, want %q", c.organisationNumber, got, c.want)
		}
	}
	// Every later migration again, 00201's channel among them.
	migrateTo(t, url, invoicesEfakturaVersion)
	expectAll("after up again")
}

// TestInvoicesSchema_NamesNoColumnWithAReservedWord pins the rule of D2: no
// column of the invoices schema is named with a word PostgreSQL reserves —
// catcode R in pg_get_keywords() (to, from, end, user, order and the rest) or
// T, reserved but allowed as a function or type name (left, join, natural,
// similar …), which no more names a column unquoted — so no query ever has to
// quote one, and no generated field is named after a keyword.
func TestInvoicesSchema_NamesNoColumnWithAReservedWord(t *testing.T) {
	t.Parallel()
	url := testdb.URL(t)
	migrateTo(t, url, 46)

	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	var columns int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'invoices'`).Scan(&columns); err != nil {
		t.Fatalf("count columns: %v", err)
	}
	if columns < 100 {
		t.Fatalf("the invoices schema has %d columns, want the whole 1A schema to be checked", columns)
	}
	rows, err := pool.Query(ctx, `
		SELECT c.table_name || '.' || c.column_name
		FROM information_schema.columns c
		JOIN pg_get_keywords() k ON k.word = c.column_name AND k.catcode IN ('R', 'T')
		WHERE c.table_schema = 'invoices'
		ORDER BY 1`)
	if err != nil {
		t.Fatalf("query reserved column names: %v", err)
	}
	reserved, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect reserved column names: %v", err)
	}
	if len(reserved) > 0 {
		t.Errorf("columns named with a reserved word: %v", reserved)
	}
}

// TestCustomersRevision_AppliesWithANonUniqueLegalIdentityIndex proves
// 00016_customers_revision.sql applies, rolls back and re-applies cleanly, and
// pins the one thing about its index that is a design decision rather than a
// tuning detail: it is **not** unique. The duplicate-legal-identity check
// (customers foundation design D6) is an application rule the caller may
// overrule with allowDuplicateIdentity: true — two departments of one company
// kept as separate customers — so the same (legal_country, legal_id) pair
// legitimately sits on more than one row, and a unique index here would refuse
// writes the design allows. If someone ever "tightens" this to UNIQUE, this
// test is what says no.
func TestCustomersRevision_AppliesWithANonUniqueLegalIdentityIndex(t *testing.T) {
	t.Parallel()
	url := testdb.MigratedURL(t)
	applyUpDownUp(t, url, 16) // 00016_customers_revision.sql

	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	if cols := indexColumns(t, ctx, pool, "customers", "ix_customers_legal_identity"); !equalStrings(cols, []string{"legal_country", "legal_id"}) {
		t.Errorf("ix_customers_legal_identity columns = %v, want [legal_country legal_id]", cols)
	}
	var unique bool
	if err := pool.QueryRow(ctx, `
		SELECT i.indisunique
		FROM pg_index i
		JOIN pg_class ic ON ic.oid = i.indexrelid
		JOIN pg_namespace n ON n.oid = ic.relnamespace
		WHERE n.nspname = 'customers' AND ic.relname = 'ix_customers_legal_identity'`).Scan(&unique); err != nil {
		t.Fatalf("query ix_customers_legal_identity uniqueness: %v", err)
	}
	if unique {
		t.Error("ix_customers_legal_identity is UNIQUE, want a plain btree: D6 lets a caller keep a duplicate identity on purpose")
	}
}

// indexDefinition is one index's CREATE INDEX text, or a failed test.
func indexDefinition(t *testing.T, ctx context.Context, pool *pgxpool.Pool, schema, name string) string {
	t.Helper()
	var def string
	if err := pool.QueryRow(ctx, `
		SELECT pg_get_indexdef(i.indexrelid)
		FROM pg_index i
		JOIN pg_class ic ON ic.oid = i.indexrelid
		JOIN pg_namespace n ON n.oid = ic.relnamespace
		WHERE n.nspname = $1 AND ic.relname = $2`, schema, name).Scan(&def); err != nil {
		t.Fatalf("query %s.%s: %v", schema, name, err)
	}
	return def
}

// migrators bounds how many of this package's tests run goose at once. The
// tests are parallel, so without it -parallel (GOMAXPROCS by default) would
// decide, and a test migrating from empty runs 00005_energy_baseline.sql,
// which takes ~648 locks in one transaction: on a many-core host enough of
// those at once, plus the other packages' templates, exhaust PostgreSQL's
// shared lock table (SQLSTATE 53200; see testdb.Migrated). Four keeps this
// package within the budget CONTRIBUTING.md's `-p 4` is sized for, whatever
// the host's CPU count.
var migrators = make(chan struct{}, 4)

// holdMigrator takes a migrator slot and returns the function that gives it
// back: `defer holdMigrator()()`.
func holdMigrator() func() {
	migrators <- struct{}{}
	return func() { <-migrators }
}

// migrateTo moves the database to exactly version, up or down.
func migrateTo(t *testing.T, databaseURL string, version int64) {
	t.Helper()
	defer holdMigrator()()
	ctx := context.Background()

	cfg, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		t.Fatalf("parse connection string: %v", err)
	}
	sqlDB := sql.OpenDB(stdlib.GetConnector(*cfg))
	defer func() { _ = sqlDB.Close() }()

	dir, err := fs.Sub(db.MigrationsFS, "migrations")
	if err != nil {
		t.Fatalf("embedded migrations: %v", err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, dir)
	if err != nil {
		t.Fatalf("goose provider: %v", err)
	}
	if _, err := provider.UpTo(ctx, version); err != nil {
		t.Fatalf("up to version %d: %v", version, err)
	}
	if _, err := provider.DownTo(ctx, version); err != nil {
		t.Fatalf("down to version %d: %v", version, err)
	}
}

// expensesColumns is design §3.1, §3.2 and §3.6 written out: the entries,
// attachments and claims columns with their types and nullability. No later
// task of a delivery changes a migration already shipped, so this is where the
// shape the module builds on is pinned: a widened column or a dropped one
// fails here rather than in whichever query first misses it.
var expensesColumns = map[string][]expensesColumn{
	// The single settings row. The business time zone 00013 added was the
	// installation's own until 00054 moved it to the workspace (identity's
	// system settings), which every date derived from a claim's two instants
	// is taken in now.
	"settings": {
		{"id", "smallint", "NO"},
		{"locked_before", "date", "YES"},
		{"default_currency", "character", "NO"},
		{"default_markup_percent", "numeric", "NO"},
		{"receipt_required_over", "numeric", "YES"},
		{"updated_at", "timestamp with time zone", "NO"},
	},
	"entries": {
		{"id", "bigint", "NO"},
		{"user_id", "uuid", "NO"},
		{"created_by_user_id", "uuid", "NO"},
		{"claim_id", "bigint", "YES"},
		{"kind", "character varying", "NO"},
		{"entry_date", "date", "NO"},
		{"description", "character varying", "NO"},
		{"category_id", "integer", "YES"},
		{"supplier", "character varying", "YES"},
		{"paid_by", "character varying", "YES"},
		{"currency", "character", "NO"},
		{"gross_amount", "numeric", "NO"},
		{"vat_amount", "numeric", "YES"},
		{"distance_km", "numeric", "YES"},
		{"from_place", "character varying", "YES"},
		{"to_place", "character varying", "YES"},
		{"passengers", "smallint", "NO"},
		{"rate", "numeric", "YES"},
		{"passenger_rate", "numeric", "YES"},
		{"rate_overridden_by_user_id", "uuid", "YES"},
		{"rate_table_value", "numeric", "YES"},
		{"passenger_rate_table_value", "numeric", "YES"},
		{"project_id", "integer", "YES"},
		{"billing_line_id", "integer", "YES"},
		{"billable", "boolean", "NO"},
		{"markup_percent", "numeric", "YES"},
		{"bill_rate_per_km", "numeric", "YES"},
		{"bill_amount", "numeric", "YES"},
		{"status", "character varying", "NO"},
		{"submitted_at", "timestamp with time zone", "YES"},
		{"decided_at", "timestamp with time zone", "YES"},
		{"decided_by_user_id", "uuid", "YES"},
		{"rejection_reason", "character varying", "YES"},
		{"reimbursed_at", "timestamp with time zone", "YES"},
		{"reimbursed_by_user_id", "uuid", "YES"},
		{"reimbursement_reference", "character varying", "YES"},
		{"reimbursement_date", "date", "YES"},
		{"invoiced_at", "timestamp with time zone", "YES"},
		{"invoiced_by_user_id", "uuid", "YES"},
		{"invoice_reference", "character varying", "YES"},
		{"revision", "integer", "NO"},
		{"created_at", "timestamp with time zone", "NO"},
		{"updated_at", "timestamp with time zone", "NO"},
		// The per diem columns 00013 adds, at the end of the table because
		// that is where ALTER TABLE ... ADD COLUMN puts them. The three
		// percentages are the ones the line was priced with, frozen beside the
		// day rate they were taken off.
		{"per_diem_type", "character varying", "YES"},
		{"breakfast_covered", "boolean", "NO"},
		{"lunch_covered", "boolean", "NO"},
		{"dinner_covered", "boolean", "NO"},
		{"meal_breakfast_percent", "numeric", "YES"},
		{"meal_lunch_percent", "numeric", "YES"},
		{"meal_dinner_percent", "numeric", "YES"},
		// The supplier invoice's own two facts, 00033's (supplier invoices
		// design D1): the supplier's number for the invoice and the day it is
		// due. The entry date is the invoice date, so there is no third.
		{"supplier_invoice_number", "character varying", "YES"},
		{"supplier_due_date", "date", "YES"},
		// The invoice that invoiced the line, 00038's (invoices work design
		// D1): its id and number, written only by the invoices issue and
		// opaque here — the invoices schema is another module's.
		{"invoiced_invoice_id", "bigint", "YES"},
		{"invoiced_number", "bigint", "YES"},
	},
	"claims": {
		{"id", "bigint", "NO"},
		{"user_id", "uuid", "NO"},
		{"created_by_user_id", "uuid", "NO"},
		{"purpose", "character varying", "NO"},
		{"destination", "character varying", "YES"},
		{"abroad", "boolean", "NO"},
		{"abroad_day_rate", "numeric", "YES"},
		{"abroad_currency", "character", "YES"},
		{"departure_at", "timestamp with time zone", "NO"},
		{"return_at", "timestamp with time zone", "NO"},
		{"project_id", "integer", "YES"},
		{"status", "character varying", "NO"},
		{"submitted_at", "timestamp with time zone", "YES"},
		{"decided_at", "timestamp with time zone", "YES"},
		{"decided_by_user_id", "uuid", "YES"},
		{"rejection_reason", "character varying", "YES"},
		{"reimbursed_at", "timestamp with time zone", "YES"},
		{"reimbursed_by_user_id", "uuid", "YES"},
		{"reimbursement_reference", "character varying", "YES"},
		{"reimbursement_date", "date", "YES"},
		{"revision", "integer", "NO"},
		{"created_at", "timestamp with time zone", "NO"},
		{"updated_at", "timestamp with time zone", "NO"},
	},
	"attachments": {
		{"id", "bigint", "NO"},
		{"entry_id", "bigint", "NO"},
		{"object_key", "text", "NO"},
		{"file_name", "character varying", "NO"},
		{"content_type", "character varying", "NO"},
		{"size_bytes", "bigint", "NO"},
		{"uploaded_by_user_id", "uuid", "NO"},
		{"created_at", "timestamp with time zone", "NO"},
	},
}

// expensesColumn is one row of information_schema.columns, in the order the
// query selects it.
type expensesColumn struct {
	Name     string
	DataType string
	Nullable string
}

// The columns of expenses.entries and expenses.attachments are exactly design
// §3.1 and §3.2, in order. The module's own suite would catch a column its
// queries name; this catches the ones no query names yet — the reimbursement,
// invoicing, rate-override and travel-claim columns that later deliveries
// depend on and that no later migration may add.
func TestExpensesBaseline_PinsTheEntryAndAttachmentColumns(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.Migrated(t)
	ctx := context.Background()

	for table, want := range expensesColumns {
		rows, err := pool.Query(ctx, `
			SELECT column_name, data_type, is_nullable
			FROM information_schema.columns
			WHERE table_schema = 'expenses' AND table_name = $1
			ORDER BY ordinal_position`, table)
		if err != nil {
			t.Fatalf("query %s columns: %v", table, err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[expensesColumn])
		if err != nil {
			t.Fatalf("collect %s columns: %v", table, err)
		}
		if len(got) != len(want) {
			t.Errorf("expenses.%s has %d columns, want the %d of the design; got %v", table, len(got), len(want), got)
			continue
		}
		for i, w := range want {
			if got[i] != w {
				t.Errorf("expenses.%s column %d = %+v, want %+v", table, i, got[i], w)
			}
		}
	}
}

// isUniqueViolation reports whether err is Postgres SQL state 23505
// (unique_violation).
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	return pgErr.Code == "23505"
}

// indexColumns returns a named index's columns, in index order.
func indexColumns(t *testing.T, ctx context.Context, pool *pgxpool.Pool, schema, indexName string) []string {
	t.Helper()
	rows, err := pool.Query(ctx, `
		SELECT a.attname
		FROM pg_index i
		JOIN pg_class ic ON ic.oid = i.indexrelid
		JOIN pg_namespace n ON n.oid = ic.relnamespace
		JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = ANY(i.indkey)
		WHERE n.nspname = $1 AND ic.relname = $2
		ORDER BY array_position(i.indkey, a.attnum)`, schema, indexName)
	if err != nil {
		t.Fatalf("query index columns for %s: %v", indexName, err)
	}
	defer rows.Close()

	var cols []string
	for rows.Next() {
		var col string
		if err := rows.Scan(&col); err != nil {
			t.Fatalf("scan index column: %v", err)
		}
		cols = append(cols, col)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	return cols
}

// indexColumnDirections returns a named index's columns' sort direction, in
// index order — true for descending. Read from pg_index's indoption (bit
// 0x1 is INDOPTION_DESC), not from the migration's DDL text, because a
// positional descending-flag array (communications inventory §7, §8 — the
// conversations feed index) can be transcribed with the right column names
// but the wrong flags, which indexColumns alone would not catch. indkey and
// indoption are joined by ordinal position rather than by subscripting
// either directly: both are int2vector, a type whose array lower bound is 0
// rather than Postgres's usual 1, and unnest ... WITH ORDINALITY sidesteps
// that off-by-one entirely instead of relying on it.
func indexColumnDirections(t *testing.T, ctx context.Context, pool *pgxpool.Pool, schema, indexName string) []bool {
	t.Helper()
	rows, err := pool.Query(ctx, `
		SELECT (opt.direction_bit & 1) <> 0 AS is_desc
		FROM pg_index i
		JOIN pg_class ic ON ic.oid = i.indexrelid
		JOIN pg_namespace n ON n.oid = ic.relnamespace
		CROSS JOIN LATERAL unnest(i.indkey) WITH ORDINALITY AS k(attnum, ord)
		CROSS JOIN LATERAL unnest(i.indoption) WITH ORDINALITY AS opt(direction_bit, ord2)
		WHERE n.nspname = $1 AND ic.relname = $2 AND k.ord = opt.ord2
		ORDER BY k.ord`, schema, indexName)
	if err != nil {
		t.Fatalf("query index directions for %s: %v", indexName, err)
	}
	defer rows.Close()

	var desc []bool
	for rows.Next() {
		var isDesc bool
		if err := rows.Scan(&isDesc); err != nil {
			t.Fatalf("scan index direction: %v", err)
		}
		desc = append(desc, isDesc)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	return desc
}

// primaryKeyColumns returns a table's primary key columns, in key order.
func primaryKeyColumns(t *testing.T, ctx context.Context, pool *pgxpool.Pool, schema, table string) []string {
	t.Helper()
	rows, err := pool.Query(ctx, `
		SELECT a.attname
		FROM pg_constraint c
		JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = ANY(c.conkey)
		WHERE c.contype = 'p' AND c.conrelid = ($1 || '.' || $2)::regclass
		ORDER BY array_position(c.conkey, a.attnum)`, schema, table)
	if err != nil {
		t.Fatalf("query primary key columns for %s.%s: %v", schema, table, err)
	}
	defer rows.Close()

	var cols []string
	for rows.Next() {
		var col string
		if err := rows.Scan(&col); err != nil {
			t.Fatalf("scan primary key column: %v", err)
		}
		cols = append(cols, col)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	return cols
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
