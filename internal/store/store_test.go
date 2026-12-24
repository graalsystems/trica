package store_test

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/graalsystems/trica/internal/store"
	"github.com/graalsystems/trica/internal/testdb"
)

func TestMigrationsAreReversible(t *testing.T) {
	s := testdb.New(t)
	ctx := context.Background()
	if err := s.MigrateDown(ctx); err != nil {
		t.Fatalf("down: %v", err)
	}
	var n int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public' AND table_name = 'objects'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("objects table still there after down (%d, %v)", n, err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("up again: %v", err)
	}
}

// Rolling back the class enrolment tokens (ADR 0035) must not leave a class
// token behind: without its column it would read as a one-time token for its
// prefix, and a prefix of two segments ("agent:site-1") is a valid binding.
func TestClassTokensDoNotOutliveTheirMigration(t *testing.T) {
	s := testdb.New(t)
	ctx := context.Background()
	insert := `INSERT INTO enrol_tokens (token_hash, binding, created_at, expires_at, class)
		VALUES (decode(repeat($1, 64), 'hex'), $2, now(), now() + interval '1 hour', $3)`
	if _, err := s.Pool.Exec(ctx, insert, "a", "agent:site-1", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, insert, "b", "agent:host-01", false); err != nil {
		t.Fatal(err)
	}
	for { // back to before 00006, whatever came after it
		v, err := s.SchemaVersion(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if v < 6 {
			break
		}
		if err := s.MigrateDownOne(ctx); err != nil {
			t.Fatalf("down from %d: %v", v, err)
		}
	}
	var bindings []string
	rows, err := s.Pool.Query(ctx, `SELECT binding FROM enrol_tokens ORDER BY binding`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var b string
		if err := rows.Scan(&b); err != nil {
			t.Fatal(err)
		}
		bindings = append(bindings, b)
	}
	if rows.Err() != nil || len(bindings) != 1 || bindings[0] != "agent:host-01" {
		t.Fatalf("tokens left after down: %v (%v), want the one-time token only", bindings, rows.Err())
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("up again: %v", err)
	}
}

// Two values of one attribute can never be valid at the same instant: the
// exclusion constraint is what makes "the state at a date" single-valued.
func TestHistoryRangesCannotOverlap(t *testing.T) {
	s := testdb.New(t)
	ctx := context.Background()
	var cs int64
	var obj string
	if err := s.Pool.QueryRow(ctx, `INSERT INTO changesets (source, kind) VALUES ('test', 'system') RETURNING id`).Scan(&cs); err != nil {
		t.Fatal(err)
	}
	if err := s.Pool.QueryRow(ctx, `INSERT INTO objects (type) VALUES ('device') RETURNING id`).Scan(&obj); err != nil {
		t.Fatal(err)
	}
	insert := `INSERT INTO attr_history (object_id, key, value, source, confidence, valid, changeset_id)
		VALUES ($1, 'os_version', $2, 'test', 'observed', tstzrange($3::timestamptz, $4::timestamptz), $5)`
	if _, err := s.Pool.Exec(ctx, insert, obj, `"4.18"`, "2026-01-01", "2026-02-01", cs); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, insert, obj, `"4.20"`, "2026-02-01", nil, cs); err != nil {
		t.Fatalf("adjacent range refused: %v", err)
	}
	if _, err := s.Pool.Exec(ctx, insert, obj, `"4.19"`, "2026-01-15", "2026-01-20", cs); err == nil {
		t.Fatal("overlapping range accepted")
	}
}

// Replicas starting together all migrate on start; they must take turns
// instead of racing on goose's version table.
// Stores of different databases do not share the advisory lock, so their
// migrations really overlap: under -race this catches any process-wide state
// in the migration library (goose's package-level file system, #24).
func TestMigrationsOfSeparateDatabasesRunInParallel(t *testing.T) {
	ctx := context.Background()
	const n = 4
	stores := make([]*store.Store, n)
	for i := range stores {
		s, err := store.Open(ctx, testdb.NewURL(t))
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		stores[i] = s
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for _, s := range stores {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs <- s.Migrate(ctx)
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("parallel migrate: %v", err)
		}
	}
	for _, s := range stores {
		if v, err := s.SchemaVersion(ctx); err != nil || v != store.KnownVersion() {
			t.Fatalf("version %d, %v; want %d", v, err, store.KnownVersion())
		}
	}
}

