package web

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/a-Fig/murmur/internal/proc"
)

// Settings for all repos (#816, Tyler, 2026-11-16: "changes on that page make everything comply").
// Each clone's daemon keeps its own settings, so a choice made on the page's All repos tab is written
// to one record for the machine, in the clones directory beside the clones' own records, and every
// daemon that reads a newer write than it has taken copies what that write set into its own
// settings. A clone that joins later takes everything the record holds when its daemon first runs,
// the file switches included (Tyler, 2026-11-28).
// A repo's own page can still change a setting afterwards, for that repo alone, and it stays so
// until the next All repos change of that setting.
//
// Only what is about the person's own sessions and files goes here: the wake and busy defaults and
// the file switches. A session's own choices are its repo's, as the session is; availability is
// for one repo at a time; the account, nick and color are what one mesh's teammates see.

// AllRepos are the settings someone set for every repo. A nil one was never set that way, and
// each repo keeps its own.
type AllRepos struct {
	Wake             *Wake   `json:"wake,omitempty"`
	Busy             *string `json:"busy,omitempty"`
	SendFiles        *bool   `json:"sendFiles,omitempty"`
	ReceiveFiles     *bool   `json:"receiveFiles,omitempty"`
	AgentsSendOff    *bool   `json:"agentsSendOff,omitempty"`
	AgentsReceiveOff *bool   `json:"agentsReceiveOff,omitempty"`
	AllowSubagents   *bool   `json:"allowSubagents,omitempty"`
}

// AllReposRecord is the file.
type AllReposRecord struct {
	// ID is made with the file, so a daemon that took writes of a file since deleted takes a new
	// file's from its first: their count starts again.
	ID string `json:"id"`
	// Seq counts the writes. A file's time can't tell one write from the next on a file system
	// that keeps it to the second.
	Seq      int64    `json:"seq"`
	Settings AllRepos `json:"settings"`
	// Set is the write that last set each setting, by its JSON name.
	Set map[string]int64 `json:"set,omitempty"`
	// Replaced is the Unusable of the file this record was first saved over, if that file was
	// there but couldn't be used. A daemon that saw that file, and didn't know which write it had
	// last taken, takes this record's writes as new (#1349).
	Replaced string `json:"replaced,omitempty"`
	// Unusable is set, and nothing else is, when ReadAllRepos found a file it couldn't use: a
	// digest of the file, which tells that file from a new record saved over it. Never written.
	Unusable string `json:"-"`
}

// check refuses a value the repo's page wouldn't save.
func (a AllRepos) check() error {
	if a.Wake != nil && !a.Wake.valid() {
		return errors.New("wake: when must be always, within or never, and minutes 0 to 1440, given only with within")
	}
	if a.Busy != nil && !validBusy(*a.Busy) {
		return errors.New("busy: must be subject or whole")
	}
	return nil
}

// allField is one of AllRepos's settings: its JSON name, whether it is set, and a way to copy it.
type allField struct {
	name  string
	has   bool
	apply func()
}

// fields are a's settings, copied into s by their apply.
func (a *AllRepos) fields(s *Settings) []allField {
	return []allField{
		{"wake", a.Wake != nil, func() { s.Wake = *a.Wake }},
		{"busy", a.Busy != nil, func() { s.Busy = *a.Busy }},
		{"sendFiles", a.SendFiles != nil, func() { s.SendFiles = *a.SendFiles }},
		{"receiveFiles", a.ReceiveFiles != nil, func() { s.ReceiveFiles = *a.ReceiveFiles }},
		{"agentsSendOff", a.AgentsSendOff != nil, func() { s.AgentsSendOff = *a.AgentsSendOff }},
		{"agentsReceiveOff", a.AgentsReceiveOff != nil, func() { s.AgentsReceiveOff = *a.AgentsReceiveOff }},
		{"allowSubagents", a.AllowSubagents != nil, func() { s.AllowSubagents = *a.AllowSubagents }},
	}
}

// Since copies into s what the record set after write seq of the record id (every setting it holds
// when id is another file's), and says whether it copied anything. FilesSet names the file
// switches it copied, as a save from the page does, so the daemon takes those and no others; Set is
// left nil, so it takes the wake and busy choices as they are in s.
func (r AllReposRecord) Since(s *Settings, id string, seq int64) bool {
	took, _ := r.SinceMissed(s, id, seq, nil)
	return took
}

