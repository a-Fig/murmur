// Package t3db finds the T3 Code thread a coding agent's session belongs to, in T3's own state
// database. T3 puts the thread's ID in Claude Code's environment (T3CODE_THREAD_ID, seen in T3
// 0.1.x on 2026-11-15), and Claude Code's MCP server takes it from there (#642), but a Codex MCP
// server gets T3CODE_CLI_PATH and nothing else to say which thread it is in. The database does. In
// orchestration_v2_projection_provider_threads, each thread is tied to the session its provider
// runs it with, and payload_json.nativeThreadRef.nativeId is that session's own ID: the Claude
// Code session ID or the Codex thread ID, next to the thread's ID (seen on T3 0.1.x, 2026-10-29).
//
// The database is T3's internal state and may change in any update, and T3 has it open for
// writing at the same moment. So the lookup only reads, in SQLite's read-only mode (never
// immutable, which would ignore the write-ahead log and miss the newest threads), it waits no
// longer than a moment for a lock, and any trouble is an error for the caller to shrug off.
//
// The reader is modernc.org/sqlite: SQLite itself, translated to Go, so it needs no C compiler
// and cross-compiles like the rest of Murmur, and its file locking and shared-memory index for the
// write-ahead log are SQLite's own, which matters when another process has the file open. It adds
// about 6 MB to the binary (t4.exe for Windows, 17.7 MB to 23.8 MB, 2026-10-29); ncruces/go-sqlite3,
// which runs SQLite as WebAssembly, added 10.5 MB on a probe and brings locking of its own.
package t3db

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/a-Fig/murmur/internal/t3"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// ErrNotFound means the database has no thread for the session.
var ErrNotFound = errors.New("T3's database has no thread for this session")

// Timeouts, variables so tests needn't wait them out. Busy is how long SQLite waits on a lock the
// writer holds; Total bounds the whole lookup.
var (
	Busy  = 1500 * time.Millisecond
	Total = 4 * time.Second
)

// maxBatch caps the number of thread IDs per IN (...) query, well under SQLite's variable limit.
const maxBatch = 500

// threadQuery finds the thread of a native session ID. A row whose payload isn't JSON, or has no
// native ID, is passed over rather than failing the query for everyone. The thread_id column is
// what T3 fills in; the payload's appThreadId is the same thing, for a row that left the column
// empty. A session in more than one row, resumed under another thread or an ID reused, takes the
// most recently updated.
const threadQuery = `
SELECT COALESCE(thread_id, json_extract(payload_json, '$.appThreadId'))
FROM orchestration_v2_projection_provider_threads
WHERE (CASE WHEN json_valid(payload_json) THEN json_extract(payload_json, '$.nativeThreadRef.nativeId') END) = ?
ORDER BY updated_at DESC
LIMIT 1`

// ThreadOf finds the T3 thread whose provider session is native: a Claude Code session ID or a
// Codex thread ID. cli is T3CODE_CLI_PATH and home T3CODE_HOME; either may be empty, and they say
// where T3's data directory is. It reads and writes nothing else.
func ThreadOf(ctx context.Context, cli, home, native string) (string, error) {
	if native == "" {
		return "", errors.New("no session ID to look up")
	}
	path, _, err := findDB(cli, home)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, Total)
	defer cancel()
	db, err := OpenReadOnly(path)
	if err != nil {
		return "", err
	}
	defer db.Close()
	return queryThreadOf(ctx, db, native)
}

func queryThreadOf(ctx context.Context, db *sql.DB, native string) (string, error) {
	var thread sql.NullString
	err := db.QueryRowContext(ctx, threadQuery, native).Scan(&thread)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", ErrNotFound
	case err != nil:
		return "", fmt.Errorf("reading T3's database: %w", err)
	case !thread.Valid || thread.String == "":
		return "", ErrNotFound
	}
	return thread.String, nil
}