func TestConcurrentMigrationsTakeTurns(t *testing.T) {
	url := testdb.NewURL(t)
	ctx := context.Background()
	const n = 6
	stores := make([]*store.Store, n)
	for i := range stores {
		s, err := store.Open(ctx, url)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		stores[i] = s
	}
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for _, s := range stores {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- s.Migrate(ctx)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent migrate: %v", err)
		}
	}
	v, err := stores[0].SchemaVersion(ctx)
	if err != nil || v < 1 {
		t.Fatalf("version %d, %v", v, err)
	}
	if err := stores[0].MigrateDownOne(ctx); err != nil {
		t.Fatal(err)
	}
	if w, _ := stores[0].SchemaVersion(ctx); w >= v || w == 0 && v > 1 {
		t.Fatalf("down one: %d -> %d", v, w)
	}
}

// The theme tables belong to migration 00007: down drops them, up brings them
// back, and the constraints the code relies on are in place.
func TestThemeTablesGoWithTheirMigration(t *testing.T) {
	s := testdb.New(t)
	ctx := context.Background()
	exists := func() (n int) {
		if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_name IN ('ui_themes', 'ui_theme_active')`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if exists() != 2 {
		t.Fatal("the theme tables are not there after the migrations")
	}
	// An active row names a stored archive or a built-in theme, never both or neither.
	for _, q := range []string{
		`INSERT INTO ui_theme_active (builtin, sha256) VALUES ('flat', decode(repeat('aa', 32), 'hex'))`,
		`INSERT INTO ui_theme_active (set_by) VALUES ('x')`,
		`INSERT INTO ui_theme_active (sha256) VALUES (decode(repeat('aa', 32), 'hex'))`, // no such archive
		`INSERT INTO ui_themes (sha256, name, title, version, archive, origin, uploaded_by) VALUES (decode('aa', 'hex'), 'n', '', '1', 'x', 'upload', 'u')`,
		`INSERT INTO ui_themes (sha256, name, title, version, archive, origin, uploaded_by) VALUES (decode(repeat('aa', 32), 'hex'), 'n', '', '1', 'x', 'elsewhere', 'u')`,
	} {
		if _, err := s.Pool.Exec(ctx, q); err == nil {
			t.Errorf("accepted: %s", q)
		}
	}
	v, err := s.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for ; v >= 7; v-- {
		if err := s.MigrateDownOne(ctx); err != nil {
			t.Fatalf("down from %d: %v", v, err)
		}
	}
	if n := exists(); n != 0 {
		t.Errorf("%d theme table(s) survive their migration", n)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if exists() != 2 {
		t.Error("the theme tables did not come back")
	}
}

// The desk's tables belong to migrations 00011 to 00015 (ADR 0074): down drops them, up brings
// them back, the constraints the code relies on are in place, the history is
// append-only, and every column that holds personal data can be blanked.
func TestDeskTablesGoWithTheirMigration(t *testing.T) {
	s := testdb.New(t)
	ctx := context.Background()
	relations := func() (n int) {
		if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_class WHERE relname LIKE 'desk\_%' AND relkind IN ('r', 'S')`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// Eleven tables, the key sequence and the two identity sequences.
	const want = 11 + 3
	if n := relations(); n != want {
		t.Fatalf("%d desk tables and sequences after the migrations, want %d", n, want)
	}
	exec := func(q string) {
		t.Helper()
		if _, err := s.Pool.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	refused := func(q string) {
		t.Helper()
		if _, err := s.Pool.Exec(ctx, q); err == nil {
			t.Errorf("accepted: %s", q)
		}
	}
	const ticket = `'11111111-1111-1111-1111-111111111111'`
	exec(`INSERT INTO desk_definitions (revision, digest, content) VALUES (1, 'sha256:' || repeat('a', 64), '{}')`)
	insert := func(id, key, kind, state, hold, title, email string) string {
		return `INSERT INTO desk_tickets (id, key, kind, type_key, definition_revision, type_digest, state, hold_reason,
			title, requester_email, filed_by_actor, filed_via) VALUES (` + id + `, ` + key + `, ` + kind + `, 't', 1, 'd', ` +
			state + `, ` + hold + `, ` + title + `, ` + email + `, 'user:x', 'portal')`
	}
	exec(insert(ticket, `'REQ-000001'`, `'request'`, `'open'`, `NULL`, `'a title'`, `'a@example.com'`))
	other := `gen_random_uuid()`
	refused(insert(other, `'INC-000002'`, `'request'`, `'open'`, `NULL`, `'t'`, `'a@example.com'`))
	refused(insert(other, `'REQ-2'`, `'request'`, `'open'`, `NULL`, `'t'`, `'a@example.com'`))
	refused(insert(other, `'REQ-000002'`, `'request'`, `'done'`, `NULL`, `'t'`, `'a@example.com'`))
	refused(insert(other, `'REQ-000002'`, `'request'`, `'on_hold'`, `NULL`, `'t'`, `'a@example.com'`))
	refused(insert(other, `'REQ-000002'`, `'request'`, `'open'`, `'requester'`, `'t'`, `'a@example.com'`))
	refused(insert(other, `'REQ-000002'`, `'request'`, `'open'`, `NULL`, `NULL`, `'a@example.com'`))
	refused(insert(other, `'REQ-000002'`, `'request'`, `'open'`, `NULL`, `'t'`, `'A@example.com'`))
	refused(insert(other, `'REQ-000002'`, `'request'`, `'open'`, `NULL`, `'t'`, `NULL`))

	// One person decides at most one line, and a decision is dated and signed.
	line := func(n, state, decided string) string {
		return `INSERT INTO desk_approvals (ticket_id, stage, line, group_name, state, decided_at, decided_by_actor) VALUES (` +
			ticket + `, 1, ` + n + `, 'g', '` + state + `', ` + decided + `)`
	}
	exec(line("1", "approved", "now(), 'user:b'"))
	refused(line("2", "approved", "now(), 'user:b'"))
	refused(line("2", "approved", "NULL, NULL"))
	refused(line("2", "approved", "now(), NULL"))
	refused(line("2", "requested", "now(), 'user:c'"))

	exec(`INSERT INTO desk_tasks (ticket_id, seq, key, kind, state) VALUES (` + ticket + `, 1, 'k', 'internal', 'pending')`)
	refused(`INSERT INTO desk_tasks (ticket_id, seq, key, kind, state) VALUES (` + ticket + `, 2, 'k', 'external', 'pending')`)
	exec(`INSERT INTO desk_comments (ticket_id, visibility, author_actor, author_kind, body, idempotency_key)
		VALUES (` + ticket + `, 'public', 'user:x', 'user', 'text', 'once')`)
	refused(`INSERT INTO desk_comments (ticket_id, visibility, author_actor, author_kind, body, idempotency_key)
		VALUES (` + ticket + `, 'public', 'user:x', 'user', 'text', 'once')`)
	refused(`INSERT INTO desk_comments (ticket_id, visibility, author_actor, author_kind) VALUES (` + ticket + `, 'public', 'user:x', 'user')`)
	exec(`INSERT INTO desk_outbox (channel, template, dedupe_key) VALUES ('email', 't', 'k')`)
	refused(`INSERT INTO desk_outbox (channel, template, dedupe_key) VALUES ('email', 't', 'k')`)
	exec(`INSERT INTO desk_outbox (channel, template, dedupe_key) VALUES ('provider', 'handoff', 'p')`)
	refused(`INSERT INTO desk_outbox (channel, template, dedupe_key) VALUES ('other', 't', 'o')`)
	refused(`INSERT INTO desk_group_members (group_name, kind, member) VALUES ('nobody', 'person', 'a@example.com')`)

	exec(`INSERT INTO desk_events (ticket_id, actor, kind) VALUES (` + ticket + `, 'user:x', 'ticket.created')`)
	refused(`UPDATE desk_events SET actor = 'user:y'`)
	refused(`DELETE FROM desk_events`)
	refused(`TRUNCATE desk_events CASCADE`)

	// What anonymisation blanks: the list is the promise, and each column must take NULL.
	var erasable []string
	rows, err := s.Pool.Query(ctx, `
		SELECT c.relname || '.' || a.attname || CASE WHEN a.attnotnull THEN ' (not nullable)' ELSE '' END
		FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid
		WHERE c.relname LIKE 'desk\_%' AND col_description(a.attrelid, a.attnum) = 'erasable'
		ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	erasable, err = pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	wantErasable := []string{
		"desk_approvals.comment", "desk_approvals.decided_by_email", "desk_approvals.decided_by_name",
		"desk_comments.author_email", "desk_comments.author_name", "desk_comments.body",
		"desk_identities.display_name",
		"desk_outbox.last_error", "desk_outbox.recipient",
		"desk_tasks.handoff_text", "desk_tasks.result_note",
		"desk_tickets.arrival_date", "desk_tickets.arrival_entity",
		"desk_tickets.filed_by_email", "desk_tickets.form", "desk_tickets.form_digest", "desk_tickets.idempotency_digest",
		"desk_tickets.requester_email", "desk_tickets.requester_name", "desk_tickets.requester_sub",
		"desk_tickets.resolution", "desk_tickets.title",
	}
	if !slices.Equal(erasable, wantErasable) {
		t.Errorf("erasable columns:\n got %v\nwant %v", erasable, wantErasable)
	}
	// What was filed is frozen (00011); anonymisation and a beneficiary who gets an address
	// are the two ways it changes.
	exec(`INSERT INTO desk_tickets (key, kind, type_key, definition_revision, type_digest, state, title, form,
		requester_name, filed_by_actor, filed_by_email, filed_via)
		VALUES ('REQ-000009', 'request', 't', 1, 'd', 'open', 't', '{"a":1}', 'New One', 'user:f', 'f@example.com', 'portal')`)
	future := ` WHERE key = 'REQ-000009'`
	for _, change := range []string{`form = '{"a":2}'`, `form_digest = 'sha256:' || repeat('b', 64)`, `type_key = 'u'`,
		`amount_cents = 1`, `filed_by_email = 'g@example.com'`, `filed_by_actor = 'user:g'`, `requester_name = 'Other'`,
		`requester_sub = 'user:g'`, `arrival_date = '2030-01-01'`} {
		refused(`UPDATE desk_tickets SET ` + change + future)
	}
	exec(`UPDATE desk_tickets SET state = 'closed', title = 'u'` + future)
	exec(`UPDATE desk_tickets SET requester_email = 'new.one@example.com'` + future)
	refused(`UPDATE desk_tickets SET requester_email = 'else@example.com'` + future)

	exec(`UPDATE desk_tickets SET anonymised_at = now(), title = NULL, form = NULL, requester_email = NULL`)
	exec(`UPDATE desk_comments SET erased_at = now(), body = NULL`)

	for {
		v, err := s.SchemaVersion(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if v < 11 {
			break
		}
		if err := s.MigrateDownOne(ctx); err != nil {
			t.Fatalf("down from %d: %v", v, err)
		}
	}
	if n := relations(); n != 0 {
		t.Errorf("%d desk tables or sequences survive their migration", n)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if n := relations(); n != want {
		t.Errorf("%d desk tables and sequences came back, want %d", n, want)
	}
}

// Migration 00017 lets a token take the desk scope; rolling it back keeps the row of such a
// token, revoked and with no scope.
func TestDeskTokenScopeGoesWithItsMigration(t *testing.T) {
	s := testdb.New(t)
	ctx := context.Background()
	// Each row needs a hash of its own.
	insert := `INSERT INTO api_tokens (name, hash, scopes, created_by)
		VALUES ('agent', convert_to(gen_random_uuid()::text, 'UTF8'), ARRAY['desk'], 'user:x')`
	if _, err := s.Pool.Exec(ctx, insert); err != nil {
		t.Fatal(err)
	}
	if err := s.MigrateDownOne(ctx); err != nil {
		t.Fatal(err)
	}
	var live int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM api_tokens WHERE revoked_at IS NULL OR cardinality(scopes) > 0`).Scan(&live); err != nil || live != 0 {
		t.Fatalf("%d desk token(s) survive, %v", live, err)
	}
	if _, err := s.Pool.Exec(ctx, insert); err == nil {
		t.Error("the desk scope is still accepted")
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if _, err := s.Pool.Exec(ctx, insert); err != nil {
		t.Fatal(err)
	}
}

// Migration 00015 binds who already filed or decided (ADR 0081): an address belongs to the
// subject that used it first.
func TestDeskIdentitiesAreBoundFromWhatWasFiled(t *testing.T) {
	s := testdb.New(t)
	ctx := context.Background()
	for {
		v, err := s.SchemaVersion(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if v < 15 {
			break
		}
		if err := s.MigrateDownOne(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		`INSERT INTO desk_definitions (revision, digest, content) VALUES (1, 'sha256:' || repeat('a', 64), '{}')`,
		`INSERT INTO desk_tickets (key, kind, type_key, definition_revision, type_digest, state, title,
			requester_email, filed_by_actor, filed_by_email, filed_via, created_at) VALUES
			('REQ-000001', 'request', 't', 1, 'd', 'open', 't', 'a@example.com', 'user:second', 'a@example.com', 'portal', now()),
			('REQ-000002', 'request', 't', 1, 'd', 'open', 't', 'a@example.com', 'user:first', 'a@example.com', 'portal', now() - interval '1 day')`,
	} {
		if _, err := s.Pool.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var subjects string
	if err := s.Pool.QueryRow(ctx, `SELECT string_agg(sub || ' ' || email, ',') FROM desk_identities`).Scan(&subjects); err != nil {
		t.Fatal(err)
	}
	if subjects != "user:first a@example.com" {
		t.Errorf("bound: %q", subjects)
	}
}