// SinceMissed is Since, and also copies each setting named in missed whose write in the record is
// still the one missed names. It returns, by JSON name, the writes since seq, and those in missed,
// whose value this release can't read: a newer release's setting, or a value it added (#1348). A
// later read, by this release or by one updated since, takes them from that list once it can read
// them, and nothing else again: what the person chose for this repo since then stands.
func (r AllReposRecord) SinceMissed(s *Settings, id string, seq int64, missed map[string]int64) (bool, map[string]int64) {
	if r.ID != id {
		seq, missed = 0, nil
	}
	s.FilesSet, s.Set = nil, nil
	any := false
	var left map[string]int64
	miss := func(name string, at int64) {
		if left == nil {
			left = map[string]int64{}
		}
		left[name] = at
	}
	known := map[string]bool{}
	for _, f := range r.Settings.fields(s) {
		known[f.name] = true
		at, ok := r.Set[f.name]
		if !ok || at <= seq && missed[f.name] != at {
			continue
		}
		if !f.has {
			miss(f.name, at)
			continue
		}
		f.apply()
		any = true
		if f.name != "wake" && f.name != "busy" {
			s.FilesSet = append(s.FilesSet, f.name)
		}
	}
	for name, at := range r.Set {
		if !known[name] && (at > seq || missed[name] == at) {
			miss(name, at)
		}
	}
	return any, left
}

// ReadAllRepos reads the record at path; one that isn't there is empty, and one that isn't a record
// this release can use has only Unusable. A release from before Replaced and Unusable (v0.5.7 and
// earlier) reads an unusable file as no record, and drops Replaced when it saves: a daemon that saw
// the unusable file then notes the record saved over it instead of taking it, and that write waits
// until it is picked again (Sol's review). A setting in it that this release can't read counts as
// having no value (readable), and the rest are read.
func ReadAllRepos(path string) (AllReposRecord, error) {
	var b []byte
	err := retryShared(func() (err error) {
		b, err = os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			b = nil
			return nil
		}
		return err
	})
	if err != nil || b == nil {
		return AllReposRecord{}, err
	}
	var file struct {
		AllReposRecord
		Settings map[string]json.RawMessage `json:"settings"` // in place of the record's own
	}
	unusable := AllReposRecord{Unusable: digest(b)} // sets nothing
	if json.Unmarshal(b, &file) != nil {
		return unusable, nil // a file in a shape this doesn't know
	}
	r := file.AllReposRecord
	r.Settings = readable(file.Settings)
	if !r.whole() || r.ID == "" {
		return unusable, nil // a record that is there was saved with an ID: null or {} isn't one
	}
	return r, nil
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// readable is the settings in raw, by their JSON names, that this release can read. Each is decoded
// on its own, as strictly as a save from the page: one whose name, type or value a newer release
// brought is left out, and costs no other. So is a wake with a field this release doesn't know,
// as taking the rest of it could mean something else.
func readable(raw map[string]json.RawMessage) AllRepos {
	var all AllRepos
	for name, value := range raw {
		b, err := json.Marshal(map[string]json.RawMessage{name: value})
		if err != nil {
			continue
		}
		var one AllRepos
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if dec.Decode(&one) == nil && one.check() == nil {
			merge(&all, one)
		}
	}
	return all
}

// whole says the record has an ID once it has been written, each setting it holds has the write
// that set it, and every write it names is from 1 to its count. A write numbered past the count
// would be taken again with every later write, and without a write, or an ID, a setting would show
// as set on the tab while no repo takes it.
//
// Set may name more than the record holds. A newer release's setting, or a value it added to one,
// is something this daemon can't read, and refusing the record for it would take no change here
// and start a new record at the next save, losing every other setting. That save keeps the name in
// Set but not the value, so a name this daemon knows may have no value either.
func (r AllReposRecord) whole() bool {
	if r.Seq > 0 && r.ID == "" {
		return false
	}
	for _, seq := range r.Set {
		if seq < 1 || seq > r.Seq {
			return false
		}
	}
	var none Settings
	for _, f := range r.Settings.fields(&none) {
		if _, ok := r.Set[f.name]; f.has && !ok {
			return false
		}
	}
	return true
}

// takeLock is proc.Lock. A variable, for the test.
var takeLock = proc.Lock