// titleQuery reads a thread's title, the one T3 shows for it in its sidebar (seen on T3 0.1.x,
// 2026-10-30; Codex's own name for the conversation is a different field, and T3 never copies the
// title into it).
const titleQuery = `SELECT title FROM orchestration_v2_projection_threads WHERE thread_id = ?`

func queryTitles(ctx context.Context, db *sql.DB, ids []string) (titles map[string]string, perErr map[string]error, err error) {
	titles = make(map[string]string, len(ids))
	perErr = map[string]error{}
	if len(ids) == 0 {
		return titles, perErr, nil
	}
	for start := 0; start < len(ids); start += maxBatch {
		chunk := ids[start:min(start+maxBatch, len(ids))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		q := `SELECT thread_id, title FROM orchestration_v2_projection_threads WHERE thread_id IN (` + placeholders(len(chunk)) + `)`
		rows, qerr := db.QueryContext(ctx, q, args...)
		if qerr != nil {
			return nil, nil, fmt.Errorf("reading T3's database: %w", qerr)
		}
		for rows.Next() {
			var id string
			var title sql.NullString
			if serr := rows.Scan(&id, &title); serr != nil {
				rows.Close()
				return nil, nil, fmt.Errorf("reading T3's database: %w", serr)
			}
			titles[id] = title.String
		}
		if rerr := rows.Err(); rerr != nil {
			rows.Close()
			return nil, nil, fmt.Errorf("reading T3's database: %w", rerr)
		}
		rows.Close()
	}
	for _, id := range ids {
		if _, ok := titles[id]; !ok {
			perErr[id] = ErrNotFound
		}
	}
	return titles, perErr, nil
}

// TitleOf reads the title of T3 thread, as ThreadOf reads its row: read-only, with a short wait on
// a lock, any trouble an error. "" with no error means the thread has no title yet.
func TitleOf(ctx context.Context, cli, home, thread string) (string, error) {
	if thread == "" {
		return "", errors.New("no thread to look up")
	}
	path, _, err := findDB(cli, home)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, Total)
	defer cancel()
	db, err := OpenReadOnly(path)
	if err != nil {
		return "", err
	}
	defer db.Close()
	return queryTitleOf(ctx, db, thread)
}

func queryTitleOf(ctx context.Context, db *sql.DB, thread string) (string, error) {
	var title sql.NullString
	err := db.QueryRowContext(ctx, titleQuery, thread).Scan(&title)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", ErrNotFound
	case err != nil:
		return "", fmt.Errorf("reading T3's database: %w", err)
	}
	return title.String, nil
}

// State is a T3 thread as its database shows it.
//
// Read from orchestration_v2_projection_threads (archived_at, deleted_at, and payload_json's
// settledOverride, lineage.parentThreadId, modelSelection.model; T3 0.1.x, 2026-11-07/08) and
// orchestration_v2_projection_runs (status, requested_at, completed_at, ordinal). A cancelled run
// doesn't count as the newest: it is a follow-up the user took out of T3's queue, usually while
// the run before it was still going (159 of 228 cancelled runs on 2026-11-16), and the run going
// then is no less a turn (#672).
type State struct {
	// Settled says the thread is settled, archived or deleted: done with, as far as T3's user is
	// concerned.
	Settled bool
	// Busy says a run of the thread is queued or running.
	Busy bool
	// Left says Busy only for runs older than the thread's newest, which isn't going: runs T3 left
	// queued or running while later ones came and went, which no turn will end (#607).
	Left bool
	// LastRun is when the thread's latest run finished, or was asked for if it hasn't; zero if it
	// has had none.
	LastRun time.Time
	// Parent is the thread that started this one (a delegate or a subagent), "" for a thread a
	// user started.
	Parent string
	// Model is the model the thread runs, as the client names it (claude-opus-5-5); "" if T3
	// doesn't say.
	Model string
}

