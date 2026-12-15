package t3db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/t3"
)

// The fixture is a state database like T3's, as far as the lookup goes: the table, its columns,
// and a payload that holds the provider's own session ID (seen on T3 0.1.x, 2026-10-29).

const schema = `CREATE TABLE orchestration_v2_projection_provider_threads (
	thread_id TEXT, provider TEXT, payload_json TEXT, updated_at TEXT)`

type row struct{ thread, provider, payload, updated string }

func payload(native, app string) string {
	return `{"appThreadId":"` + app + `","nativeThreadRef":{"provider":"x","nativeId":"` + native + `"},"status":"ready"}`
}

// fixture makes T3's data directory (with userdata/statev2.sqlite) holding rows, and returns it.
func fixture(t *testing.T, rows ...row) string {
	t.Helper()
	home := t.TempDir()
	db := open(t, t3.StateDB(home))
	defer db.Close()
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		var thread any = r.thread
		if r.thread == "" {
			thread = nil
		}
		if _, err := db.Exec(`INSERT INTO orchestration_v2_projection_provider_threads VALUES (?, ?, ?, ?)`,
			thread, r.provider, r.payload, r.updated); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

// open opens (and makes) a database for writing, as T3 holds its own.
func open(t *testing.T, path string) *sql.DB {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	// As a URI, as the reader opens it: given as a plain name, a path with a ? in it is cut there.
	u := fileURL(path)
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	return db
}

// lookup asks about native in the data directory home. The user's own ~/.t3, which ThreadOf also
// tries, is swapped for an empty directory, so that nothing here reads the real T3's database.
func lookup(home, native string) (string, error) {
	return ThreadOf(context.Background(), "", home, native)
}

func TestMain(m *testing.M) {
	empty, err := os.MkdirTemp("", "t3db-home")
	if err != nil {
		panic(err)
	}
	os.Setenv("USERPROFILE", empty) // os.UserHomeDir on Windows
	os.Setenv("HOME", empty)
	code := m.Run()
	os.RemoveAll(empty)
	os.Exit(code)
}

func TestThreadOfFindsTheThreadOfAClaudeSessionAndOfACodexThread(t *testing.T) {
	home := fixture(t,
		row{"thread-claude", "claudeAgent", payload("claude-session-1", "thread-claude"), "2026-10-29T10:00:00Z"},
		row{"thread-codex", "codex", payload("codex-thread-9", "thread-codex"), "2026-10-29T10:05:00Z"},
		row{"thread-other", "claudeAgent", payload("claude-session-2", "thread-other"), "2026-10-29T10:06:00Z"})
	for native, want := range map[string]string{
		"claude-session-1": "thread-claude", "codex-thread-9": "thread-codex", "claude-session-2": "thread-other"} {
		if got, err := lookup(home, native); err != nil || got != want {
			t.Errorf("ThreadOf(%s) = %q, %v; want %q", native, got, err, want)
		}
	}
	if _, err := lookup(home, "no-such-session"); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown session: %v, want ErrNotFound", err)
	}
	if _, err := lookup(home, ""); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("no session ID: %v", err)
	}
}

// The data directory comes from T3CODE_HOME, else from where the command line is.
func TestThreadOfFindsTheDatabaseFromTheCLIsPath(t *testing.T) {
	home := fixture(t, row{"thread-1", "claudeAgent", payload("s1", "thread-1"), "2026-10-29T10:00:00Z"})
	cli := filepath.Join(home, "bin", "t3.cmd")
	if got, err := ThreadOf(context.Background(), cli, "", "s1"); err != nil || got != "thread-1" {
		t.Errorf("by the CLI's path: %q, %v", got, err)
	}
	if got, err := ThreadOf(context.Background(), filepath.Join(t.TempDir(), "bin", "t3"), home, "s1"); err != nil || got != "thread-1" {
		t.Errorf("by the home: %q, %v", got, err)
	}
}