// SetAllRepos sets every setting change has, for all repos, and returns the record as written.
// Reading the record and writing it back is one step across the machine's daemons.
func SetAllRepos(path string, change AllRepos) (AllReposRecord, error) {
	if err := change.check(); err != nil {
		return AllReposRecord{}, err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return AllReposRecord{}, err
	}
	// `mur uninstall` deletes the lock's file while it holds the lock (join/uninstall.go), and this
	// may have had it open: a lock on a file that has gone isn't one, as another daemon could hold
	// the lock on a new file and lose this save or its own (#1347). The folder isn't made again for
	// the retries, so a save fails if an uninstall takes it away meanwhile. One that a daemon still
	// shutting down starts after that does put it back.
	var lock *proc.Held
	if err := retryShared(func() error {
		l, err := takeLock(path + ".lock")
		if err != nil {
			return err
		}
		if err := l.StillAt(path + ".lock"); err != nil {
			l.Close()
			return err
		}
		lock = l
		return nil
	}); err != nil {
		return AllReposRecord{}, err
	}
	defer lock.Close()
	r, err := ReadAllRepos(path)
	if err != nil {
		return AllReposRecord{}, err
	}
	if r.ID == "" {
		b := make([]byte, 8)
		rand.Read(b)
		r = AllReposRecord{ID: hex.EncodeToString(b), Replaced: r.Unusable}
	}
	if r.Set == nil {
		r.Set = map[string]int64{}
	}
	r.Seq++
	var none Settings
	for _, f := range change.fields(&none) {
		if f.has {
			r.Set[f.name] = r.Seq
		}
	}
	merge(&r.Settings, change)
	b, err := json.Marshal(r)
	if err != nil {
		return AllReposRecord{}, err
	}
	f, err := os.CreateTemp(dir, ".all-repos-*")
	if err != nil {
		return AllReposRecord{}, err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = retryShared(func() error { return os.Rename(f.Name(), path) })
	}
	if err != nil {
		return AllReposRecord{}, err
	}
	return r, nil
}

func merge(into *AllRepos, change AllRepos) {
	if change.Wake != nil {
		into.Wake = change.Wake
	}
	if change.Busy != nil {
		into.Busy = change.Busy
	}
	if change.SendFiles != nil {
		into.SendFiles = change.SendFiles
	}
	if change.ReceiveFiles != nil {
		into.ReceiveFiles = change.ReceiveFiles
	}
	if change.AgentsSendOff != nil {
		into.AgentsSendOff = change.AgentsSendOff
	}
	if change.AgentsReceiveOff != nil {
		into.AgentsReceiveOff = change.AgentsReceiveOff
	}
	if change.AllowSubagents != nil {
		into.AllowSubagents = change.AllowSubagents
	}
}

// retryShared gives another daemon time to release the lock and, on Windows, to finish reading the
// file: every daemon reads it every few seconds, and Windows refuses to rename over a file that
// any process has open.
func retryShared(op func() error) error {
	deadline := time.Now().Add(2 * time.Second)
	for {
		err := op()
		if err == nil || !time.Now().Before(deadline) || runtime.GOOS != "windows" && !errors.Is(err, proc.ErrLocked) {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// WithAllRepos lets the page set settings for all repos, in the record at path. changed is called
// after each write, so this clone's daemon takes it at once rather than at its next look.
func (s *Server) WithAllRepos(path string, changed func() error) *Server {
	s.allRepos, s.allReposChanged = path, changed
	return s
}

func (s *Server) getAllRepos(w http.ResponseWriter, r *http.Request) {
	if s.allRepos == "" {
		writeError(w, http.StatusNotFound, "settings for all repos aren't kept here")
		return
	}
	rec, err := ReadAllRepos(s.allRepos)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, rec.Settings)
}

func (s *Server) putAllRepos(w http.ResponseWriter, r *http.Request) {
	if s.allRepos == "" {
		writeError(w, http.StatusNotFound, "settings for all repos aren't kept here")
		return
	}
	var change AllRepos
	if err := readJSON(w, r, &change); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := change.check(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rec, err := SetAllRepos(s.allRepos, change)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "saving settings for all repos: "+err.Error())
		return
	}
	if s.allReposChanged != nil {
		if err := s.allReposChanged(); err != nil {
			writeError(w, http.StatusInternalServerError, "saved for all repos, but this repo didn't take it: "+err.Error())
			return
		}
	}
	writeJSON(w, rec.Settings)
}