// StateOf reads T3 thread's State, as ThreadOf reads its row: read-only, with a short wait on a
// lock, any trouble an error. A time T3 wrote in a form that doesn't parse is an error too.
func StateOf(ctx context.Context, cli, home, thread string) (State, error) {
	if thread == "" {
		return State{}, errors.New("no thread to look up")
	}
	path, _, err := findDB(cli, home)
	if err != nil {
		return State{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, Total)
	defer cancel()
	db, err := OpenReadOnly(path)
	if err != nil {
		return State{}, err
	}
	defer db.Close()
	states, errs, err := queryStates(ctx, db, []string{thread})
	if err != nil {
		return State{}, err
	}
	if e := errs[thread]; e != nil {
		return State{}, e
	}
	st, ok := states[thread]
	if !ok {
		return State{}, ErrNotFound
	}
	return st, nil
}

// jsonText decodes JSON values similarly to SQLite's json_extract when scanned as text: strings
// unquoted, null as "", and other values (numbers, booleans, objects, arrays) as compact JSON.
// This avoids parsing payload_json in SQLite three separate times.
type jsonText string

func (t *jsonText) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*t = ""
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err == nil {
			*t = jsonText(s)
		}
		return nil
	}
	var buf bytes.Buffer
	if json.Compact(&buf, b) == nil {
		*t = jsonText(buf.String())
	} else {
		*t = jsonText(b)
	}
	return nil
}

// optObject decodes a JSON object into V and silently ignores non-object values (such as a string,
// array, or null) so an unexpected shape in one field never disturbs sibling fields.
type optObject[T any] struct{ V T }

func (o *optObject[T]) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '{' {
		_ = json.Unmarshal(b, &o.V)
	}
	return nil
}

type threadPayload struct {
	SettledOverride jsonText `json:"settledOverride"`
	Lineage         optObject[struct {
		ParentThreadID jsonText `json:"parentThreadId"`
	}] `json:"lineage"`
	ModelSelection optObject[struct {
		Model jsonText `json:"model"`
	}] `json:"modelSelection"`
}

func parseThreadPayload(raw string) threadPayload {
	var p threadPayload
	raw = strings.TrimSpace(raw)
	if len(raw) > 0 && raw[0] == '{' {
		_ = json.Unmarshal([]byte(raw), &p)
	}
	return p
}

// queryStates reads State for each thread ID in ids in two batched queries inside a single
// read-only transaction: one for orchestration_v2_projection_threads (decoding payload_json once
// in Go) and one single-pass GROUP BY over orchestration_v2_projection_runs (avoiding correlated
// subqueries and temp B-tree sorts). A database-level error returns err != nil; per-thread
// outcomes (ErrNotFound or an unparseable run timestamp) are returned in perErr so one bad thread
// does not break the rest of the batch.
func queryStates(ctx context.Context, db *sql.DB, ids []string) (states map[string]State, perErr map[string]error, err error) {
	states = make(map[string]State, len(ids))
	perErr = map[string]error{}
	if len(ids) == 0 {
		return states, perErr, nil
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, nil, fmt.Errorf("reading T3's database: %w", err)
	}
	defer tx.Rollback()

	for start := 0; start < len(ids); start += maxBatch {
		chunk := ids[start:min(start+maxBatch, len(ids))]
		if err := queryStatesChunk(ctx, tx, chunk, states, perErr); err != nil {
			return nil, nil, fmt.Errorf("reading T3's database: %w", err)
		}
	}
	for _, id := range ids {
		if _, ok := states[id]; !ok {
			if _, hasErr := perErr[id]; !hasErr {
				perErr[id] = ErrNotFound
			}
		}
	}
	return states, perErr, nil
}