// A session in two rows (resumed under another thread, an ID reused) is the one updated last; a
// row that left thread_id empty has the thread in its payload.
func TestThreadOfPicksTheNewestAndFallsBackToThePayload(t *testing.T) {
	home := fixture(t,
		row{"old-thread", "claudeAgent", payload("s1", "old-thread"), "2026-10-29T09:00:00Z"},
		row{"new-thread", "claudeAgent", payload("s1", "new-thread"), "2026-10-29T11:00:00Z"},
		row{"", "claudeAgent", payload("s2", "payload-thread"), "2026-10-29T09:00:00Z"})
	if got, err := lookup(home, "s1"); err != nil || got != "new-thread" {
		t.Errorf("s1: %q, %v", got, err)
	}
	if got, err := lookup(home, "s2"); err != nil || got != "payload-thread" {
		t.Errorf("s2: %q, %v", got, err)
	}
}

// A row T3 wrote that isn't JSON, or has no native ID, is passed over: it doesn't fail the lookup
// of everyone else's thread.
func TestThreadOfPassesOverRowsItCannotRead(t *testing.T) {
	home := fixture(t,
		row{"junk-1", "x", "not json at all", "2026-10-29T12:00:00Z"},
		row{"junk-2", "x", `{"nativeThreadRef":null}`, "2026-10-29T12:00:00Z"},
		row{"junk-3", "x", `{"nativeThreadRef":{"nativeId":null}}`, "2026-10-29T12:00:00Z"},
		row{"junk-4", "x", `[]`, "2026-10-29T12:00:00Z"},
		row{"real", "claudeAgent", payload("s1", "real"), "2026-10-29T10:00:00Z"})
	if got, err := lookup(home, "s1"); err != nil || got != "real" {
		t.Errorf("ThreadOf = %q, %v", got, err)
	}
}

