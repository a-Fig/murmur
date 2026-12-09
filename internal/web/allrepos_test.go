package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func startAllRepos(t *testing.T, path string, changed func() error) *harness {
	t.Helper()
	page := NewWithPRs(newFake(), testToken, noPRs)
	if path != "" {
		page.WithAllRepos(path, changed)
	}
	srv := httptest.NewServer(page)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	return &harness{t: t, srv: srv, port: u.Port()}
}

// The All repos tab's record (#816): each write sets only what it names, counts, and says which
// write set each setting, so a daemon takes what was set since the last write it took.
func TestAllReposRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clones", "all-repos.json")
	if r, err := ReadAllRepos(path); err != nil || r.ID != "" {
		t.Fatalf("no record: %+v %v, want an empty one", r, err)
	}
	never, whole, on := Wake{When: WakeNever}, BusyWhole, true
	first, err := SetAllRepos(path, AllRepos{Wake: &never, SendFiles: &on})
	if err != nil {
		t.Fatal(err)
	}
	second, err := SetAllRepos(path, AllRepos{Busy: &whole})
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID || second.Seq != first.Seq+1 || second.Settings.Wake == nil || *second.Settings.Busy != BusyWhole {
		t.Fatalf("the second write: %+v, want the first's settings kept and the busy choice added", second)
	}

	// A daemon that took the first write takes the busy choice alone.
	s := Settings{Wake: Wake{When: WakeAlways}, Busy: BusySubject}
	if !second.Since(&s, first.ID, first.Seq) || s.Busy != BusyWhole || s.Wake.When != WakeAlways || s.SendFiles || len(s.FilesSet) != 0 {
		t.Errorf("since the first write: %+v, want only busy set", s)
	}
	// One that took none, or another file's, takes them all, naming the file switch it sets.
	s = Settings{Wake: Wake{When: WakeAlways}}
	if !second.Since(&s, "another file", 9) || s.Wake.When != WakeNever || s.Busy != BusyWhole || !s.SendFiles || !slices.Equal(s.FilesSet, []string{"sendFiles"}) {
		t.Errorf("from another file: %+v, want everything set", s)
	}
	if second.Since(&s, second.ID, second.Seq) {
		t.Errorf("nothing is new since the last write, but Since copied something")
	}

	// A value the page wouldn't save is refused. In the file, it counts as no value.
	bad := Wake{When: WakeNever, Minutes: 3}
	if _, err := SetAllRepos(path, AllRepos{Wake: &bad}); err == nil {
		t.Errorf("a wake of never with minutes was saved")
	}
	if err := os.WriteFile(path, []byte(`{"id":"x","seq":3,"settings":{"busy":"loud"},"set":{"busy":3}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, err := ReadAllRepos(path); err != nil || r.ID != "x" || r.Seq != 3 || r.Settings != (AllRepos{}) {
		t.Errorf("a record with a busy choice the page wouldn't save: %+v %v, want it read with nothing set", r, err)
	}
	// A file in a shape this doesn't know sets nothing, and starts over at the next save. So does
	// one whose write numbers don't add up: a setting set at a write past the count would be
	// taken again with every later write, and one with no write, or in a record with no ID, would
	// show as set while no repo takes it.
	for _, rec := range []string{
		`{"id":"x","seq":1,"settings":{"receiveFiles":true},"set":{"receiveFiles":1}`,
		`{"id":"x","seq":1,"settings":["receiveFiles"],"set":{"receiveFiles":1}}`,
		`{"id":"x","seq":1,"settings":{"receiveFiles":true},"set":{"receiveFiles":1,"newer":999}}`,
		`{"id":"x","seq":1,"settings":{"receiveFiles":true},"set":{"receiveFiles":999}}`,
		`{"id":"x","seq":1,"settings":{"receiveFiles":true},"set":{"receiveFiles":0}}`,
		`{"id":"x","seq":1,"settings":{"receiveFiles":true}}`,
		`{"seq":1,"settings":{"receiveFiles":true},"set":{"receiveFiles":1}}`,
		`null`, `{}`, ``, // there, but never saved as a record (Sol's review)
	} {
		if err := os.WriteFile(path, []byte(rec), 0o600); err != nil {
			t.Fatal(err)
		}
		r, err := ReadAllRepos(path)
		if err != nil || r.ID != "" || r.Unusable == "" {
			t.Errorf("the record %s: %+v %v, want an unusable one", rec, r, err)
		}
		// The page's next save starts a record that says which file it replaced (#1349).
		on := true
		if saved, err := SetAllRepos(path, AllRepos{ReceiveFiles: &on}); err != nil || saved.ID == "" || saved.Seq != 1 || saved.Replaced != r.Unusable {
			t.Errorf("a save over the record %s: %+v %v, want a new record that names the one it replaced", rec, saved, err)
		}
		if again, err := ReadAllRepos(path); err != nil || again.Replaced != r.Unusable || again.Unusable != "" {
			t.Errorf("the record saved over %s, read: %+v %v", rec, again, err)
		}
	}
	if err := os.WriteFile(path, []byte(`{"id":"x","seq":2,"settings":{"busy":"whole"},"set":{"busy":2}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, err := ReadAllRepos(path); err != nil || r.ID != "x" {
		t.Errorf("a whole record: %+v %v", r, err)
	}
}

// A newer release's setting, in a record an older daemon reads and saves, costs none of the
// settings the older one knows: it takes them, and its save goes on with the same record. The save
// keeps the new setting's name and not its value, which the newer daemon reads as not set (Opus's
// review of fd0fc43b).
func TestAllReposRecordWithASettingThisReleaseDoesNotKnow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "all-repos.json")
	if err := os.WriteFile(path, []byte(`{"id":"x","seq":3,"settings":{"busy":"whole","receiveFiles":true,"newer":"on"},`+
		`"set":{"busy":1,"receiveFiles":2,"newer":3}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := ReadAllRepos(path)
	if err != nil || r.ID != "x" || r.Seq != 3 {
		t.Fatalf("the record: %+v %v, want it read", r, err)
	}
	var s Settings
	if !r.Since(&s, "", 0) || s.Busy != BusyWhole || !s.ReceiveFiles {
		t.Errorf("from the record: %+v, want busy whole and receiving on", s)
	}

	on := true
	if _, err := SetAllRepos(path, AllRepos{SendFiles: &on}); err != nil {
		t.Fatal(err)
	}
	r, err = ReadAllRepos(path)
	if err != nil || r.ID != "x" || r.Seq != 4 {
		t.Fatalf("after a save: %+v %v, want the same record at its fourth write", r, err)
	}
	a := r.Settings
	if a.Busy == nil || *a.Busy != BusyWhole || a.ReceiveFiles == nil || !*a.ReceiveFiles || a.SendFiles == nil || !*a.SendFiles {
		t.Errorf("after a save, the settings are %+v, want busy, receiving and sending", a)
	}
	if r.Set["busy"] != 1 || r.Set["receiveFiles"] != 2 || r.Set["newer"] != 3 || r.Set["sendFiles"] != 4 {
		t.Errorf("after a save, the writes are %v, want each setting's own kept and sendFiles at 4", r.Set)
	}

	// The daemon that knows a setting whose value was lost so reads the rest, and takes no value
	// for that one.
	if err := os.WriteFile(path, []byte(`{"id":"x","seq":2,"settings":{"receiveFiles":true},"set":{"busy":1,"receiveFiles":2}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s = Settings{Busy: BusyWhole}
	if r, err := ReadAllRepos(path); err != nil || r.ID != "x" || !r.Since(&s, "", 0) || s.Busy != BusyWhole || !s.ReceiveFiles {
		t.Errorf("a record that lost busy's value: %+v %v, taken as %+v; want receiving on and busy left alone", r, err, s)
	}
}

// So is a setting this release knows with something in it that it can't read, such as a choice a
// newer release added or a type it changed: that one counts as having no value, and the rest are
// taken and kept. The page's own saves are as strict as before (TestAllReposAPI).
func TestAllReposRecordWithAValueThisReleaseCannotRead(t *testing.T) {
	for _, c := range []struct{ name, setting, value string }{
		{"a busy choice it doesn't know", "busy", `"loud"`},
		{"a wake choice it doesn't know", "wake", `{"when":"sometimes"}`},
		{"a wake with a field it doesn't know", "wake", `{"when":"always","except":"nights"}`},
		{"a busy choice of another type", "busy", `{"show":"whole"}`},
		{"a wake of another type", "wake", `"never"`},
		{"a switch of another type", "sendFiles", `"images"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "all-repos.json")
			if err := os.WriteFile(path, []byte(`{"id":"x","seq":2,"settings":{"`+c.setting+`":`+c.value+`,"receiveFiles":true},`+
				`"set":{"`+c.setting+`":1,"receiveFiles":2}}`), 0o600); err != nil {
				t.Fatal(err)
			}
			// check says r is the record at write seq, and that a daemon takes the settings it can
			// read and leaves the other as its repo has it.
			check := func(when string, r AllReposRecord, seq int64, agentsOff bool) {
				t.Helper()
				if r.ID != "x" || r.Seq != seq || r.Set[c.setting] != 1 || r.Set["receiveFiles"] != 2 {
					t.Errorf("%s: %+v, want the same record at write %d", when, r, seq)
				}
				own := Settings{Wake: Wake{When: WakeWithin, Minutes: 7}, Busy: BusySubject}
				got := own
				if !r.Since(&got, "", 0) || !got.ReceiveFiles || got.AgentsSendOff != agentsOff {
					t.Errorf("%s: taken as %+v, want receiving on and agentsSendOff %v", when, got, agentsOff)
				}
				if got.Wake != own.Wake || got.Busy != own.Busy || got.SendFiles != own.SendFiles || slices.Contains(got.FilesSet, "sendFiles") {
					t.Errorf("%s: taken as %+v, want %s left as the repo has it", when, got, c.setting)
				}
			}
			r, err := ReadAllRepos(path)
			if err != nil {
				t.Fatal(err)
			}
			check("read", r, 2, false)

			off := true
			if _, err := SetAllRepos(path, AllRepos{AgentsSendOff: &off}); err != nil {
				t.Fatal(err)
			}
			if r, err = ReadAllRepos(path); err != nil {
				t.Fatal(err)
			}
			check("read after a save", r, 3, true)
			if r.Set["agentsSendOff"] != 3 {
				t.Errorf("after a save, the writes are %v, want agentsSendOff at 3", r.Set)
			}
		})
	}
}

func TestAllReposAPI(t *testing.T) {
	if resp := startAllRepos(t, "", nil).do("GET", "/api/settings/all", "", testToken, ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("a page without a record: %d, want 404, so it shows no All repos tab", resp.StatusCode)
	}
	path := filepath.Join(t.TempDir(), "all-repos.json")
	changed := 0
	h := startAllRepos(t, path, func() error { changed++; return nil })
	if got := decode[AllRepos](t, h.ok("GET", "/api/settings/all", "")); got != (AllRepos{}) {
		t.Errorf("before any change: %+v, want nothing set", got)
	}
	if resp := h.do("PUT", "/api/settings/all", "127.0.0.1:"+h.port, testToken, `{"busy":"loud"}`); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("a busy choice the page wouldn't save: %d, want 400", resp.StatusCode)
	}
	if resp := h.do("PUT", "/api/settings/all", "127.0.0.1:"+h.port, testToken, `{"mode":"dnd"}`); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("availability, which stays per repo: %d, want 400", resp.StatusCode)
	}
	// One bad value refuses the whole save, unlike one in the file: nothing is written.
	for _, body := range []string{
		`{"receiveFiles":true,"busy":"loud"}`, `{"receiveFiles":true,"sendFiles":"images"}`,
		`{"receiveFiles":true,"wake":{"when":"always","except":"nights"}}`, `{"receiveFiles":true,"newer":"on"}`,
	} {
		if resp := h.do("PUT", "/api/settings/all", "127.0.0.1:"+h.port, testToken, body); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("a save of %s: %d, want 400", body, resp.StatusCode)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) || changed != 0 {
		t.Errorf("after refused saves: the record's error is %v, and changed ran %d times; want no record and none", err, changed)
	}
	got := decode[AllRepos](t, h.ok("PUT", "/api/settings/all", `{"receiveFiles":true}`))
	if got.ReceiveFiles == nil || !*got.ReceiveFiles || got.Wake != nil || changed != 1 {
		t.Errorf("after a change: %+v, %d calls of changed; want receiving on, nothing else, one call", got, changed)
	}
	if r, _ := ReadAllRepos(path); r.Set["receiveFiles"] != r.Seq || r.Seq != 1 {
		t.Errorf("the record: %+v", r)
	}
	// allowSubagents saves, validates its type, and marks itself in FilesSet when applied (#1499).
	if resp := h.do("PUT", "/api/settings/all", "127.0.0.1:"+h.port, testToken, `{"allowSubagents":"yes"}`); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("allowSubagents of wrong type: %d, want 400", resp.StatusCode)
	}
	got = decode[AllRepos](t, h.ok("PUT", "/api/settings/all", `{"allowSubagents":true}`))
	if got.AllowSubagents == nil || !*got.AllowSubagents || changed != 2 {
		t.Errorf("after allowSubagents=true: %+v, changed=%d", got, changed)
	}
	r, err := ReadAllRepos(path)
	if err != nil {
		t.Fatal(err)
	}
	var applied Settings
	if !r.Since(&applied, r.ID, 1) || !applied.AllowSubagents || !slices.Equal(applied.FilesSet, []string{"allowSubagents"}) {
		t.Errorf("Since after allowSubagents: %+v", applied)
	}
}