func queryStatesChunk(ctx context.Context, tx *sql.Tx, ids []string, states map[string]State, perErr map[string]error) error {
	ph := placeholders(len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}

	// Only the four columns StateOf depends on (title stays unread for schema-drift isolation).
	qThreads := `SELECT thread_id, archived_at IS NOT NULL OR deleted_at IS NOT NULL, payload_json
FROM orchestration_v2_projection_threads
WHERE thread_id IN (` + ph + `)`
	rows, err := tx.QueryContext(ctx, qThreads, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		var gone bool
		var payload sql.NullString
		if err := rows.Scan(&id, &gone, &payload); err != nil {
			rows.Close()
			return err
		}
		p := parseThreadPayload(payload.String)
		states[id] = State{
			Settled: string(p.SettledOverride) == "settled" || gone,
			Parent:  string(p.Lineage.V.ParentThreadID),
			Model:   string(p.ModelSelection.V.Model),
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	// Single-pass aggregate over runs. MAX(newest_key) picks the newest non-cancelled, non-NULL-status
	// run ordered by (requested_at DESC, ordinal DESC) without materializing a temp B-tree sort.
	// Always executed even if no thread row matched, so schema drift on runs fails fast.
	qRuns := `SELECT
  thread_id,
  SUM(CASE WHEN status IN ('queued', 'running') THEN 1 ELSE 0 END),
  MAX(COALESCE(completed_at, requested_at)),
  MAX(CASE WHEN status <> 'cancelled' THEN
    (CASE WHEN requested_at IS NULL THEN '0' ELSE '1' || requested_at END) || char(0) ||
    (CASE WHEN ordinal IS NULL THEN '0' WHEN ordinal < 0 THEN '1' || printf('%020d', 9223372036854775807 + ordinal) ELSE '2' || printf('%020d', ordinal) END) || char(0) ||
    (CASE WHEN status IN ('queued', 'running') THEN '1' ELSE '0' END)
  END)
FROM orchestration_v2_projection_runs
WHERE thread_id IN (` + ph + `)
GROUP BY thread_id`
	rrows, err := tx.QueryContext(ctx, qRuns, args...)
	if err != nil {
		return err
	}
	defer rrows.Close()
	for rrows.Next() {
		var id string
		var running int
		var lastRunAt sql.NullString
		var newestPack sql.NullString
		if err := rrows.Scan(&id, &running, &lastRunAt, &newestPack); err != nil {
			return err
		}
		st, ok := states[id]
		if !ok {
			continue
		}
		newest := newestPack.Valid && strings.HasSuffix(newestPack.String, "\x001")
		st.Busy = running > 0
		st.Left = running > 0 && !newest
		if lastRunAt.Valid && lastRunAt.String != "" {
			at, err := time.Parse(time.RFC3339Nano, lastRunAt.String)
			if err != nil {
				delete(states, id)
				perErr[id] = fmt.Errorf("reading T3's database: a run's time %q: %w", lastRunAt.String, err)
				continue
			}
			st.LastRun = at
		}
		states[id] = st
	}
	return rrows.Err()
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(2*n - 1)
	b.WriteByte('?')
	for i := 1; i < n; i++ {
		b.WriteString(",?")
	}
	return b.String()
}

// Reader caches T3 thread states and titles in memory without holding any SQLite connection or
// file handle open between calls, so T3 database maintenance (BEGIN EXCLUSIVE / t3 doctor --fix)
// and Windows file resets/renames are never blocked.
//
// Between calls, Reader checks a lightweight file fingerprint of the database header (100 bytes),
// WAL header (32 bytes), and WAL-index header (-shm bytes 0..95). While the fingerprint matches,
// StatesOf and TitlesOf return cached results without opening SQLite. Whenever the database
// changes (or cannot be safely fingerprinted), Reader opens SQLite read-only, runs one batched
// query, and closes it before returning. Safe for concurrent use.
type Reader struct {
	mu      sync.Mutex
	closed  bool
	dbs     map[string]*cachedDB
	queries atomic.Int64 // number of table query batches executed (for tests)
}

type cachedVal[T any] struct {
	val      T
	notFound bool
}

type cachedDB struct {
	mu     sync.Mutex
	hasFP  bool
	fp     dbFingerprint
	states map[string]cachedVal[State]
	titles map[string]cachedVal[string]
}

// dbFingerprint captures the on-disk headers that SQLite updates on every committed write: the
// main database's 100-byte header (file change counter, page count, schema cookie) plus size and
// mtime, the -wal file's size/mtime/32-byte header, and the -shm WAL-index header (copy 1 == copy
// 2, containing iChange, mxFrame, nPage, aFrameCksum, and aSalt).
type dbFingerprint struct {
	size      int64
	modUnix   int64
	header    [100]byte
	hasWAL    bool
	walSize   int64
	walMod    int64
	walHeader [32]byte
	hasSHM    bool
	shmHeader [48]byte
}

// fpSettle is how old a non-SHM database file's mtime must be before its fingerprint is cached,
// preventing a same-tick write or WAL checkpoint that doesn't touch page 1 from colliding.
const fpSettle = 2 * time.Second

func readHead(path string, buf []byte) (os.FileInfo, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return fi, n, err
	}
	return fi, n, nil
}

// fingerprint reads SQLite's on-disk headers and closes every file before returning. It returns
// ok=false whenever the database cannot be safely fingerprinted (active rollback journal, WAL
// without initialized SHM, mid-commit SHM header mismatch, or unsettled non-SHM mtime), forcing a
// fresh SQLite read.
func fingerprint(path string, now time.Time) (dbFingerprint, bool) {
	var fp dbFingerprint
	fi, n, err := readHead(path, fp.header[:])
	if err != nil || fi.IsDir() || n < 100 || !bytes.HasPrefix(fp.header[:], []byte("SQLite format 3\x00")) {
		return dbFingerprint{}, false
	}
	fp.size = fi.Size()
	fp.modUnix = fi.ModTime().UnixNano()

	// Never trust a fingerprint while a hot rollback journal is present.
	if jfi, jerr := os.Stat(path + "-journal"); jerr == nil {
		if jfi.IsDir() || jfi.Size() > 0 {
			return dbFingerprint{}, false
		}
	} else if !os.IsNotExist(jerr) {
		return dbFingerprint{}, false
	}

	walFi, walN, walErr := readHead(path+"-wal", fp.walHeader[:])
	if walErr == nil {
		if walFi.IsDir() || (walFi.Size() > 0 && walN < 32) {
			return dbFingerprint{}, false
		}
		fp.hasWAL = true
		fp.walSize = walFi.Size()
		fp.walMod = walFi.ModTime().UnixNano()
	} else if !os.IsNotExist(walErr) {
		return dbFingerprint{}, false
	}

	var shmBuf [96]byte
	shmFi, shmN, shmErr := readHead(path+"-shm", shmBuf[:])
	if shmErr == nil {
		// Copy 1 (0..47) and Copy 2 (48..95) must match and isInit (byte 12) must be 1.
		if shmFi.IsDir() || shmN < 96 || shmBuf[12] != 1 || !bytes.Equal(shmBuf[:48], shmBuf[48:96]) {
			return dbFingerprint{}, false
		}
		fp.hasSHM = true
		copy(fp.shmHeader[:], shmBuf[:48])
	} else if !os.IsNotExist(shmErr) {
		return dbFingerprint{}, false
	}

	if fp.hasWAL && fp.walSize > 0 && !fp.hasSHM {
		return dbFingerprint{}, false
	}
	if !fp.hasSHM && now.Sub(fi.ModTime()) <= fpSettle {
		return dbFingerprint{}, false
	}
	return fp, true
}

// NewReader returns a Reader that batches T3 SQLite queries and caches results by on-disk
// fingerprint without keeping SQLite handles open between calls.
func NewReader() *Reader {
	return &Reader{dbs: map[string]*cachedDB{}}
}

// Close clears every cached database entry and marks the Reader closed.
func (r *Reader) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.closed = true
	r.dbs = nil
	r.mu.Unlock()
}