// T3 runs its database in write-ahead log mode, where the newest rows may be only in the log; a
// reader that ignored the log (immutable mode does) would miss the thread just started. Nor may
// a read change the files.
func TestThreadOfSeesWhatIsOnlyInTheLogAndWritesNothing(t *testing.T) {
	home := t.TempDir()
	w := open(t, t3.StateDB(home))
	defer w.Close()
	for _, q := range []string{`PRAGMA journal_mode=WAL`, `PRAGMA wal_autocheckpoint=0`, schema,
		`INSERT INTO orchestration_v2_projection_provider_threads VALUES ('thread-new', 'claudeAgent', '` + payload("s-new", "thread-new") + `', '2026-10-29T10:00:00Z')`} {
		if _, err := w.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	wal := t3.StateDB(home) + "-wal"
	if fi, err := os.Stat(wal); err != nil || fi.Size() == 0 {
		t.Fatalf("the row should be in the log only: %v", err)
	}
	before := sums(t, home)
	for range 3 {
		if got, err := lookup(home, "s-new"); err != nil || got != "thread-new" {
			t.Fatalf("ThreadOf = %q, %v", got, err)
		}
	}
	if after := sums(t, home); after != before {
		t.Errorf("the lookup changed the files:\nbefore %s\nafter  %s", before, after)
	}
}

// sums fingerprints the database file and its log (not the shared-memory index, which every reader
// of a log-mode database keeps).
func sums(t *testing.T, home string) string {
	t.Helper()
	var out string
	for _, suffix := range []string{"", "-wal"} {
		b, err := os.ReadFile(t3.StateDB(home) + suffix)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		out += fmt.Sprintf("%x ", sha256.Sum256(b))
	}
	return out
}

// What a path could be taken for in a URI (a ?, a #, a space) is escaped, on every platform: the
// path with a ? in it can only be made on some of them, but its URI can be checked on all.
func TestDSNEscapesWhatAPathCouldBeTakenFor(t *testing.T) {
	got := dsn("/t3/what?is this#x/userdata/statev2.sqlite")
	const path = "file:///t3/what%3Fis%20this%23x/userdata/statev2.sqlite?"
	if !strings.HasPrefix(got, path) {
		t.Errorf("dsn = %q, want it to start with %q", got, path)
	}
	for _, want := range []string{"mode=ro", "query_only%281%29", "busy_timeout%28"} {
		if !strings.Contains(got, want) {
			t.Errorf("dsn = %q, want %q in it", got, want)
		}
	}
}

// A path with a space, a percent sign or a question mark in it opens as itself, not as a URI.
func TestThreadOfOpensOddPaths(t *testing.T) {
	dirs := []string{"t3 home", "100%25 sure", "a#b&c=d", "ünï"}
	if runtime.GOOS != "windows" {
		dirs = append(dirs, "what?is this") // a name Windows doesn't allow
	}
	for _, dir := range dirs {
		root := filepath.Join(t.TempDir(), dir)
		db := open(t, t3.StateDB(root))
		for _, q := range []string{schema, `INSERT INTO orchestration_v2_projection_provider_threads VALUES ('thread-1', 'x', '` + payload("s1", "thread-1") + `', '1')`} {
			if _, err := db.Exec(q); err != nil {
				t.Fatalf("%s: %v", dir, err)
			}
		}
		db.Close()
		if got, err := lookup(root, "s1"); err != nil || got != "thread-1" {
			t.Errorf("%q: ThreadOf = %q, %v", dir, got, err)
		}
	}
}

const threadsSchema = `CREATE TABLE orchestration_v2_projection_threads (thread_id TEXT PRIMARY KEY, title TEXT, payload_json TEXT)`

func titleFixture(t *testing.T, stmts ...string) string {
	t.Helper()
	home := t.TempDir()
	db := open(t, t3.StateDB(home))
	defer db.Close()
	for _, s := range append([]string{threadsSchema}, stmts...) {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func TestTitleOfReadsTheThreadsTitle(t *testing.T) {
	home := titleFixture(t,
		`INSERT INTO orchestration_v2_projection_threads VALUES ('thread-a', 'Offer Help to Murmur Session', '{"title":"Offer Help to Murmur Session"}')`,
		`INSERT INTO orchestration_v2_projection_threads VALUES ('thread-untitled', NULL, '{}')`)
	ctx := context.Background()
	if got, err := TitleOf(ctx, "", home, "thread-a"); err != nil || got != "Offer Help to Murmur Session" {
		t.Errorf("got %q, %v", got, err)
	}
	if got, err := TitleOf(ctx, "", home, "thread-untitled"); err != nil || got != "" {
		t.Errorf("a thread with no title: %q, %v", got, err)
	}
	if got, err := TitleOf(ctx, "", home, "thread-none"); !errors.Is(err, ErrNotFound) || got != "" {
		t.Errorf("a thread with no row: %q, %v", got, err)
	}
	if _, err := TitleOf(ctx, "", home, ""); err == nil {
		t.Errorf("no thread gave no error")
	}
}

// The tables StateOf reads, with the columns it reads (T3 0.1.x, 2026-11-07).
const stateSchema = `CREATE TABLE orchestration_v2_projection_threads (thread_id TEXT PRIMARY KEY, title TEXT,
	archived_at TEXT, deleted_at TEXT, payload_json TEXT);
CREATE TABLE orchestration_v2_projection_runs (run_id TEXT PRIMARY KEY, thread_id TEXT, status TEXT,
	requested_at TEXT, completed_at TEXT, ordinal INTEGER)`

func TestStateOfReadsSettledAndTheLatestRun(t *testing.T) {
	home := t.TempDir()
	db := open(t, t3.StateDB(home))
	for _, s := range []string{
		stateSchema,
		`INSERT INTO orchestration_v2_projection_threads VALUES
			('idle', 't', NULL, NULL, '{"settledOverride":null}'),
			('settled', 't', NULL, NULL, '{"settledOverride":"settled","settledAt":"2026-11-07T22:29:15.455Z"}'),
			('archived', 't', '2026-11-07T20:00:00.000Z', NULL, '{}'),
			('deleted', 't', NULL, '2026-11-07T20:00:00.000Z', '{}'),
			('busy', 't', NULL, NULL, '{"modelSelection":{"instanceId":"claude_personal","model":"claude-opus-5-5"}}'),
			('new', 't', NULL, NULL, 'not json'),
			('child', 't', NULL, NULL, '{"lineage":{"parentThreadId":"idle","relationshipToParent":"subagent","rootThreadId":"idle"}}'),
			('left', 't', NULL, NULL, '{}'),
			('cancelled', 't', NULL, NULL, '{}'),
			('tied', 't', NULL, NULL, '{}')`,
		`INSERT INTO orchestration_v2_projection_runs VALUES
			('r1', 'idle', 'completed', '2026-11-07T22:00:00.000Z', '2026-11-07T22:05:00.000Z', 1),
			('r2', 'idle', 'interrupted', '2026-11-07T22:28:36.290Z', '2026-11-07T22:29:10.318Z', 2),
			('r3', 'busy', 'completed', '2026-11-07T21:00:00.000Z', '2026-11-07T21:01:00.000Z', 3),
			('r4', 'busy', 'running', '2026-11-07T22:30:00.000Z', NULL, 4),
			('r5', 'left', 'queued', '2026-11-03T06:10:16.275Z', NULL, 5),
			('r6', 'left', 'completed', '2026-11-07T21:00:00.000Z', '2026-11-07T21:01:00.000Z', 6),
			('r7', 'cancelled', 'running', '2026-11-07T22:00:00.000Z', NULL, 1),
			('r8', 'cancelled', 'cancelled', '2026-11-07T22:10:00.000Z', '2026-11-07T22:11:00.000Z', 2),
			('r9', 'tied', 'completed', '2026-11-07T23:00:00.000Z', '2026-11-07T23:05:00.000Z', 1),
			('r10', 'tied', 'running', '2026-11-07T23:00:00.000Z', NULL, 2)`,
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	want := map[string]State{
		"idle":     {LastRun: at("2026-11-07T22:29:10.318Z")},
		"settled":  {Settled: true},
		"archived": {Settled: true},
		"deleted":  {Settled: true},
		"busy":     {Busy: true, LastRun: at("2026-11-07T22:30:00.000Z"), Model: "claude-opus-5-5"},
		"new":      {},
		"child":    {Parent: "idle"},
		"left":     {Busy: true, Left: true, LastRun: at("2026-11-07T21:01:00.000Z")},
		// A follow-up taken out of the queue leaves the run going a turn (#672), and of two runs
		// asked for at once, the later by T3's ordinal is the newest.
		"cancelled": {Busy: true, LastRun: at("2026-11-07T22:11:00.000Z")},
		"tied":      {Busy: true, LastRun: at("2026-11-07T23:05:00.000Z")},
	}
	ctx := context.Background()
	for thread, w := range want {
		got, err := StateOf(ctx, "", home, thread)
		if err != nil || got != w {
			t.Errorf("%s: %+v, %v; want %+v", thread, got, err, w)
		}
	}
	if _, err := StateOf(ctx, "", home, "none"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a thread with no row: %v", err)
	}
	if _, err := StateOf(ctx, "", home, ""); err == nil {
		t.Errorf("no thread gave no error")
	}
}

func TestStateOfFailsOnATimeItCannotRead(t *testing.T) {
	home := t.TempDir()
	db := open(t, t3.StateDB(home))
	for _, s := range []string{
		stateSchema,
		`INSERT INTO orchestration_v2_projection_threads VALUES ('a', 't', NULL, NULL, '{}')`,
		`INSERT INTO orchestration_v2_projection_runs VALUES ('r', 'a', 'completed', 'yesterday', 'yesterday', 1)`,
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	if _, err := StateOf(context.Background(), "", home, "a"); err == nil {
		t.Errorf("a run time that isn't a time gave no error")
	}
}

func TestReaderCachesByFingerprintAndInvalidatesOnWrite(t *testing.T) {
	for _, wal := range []bool{false, true} {
		name := "rollback"
		if wal {
			name = "wal"
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			path := t3.StateDB(home)
			w := open(t, path)
			defer w.Close()
			if wal {
				if _, err := w.Exec(`PRAGMA journal_mode=WAL`); err != nil {
					t.Fatal(err)
				}
			}
			for _, s := range []string{
				stateSchema,
				`INSERT INTO orchestration_v2_projection_threads VALUES
					('t1', 'First title', NULL, NULL, '{"modelSelection":{"model":"m1"}}'),
					('t2', 'Second title', NULL, NULL, '{}')`,
				`INSERT INTO orchestration_v2_projection_runs VALUES
					('r1', 't1', 'running', '2026-11-07T22:00:00.000Z', NULL, 1)`,
			} {
				if _, err := w.Exec(s); err != nil {
					t.Fatal(err)
				}
			}
			if !wal {
				// Non-SHM databases only cache once their mtime has settled past fpSettle.
				old := time.Now().Add(-5 * time.Second)
				if err := os.Chtimes(path, old, old); err != nil {
					t.Fatal(err)
				}
			}

			r := NewReader()
			defer r.Close()
			ctx := context.Background()

			// Cold batch read: 1 query batch for all requested threads (including a missing one).
			got, errs := r.StatesOf(ctx, "", home, []string{"t1", "t2", "missing"})
			if errs["t1"] != nil || !got["t1"].Busy || got["t1"].Model != "m1" {
				t.Fatalf("t1 = %+v, %v", got["t1"], errs["t1"])
			}
			if errs["t2"] != nil || got["t2"].Busy {
				t.Fatalf("t2 = %+v, %v", got["t2"], errs["t2"])
			}
			if !errors.Is(errs["missing"], ErrNotFound) {
				t.Fatalf("missing err = %v, want ErrNotFound", errs["missing"])
			}
			if n := r.queries.Load(); n != 1 {
				t.Fatalf("queries after cold StatesOf = %d, want 1", n)
			}

			// Repeat StatesOf and StateOf with no DB change: 0 additional SQLite queries.
			got2, errs2 := r.StatesOf(ctx, "", home, []string{"t1", "t2", "missing"})
			if errs2["t1"] != nil || got2["t1"] != got["t1"] || !errors.Is(errs2["missing"], ErrNotFound) {
				t.Fatalf("cached StatesOf mismatch: %+v, %v", got2, errs2)
			}
			if st, err := r.StateOf(ctx, "", home, "t1"); err != nil || st != got["t1"] {
				t.Fatalf("cached StateOf = %+v, %v", st, err)
			}
			if n := r.queries.Load(); n != 1 {
				t.Fatalf("queries after cached reads = %d, want 1", n)
			}

			// TitlesOf populates its cache in one batch, then TitleOf hits cache.
			titles1, terrs1 := r.TitlesOf(ctx, "", home, []string{"t1", "t2", "missing"})
			if terrs1["t1"] != nil || titles1["t1"] != "First title" || terrs1["t2"] != nil || titles1["t2"] != "Second title" || !errors.Is(terrs1["missing"], ErrNotFound) {
				t.Fatalf("TitlesOf = %+v, %v", titles1, terrs1)
			}
			title2, err := r.TitleOf(ctx, "", home, "t1")
			if err != nil || title2 != "First title" {
				t.Fatalf("cached TitleOf(t1) = %q, %v", title2, err)
			}
			if n := r.queries.Load(); n != 2 {
				t.Fatalf("queries after TitlesOf + cached TitleOf = %d, want 2", n)
			}

			// Writer modifies DB: on-disk headers change, invalidating both state and title caches.
			for _, s := range []string{
				`UPDATE orchestration_v2_projection_threads SET title = 'Renamed' WHERE thread_id = 't1'`,
				`UPDATE orchestration_v2_projection_runs SET status = 'completed', completed_at = '2026-11-07T22:05:00.000Z' WHERE run_id = 'r1'`,
				`INSERT INTO orchestration_v2_projection_threads VALUES ('missing', 'Now here', NULL, NULL, '{"settledOverride":"settled"}')`,
			} {
				if _, err := w.Exec(s); err != nil {
					t.Fatal(err)
				}
			}

			got3, errs3 := r.StatesOf(ctx, "", home, []string{"t1", "missing"})
			if errs3["t1"] != nil || got3["t1"].Busy || got3["t1"].LastRun.IsZero() {
				t.Fatalf("after write t1 = %+v, %v", got3["t1"], errs3["t1"])
			}
			if errs3["missing"] != nil || !got3["missing"].Settled {
				t.Fatalf("after write missing = %+v, %v", got3["missing"], errs3["missing"])
			}
			title3, err := r.TitleOf(ctx, "", home, "t1")
			if err != nil || title3 != "Renamed" {
				t.Fatalf("after write TitleOf(t1) = %q, %v", title3, err)
			}
		})
	}
}

func TestReaderStatesOfIsolatesPerThreadErrorsAndHandlesEdgeOrdinals(t *testing.T) {
	home := t.TempDir()
	db := open(t, t3.StateDB(home))
	for _, s := range []string{
		stateSchema,
		`INSERT INTO orchestration_v2_projection_threads VALUES
			('good', 't', NULL, NULL, '{"modelSelection":{"model":"ok"}}'),
			('bad-time', 't', NULL, NULL, '{}'),
			('neg-ord', 't', NULL, NULL, '{}'),
			('null-ord', 't', NULL, NULL, '{}')`,
		`INSERT INTO orchestration_v2_projection_runs VALUES
			('r1', 'good', 'running', '2026-11-07T22:00:00.000Z', NULL, 1),
			('r2', 'bad-time', 'completed', 'not-a-time', 'not-a-time', 1),
			('r3', 'neg-ord', 'running', '2026-11-07T22:00:00.000Z', NULL, -2),
			('r4', 'neg-ord', 'completed', '2026-11-07T22:00:00.000Z', '2026-11-07T22:01:00.000Z', -1),
			('r5', 'null-ord', 'completed', '2026-11-07T22:00:00.000Z', '2026-11-07T22:01:00.000Z', NULL),
			('r6', 'null-ord', 'running', '2026-11-07T22:00:00.000Z', NULL, 0)`,
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	r := NewReader()
	defer r.Close()
	got, errs := r.StatesOf(context.Background(), "", home, []string{"good", "bad-time", "neg-ord", "null-ord"})
	if errs["good"] != nil || !got["good"].Busy || got["good"].Model != "ok" {
		t.Errorf("good = %+v, %v", got["good"], errs["good"])
	}
	if errs["bad-time"] == nil || errors.Is(errs["bad-time"], ErrNotFound) {
		t.Errorf("bad-time err = %v, want parse error", errs["bad-time"])
	}
	if _, ok := got["bad-time"]; ok {
		t.Errorf("bad-time should not appear in states map")
	}
	// neg-ord: -1 > -2, so completed (-1) is newer than running (-2) -> Busy && Left.
	if errs["neg-ord"] != nil || !got["neg-ord"].Busy || !got["neg-ord"].Left {
		t.Errorf("neg-ord = %+v, %v; want Busy=true Left=true", got["neg-ord"], errs["neg-ord"])
	}
	// null-ord: 0 > NULL, so running (0) is newer than completed (NULL) -> Busy && !Left.
	if errs["null-ord"] != nil || !got["null-ord"].Busy || got["null-ord"].Left {
		t.Errorf("null-ord = %+v, %v; want Busy=true Left=false", got["null-ord"], errs["null-ord"])
	}
}

func TestReaderReleaseReopensReplacedDatabase(t *testing.T) {
	home := t.TempDir()
	path := t3.StateDB(home)
	writeDB := func(title string) {
		db := open(t, path)
		for _, s := range []string{
			stateSchema,
			`INSERT INTO orchestration_v2_projection_threads VALUES ('t1', '` + title + `', NULL, NULL, '{}')`,
		} {
			if _, err := db.Exec(s); err != nil {
				t.Fatal(err)
			}
		}
		db.Close()
	}
	writeDB("v1")

	r := NewReader()
	defer r.Close()
	ctx := context.Background()
	if got, err := r.TitleOf(ctx, "", home, "t1"); err != nil || got != "v1" {
		t.Fatalf("v1 TitleOf = %q, %v", got, err)
	}
	// Release closes the handle so the file can be removed and recreated even on Windows.
	r.Release()
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove after Release: %v", err)
	}
	writeDB("v2")
	if got, err := r.TitleOf(ctx, "", home, "t1"); err != nil || got != "v2" {
		t.Fatalf("v2 TitleOf = %q, %v", got, err)
	}
}

func TestReaderDropsCacheAfterQueryError(t *testing.T) {
	home := t.TempDir()
	w := open(t, t3.StateDB(home))
	defer w.Close()
	for _, s := range []string{
		stateSchema,
		`INSERT INTO orchestration_v2_projection_threads VALUES ('t1', 'Title 1', NULL, NULL, '{}')`,
		`INSERT INTO orchestration_v2_projection_runs VALUES ('r1', 't1', 'running', '2026-11-07T22:00:00.000Z', NULL, 1)`,
	} {
		if _, err := w.Exec(s); err != nil {
			t.Fatal(err)
		}
	}

	r := NewReader()
	defer r.Close()
	ctx := context.Background()

	// Warm both caches on connection #1 (data_version starts at 2).
	if st, err := r.StateOf(ctx, "", home, "t1"); err != nil || !st.Busy {
		t.Fatalf("initial StateOf = %+v, %v", st, err)
	}
	if title, err := r.TitleOf(ctx, "", home, "t1"); err != nil || title != "Title 1" {
		t.Fatalf("initial TitleOf = %q, %v", title, err)
	}

	// Trigger a cancelled query so the pool could otherwise swap connections and reset data_version.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.StateOf(cctx, "", home, "t2"); err == nil {
		t.Fatalf("cancelled StateOf unexpectedly succeeded")
	}

	// Writer commits a change while the reader is idle.
	if _, err := w.Exec(`UPDATE orchestration_v2_projection_runs SET status = 'completed', completed_at = '2026-11-07T22:05:00.000Z' WHERE run_id = 'r1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Exec(`UPDATE orchestration_v2_projection_threads SET title = 'Title 2' WHERE thread_id = 't1'`); err != nil {
		t.Fatal(err)
	}

	// Neither cache may serve stale data after the cancelled query.
	if st, err := r.StateOf(ctx, "", home, "t1"); err != nil || st.Busy {
		t.Fatalf("post-cancel StateOf = %+v, %v; want Busy=false", st, err)
	}
	if title, err := r.TitleOf(ctx, "", home, "t1"); err != nil || title != "Title 2" {
		t.Fatalf("post-cancel TitleOf = %q, %v; want Title 2", title, err)
	}
}

// Reader must never hold a SQLite connection or OS file handle open between calls: T3's database
// maintenance (BEGIN EXCLUSIVE / t3 doctor --fix) and Windows file resets/deletes must succeed
// immediately after the T3 writer closes, without calling Reader.Release or Reader.Close.
func TestReaderNeverBlocksExclusiveMaintenanceOrDelete(t *testing.T) {
	home := t.TempDir()
	path := t3.StateDB(home)
	w := open(t, path)
	for _, s := range []string{
		`PRAGMA journal_mode=WAL`,
		stateSchema,
		`INSERT INTO orchestration_v2_projection_threads VALUES ('t1', 'Before maint', NULL, NULL, '{}')`,
		`INSERT INTO orchestration_v2_projection_runs VALUES ('r1', 't1', 'running', '2026-11-07T22:00:00.000Z', NULL, 1)`,
	} {
		if _, err := w.Exec(s); err != nil {
			w.Close()
			t.Fatal(err)
		}
	}

	r := NewReader()
	defer r.Close()
	ctx := context.Background()

	// Populate both caches while WAL writer is active.
	if st, err := r.StateOf(ctx, "", home, "t1"); err != nil || !st.Busy {
		w.Close()
		t.Fatalf("initial StateOf = %+v, %v", st, err)
	}
	if title, err := r.TitleOf(ctx, "", home, "t1"); err != nil || title != "Before maint" {
		w.Close()
		t.Fatalf("initial TitleOf = %q, %v", title, err)
	}

	// Simulate T3 exiting: writer closes, then maintenance runs BEGIN EXCLUSIVE (without calling
	// r.Release or r.Close).
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	maint := open(t, path)
	if _, err := maint.Exec(`BEGIN EXCLUSIVE`); err != nil {
		maint.Close()
		t.Fatalf("BEGIN EXCLUSIVE blocked by idle Reader: %v", err)
	}
	if _, err := maint.Exec(`UPDATE orchestration_v2_projection_threads SET title = 'After maint' WHERE thread_id = 't1'`); err != nil {
		maint.Close()
		t.Fatal(err)
	}
	if _, err := maint.Exec(`COMMIT`); err != nil {
		maint.Close()
		t.Fatal(err)
	}
	if err := maint.Close(); err != nil {
		t.Fatal(err)
	}

	if title, err := r.TitleOf(ctx, "", home, "t1"); err != nil || title != "After maint" {
		t.Fatalf("post-maintenance TitleOf = %q, %v; want After maint", title, err)
	}

	// Deleting and recreating the DB file must also succeed immediately (even on Windows) without
	// calling r.Release or r.Close.
	if err := os.Remove(path); err != nil {
		t.Fatalf("os.Remove blocked by idle Reader: %v", err)
	}
	recreated := open(t, path)
	for _, s := range []string{
		stateSchema,
		`INSERT INTO orchestration_v2_projection_threads VALUES ('t1', 'Recreated', NULL, NULL, '{}')`,
	} {
		if _, err := recreated.Exec(s); err != nil {
			recreated.Close()
			t.Fatal(err)
		}
	}
	if err := recreated.Close(); err != nil {
		t.Fatal(err)
	}
	if title, err := r.TitleOf(ctx, "", home, "t1"); err != nil || title != "Recreated" {
		t.Fatalf("post-recreate TitleOf = %q, %v; want Recreated", title, err)
	}
}

func TestReaderKeepPrunesUnusedPaths(t *testing.T) {
	makeDB := func(title string) string {
		home := t.TempDir()
		path := t3.StateDB(home)
		db := open(t, path)
		for _, s := range []string{
			stateSchema,
			`INSERT INTO orchestration_v2_projection_threads VALUES ('t1', '` + title + `', NULL, NULL, '{}')`,
		} {
			if _, err := db.Exec(s); err != nil {
				db.Close()
				t.Fatal(err)
			}
		}
		db.Close()
		old := time.Now().Add(-5 * time.Second)
		_ = os.Chtimes(path, old, old)
		return home
	}
	homeA, homeB := makeDB("A"), makeDB("B")
	r := NewReader()
	defer r.Close()
	ctx := context.Background()

	if got, err := r.TitleOf(ctx, "", homeA, "t1"); err != nil || got != "A" {
		t.Fatalf("homeA TitleOf = %q, %v", got, err)
	}
	if got, err := r.TitleOf(ctx, "", homeB, "t1"); err != nil || got != "B" {
		t.Fatalf("homeB TitleOf = %q, %v", got, err)
	}
	r.Keep([][2]string{{"", homeA}})
	r.mu.Lock()
	n := len(r.dbs)
	_, hasA := r.dbs[t3.StateDB(homeA)]
	_, hasB := r.dbs[t3.StateDB(homeB)]
	r.mu.Unlock()
	if n != 1 || !hasA || hasB {
		t.Fatalf("after Keep(homeA): len=%d hasA=%v hasB=%v; want 1, true, false", n, hasA, hasB)
	}
}