// Release clears every cached database entry while keeping the Reader usable for future calls.
func (r *Reader) Release() {
	if r == nil {
		return
	}
	r.mu.Lock()
	if !r.closed {
		r.dbs = map[string]*cachedDB{}
	} else {
		r.dbs = nil
	}
	r.mu.Unlock()
}

// Keep drops cached entries for any database path not resolved from active (cli, home) pairs,
// releasing memory for databases that no longer have tracked routes.
func (r *Reader) Keep(active [][2]string) {
	if r == nil {
		return
	}
	keep := make(map[string]bool, len(active))
	for _, ah := range active {
		if p, _, err := findDB(ah[0], ah[1]); err == nil {
			keep[p] = true
		}
	}
	r.mu.Lock()
	for p := range r.dbs {
		if !keep[p] {
			delete(r.dbs, p)
		}
	}
	r.mu.Unlock()
}

func (r *Reader) entry(path string) *cachedDB {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	c := r.dbs[path]
	if c == nil {
		c = &cachedDB{}
		r.dbs[path] = c
	}
	return c
}

func (c *cachedDB) resetLocked() {
	c.hasFP = false
	c.fp = dbFingerprint{}
	c.states = nil
	c.titles = nil
}

// readBatch implements the shared handle-free fingerprint cache + batched SQLite query path for
// StatesOf and TitlesOf. On a cache miss it opens SQLite read-only, runs one batched query, and
// closes SQLite before returning.
func readBatch[T any](
	r *Reader,
	ctx context.Context,
	cli, home string,
	threads []string,
	cache func(*cachedDB) map[string]cachedVal[T],
	query func(context.Context, *sql.DB, []string) (map[string]T, map[string]error, error),
) (out map[string]T, errs map[string]error) {
	out = make(map[string]T, len(threads))
	errs = map[string]error{}
	if len(threads) == 0 {
		return out, errs
	}
	seen := make(map[string]bool, len(threads))
	var valid []string
	for _, id := range threads {
		if id == "" {
			errs[""] = errors.New("no thread to look up")
			continue
		}
		if !seen[id] {
			seen[id] = true
			valid = append(valid, id)
		}
	}
	if len(valid) == 0 {
		return out, errs
	}
	failAll := func(err error) (map[string]T, map[string]error) {
		for _, id := range valid {
			errs[id] = err
		}
		return out, errs
	}
	path, _, err := findDB(cli, home)
	if err != nil {
		return failAll(err)
	}
	runQuery := func(ids []string) (map[string]T, map[string]error, error) {
		tctx, cancel := context.WithTimeout(ctx, Total)
		defer cancel()
		db, err := OpenReadOnly(path)
		if err != nil {
			return nil, nil, err
		}
		defer db.Close()
		if r != nil {
			r.queries.Add(1)
		}
		return query(tctx, db, ids)
	}

	c := r.entry(path)
	if c == nil {
		got, perErr, err := runQuery(valid)
		if err != nil {
			return failAll(err)
		}
		for id, v := range got {
			out[id] = v
		}
		for id, e := range perErr {
			errs[id] = e
		}
		return out, errs
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	// Capture the on-disk fingerprint BEFORE querying SQLite so a concurrent write during the
	// query can never be stored under a newer fingerprint and served stale later.
	fp, fpOK := fingerprint(path, time.Now())
	if !fpOK || !c.hasFP || c.fp != fp {
		c.resetLocked()
		if fpOK {
			c.hasFP = true
			c.fp = fp
			c.states = map[string]cachedVal[State]{}
			c.titles = map[string]cachedVal[string]{}
		}
	}

	var m map[string]cachedVal[T]
	var miss []string
	if c.hasFP {
		m = cache(c)
		for _, id := range valid {
			if e, ok := m[id]; ok {
				if e.notFound {
					errs[id] = ErrNotFound
				} else {
					out[id] = e.val
				}
			} else {
				miss = append(miss, id)
			}
		}
		if len(miss) == 0 {
			return out, errs
		}
	} else {
		miss = valid
	}

	got, perErr, err := runQuery(miss)
	if err != nil {
		c.resetLocked()
		for _, id := range miss {
			errs[id] = err
		}
		return out, errs
	}
	for id, v := range got {
		out[id] = v
		if m != nil {
			m[id] = cachedVal[T]{val: v}
		}
	}
	for id, e := range perErr {
		errs[id] = e
		if m != nil && errors.Is(e, ErrNotFound) {
			m[id] = cachedVal[T]{notFound: true}
		}
	}
	return out, errs
}

// StatesOf reads the State of each thread ID in threads from T3's database, returning cached
// results when the database fingerprint is unchanged and batching any uncached threads into one
// open/query/close pass. A database-level failure sets every uncached thread's entry in errs;
// per-thread errors (ErrNotFound or an unparseable run time) are set only for that thread.
func (r *Reader) StatesOf(ctx context.Context, cli, home string, threads []string) (map[string]State, map[string]error) {
	return readBatch(r, ctx, cli, home, threads, func(c *cachedDB) map[string]cachedVal[State] { return c.states }, queryStates)
}

// StateOf reads one T3 thread's State using the Reader's handle-free fingerprint cache.
func (r *Reader) StateOf(ctx context.Context, cli, home, thread string) (State, error) {
	if thread == "" {
		return State{}, errors.New("no thread to look up")
	}
	states, errs := r.StatesOf(ctx, cli, home, []string{thread})
	if err := errs[thread]; err != nil {
		return State{}, err
	}
	st, ok := states[thread]
	if !ok {
		return State{}, ErrNotFound
	}
	return st, nil
}

// TitlesOf reads the title of each thread ID in threads from T3's database, returning cached
// results when the database fingerprint is unchanged and batching any uncached threads into one
// open/query/close pass.
func (r *Reader) TitlesOf(ctx context.Context, cli, home string, threads []string) (map[string]string, map[string]error) {
	return readBatch(r, ctx, cli, home, threads, func(c *cachedDB) map[string]cachedVal[string] { return c.titles }, queryTitles)
}

// TitleOf reads a T3 thread's title using the Reader's handle-free fingerprint cache.
func (r *Reader) TitleOf(ctx context.Context, cli, home, thread string) (string, error) {
	if thread == "" {
		return "", errors.New("no thread to look up")
	}
	titles, errs := r.TitlesOf(ctx, cli, home, []string{thread})
	if err := errs[thread]; err != nil {
		return "", err
	}
	title, ok := titles[thread]
	if !ok {
		return "", ErrNotFound
	}
	return title, nil
}

// ThreadOf finds the T3 thread whose provider session is native (one-shot open/query/close).
func (r *Reader) ThreadOf(ctx context.Context, cli, home, native string) (string, error) {
	if r != nil {
		r.queries.Add(1)
	}
	return ThreadOf(ctx, cli, home, native)
}

func findDB(cli, home string) (string, os.FileInfo, error) {
	for _, h := range t3.Homes(cli, home) {
		p := t3.StateDB(h)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p, fi, nil
		}
	}
	return "", nil, errors.New("T3's state database isn't there")
}

// OpenReadOnly opens a SQLite database to read only, waiting at most Busy on a lock: for T3's
// database, and for other agents' state that Murmur reads the same way (package title). It opens in
// SQLite's read-only mode, never immutable, caps SQLite's page cache to 128 KB so large databases
// don't bloat per-daemon memory, and refuses writes. The caller closes it and bounds its queries
// with a context.
func OpenReadOnly(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// dsn is the URI that opens path read-only, waiting at most Busy on a lock. The path is escaped
// so that a space, a % or a ? in it is read as part of the path.
func dsn(path string) string {
	u := fileURL(path)
	q := url.Values{}
	q.Set("mode", "ro")
	q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", Busy.Milliseconds()))
	q.Add("_pragma", "query_only(1)")
	q.Add("_pragma", "cache_size(-128)")
	u.RawQuery = q.Encode()
	return u.String()
}

// fileURL is the file: URI of path. Left as a plain name, a path with a ? in it would be cut there
// by the driver, which reads what follows as the query.
func fileURL(path string) url.URL {
	slashed := filepath.ToSlash(path)
	if len(slashed) > 1 && slashed[1] == ':' {
		slashed = "/" + slashed // a Windows drive letter: file:///C:/...
	}
	return url.URL{Scheme: "file", Path: slashed}
}
