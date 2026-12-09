package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"testing"

	"github.com/a-Fig/murmur/internal/web"
)

// allReposRecord turns files on, in its second and third writes.
const allReposRecord = `{"id":"x","seq":3,"settings":{"busy":"whole","sendFiles":true,"receiveFiles":true},"set":{"busy":1,"sendFiles":2,"receiveFiles":3}}`

// A settings.json that can't be read at the start, as one another program holds open for a moment
// on Windows, is left as it is, with files off. Once it can be read, its choices stand.
func TestAllReposAfterAFailedReadOfSettings(t *testing.T) {
	t.Parallel()
	d := tagsDaemon(t)
	d.opt.Clones = t.TempDir()
	const own = `{"wake":{"when":"never"},"busy":"subject","allID":"x","allSeq":3}`
	if err := os.WriteFile(d.settingsPath(), []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.allReposPath(), []byte(allReposRecord), 0o600); err != nil {
		t.Fatal(err)
	}
	asOwn := func(when string) {
		t.Helper()
		if err := d.takeAllRepos(); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if d.settings.SendFiles || d.settings.ReceiveFiles || d.pageSend.Load() || d.agentSend.Load() {
			t.Errorf("%s, files are on: %+v", when, d.settings)
		}
		if b, err := os.ReadFile(d.settingsPath()); err != nil || string(b) != own {
			t.Errorf("%s, settings.json is %q (%v), want it as it was", when, b, err)
		}
	}
	d.useSettings(nil, errors.New("another program has it open"))
	asOwn("after a failed read")
	asOwn("at the next look")
	if got, want := filesOf(d), (fileChoices{agentsSendOff: true, agentsReceiveOff: true}); got != want {
		t.Errorf("after a failed read: %+v, want %+v", got, want)
	}

	d.loadSettings()
	asOwn("once it can be read")
	if got, want := filesOf(d), (fileChoices{}); got != want {
		t.Errorf("once it can be read: %+v, want the file's own choices: %+v", got, want)
	}
	if d.settings.Wake.When != web.WakeNever {
		t.Errorf("once it can be read, the wake choice is %q, want its own", d.settings.Wake.When)
	}
}

// A save from the page before the record could be read replaces the file it couldn't use, and the
// record isn't taken over that save, in this daemon or the next.
func TestAllReposAfterASaveBeforeTheRecordIsRead(t *testing.T) {
	t.Parallel()
	for _, restart := range []bool{false, true} {
		d := tagsDaemon(t)
		d.opt.Clones = t.TempDir()
		if err := os.WriteFile(d.settingsPath(), []byte(`{"wake":{"when":"someday"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		// A folder where the record goes: reading it fails.
		if err := os.Mkdir(d.allReposPath(), 0o700); err != nil {
			t.Fatal(err)
		}
		d.loadSettings()
		if err := d.takeAllRepos(); err == nil {
			t.Fatal("reading a folder as the record gave no error")
		}
		if _, err := (pageSource{d}).SetSettings(t.Context(), web.Settings{Wake: web.Wake{When: web.WakeNever}}); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(d.allReposPath()); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(d.allReposPath(), []byte(allReposRecord), 0o600); err != nil {
			t.Fatal(err)
		}
		if restart {
			d.loadSettings()
		}
		if err := d.takeAllRepos(); err != nil {
			t.Fatal(err)
		}
		d.loadSettings() // and at the start after
		if err := d.takeAllRepos(); err != nil {
			t.Fatal(err)
		}
		if s := d.settings; s.SendFiles || s.ReceiveFiles || s.Wake.When != web.WakeNever || s.Busy != web.BusySubject {
			t.Errorf("restart %v: %+v, want the page's save to stand, with files off", restart, s)
		}

		// A later write is taken, alone.
		if _, err := web.SetAllRepos(d.allReposPath(), web.AllRepos{Wake: &web.Wake{When: web.WakeAlways}}); err != nil {
			t.Fatal(err)
		}
		if err := d.takeAllRepos(); err != nil {
			t.Fatal(err)
		}
		if s := d.settings; s.SendFiles || s.ReceiveFiles || s.Wake.When != web.WakeAlways || s.Busy != web.BusySubject || s.AllSeq != 4 {
			t.Errorf("restart %v, after a later write: %+v, want its wake choice alone", restart, s)
		}
	}
}

// fileChoices are a daemon's file switches as saved.
type fileChoices struct{ send, receive, agentsSendOff, agentsReceiveOff bool }

func filesOf(d *Daemon) fileChoices {
	s := d.settings
	return fileChoices{s.SendFiles, s.ReceiveFiles, s.AgentsSendOff, s.AgentsReceiveOff}
}

// checkFiles checks the switches saved and the live ones, which follow from them.
func checkFiles(t *testing.T, d *Daemon, when string, want fileChoices) {
	t.Helper()
	if got := filesOf(d); got != want {
		t.Errorf("%s, saved: %+v, want %+v", when, got, want)
	}
	type live struct{ pageSend, pageReceive, agentSend, agentReceive, agentsSendOff, agentsReceiveOff bool }
	got := live{d.pageSend.Load(), d.pageRecv.on.Load(), d.agentSend.Load(), d.agentRecv.on.Load(), d.agentsSendOff.Load(), d.agentsReceiveOff.Load()}
	if want := (live{want.send, want.receive, want.send && !want.agentsSendOff, want.receive && !want.agentsReceiveOff, want.agentsSendOff, want.agentsReceiveOff}); got != want {
		t.Errorf("%s, live: %+v, want %+v", when, got, want)
	}
}

// startedWith is a daemon just started on d's files: settings.json and the record.
func startedWith(t *testing.T, d *Daemon) *Daemon {
	t.Helper()
	next := tagsDaemon(t)
	next.dir, next.opt.Clones = d.dir, d.opt.Clones
	next.loadSettings()
	if err := next.takeAllRepos(); err != nil {
		t.Fatal(err)
	}
	return next
}

// saveFiles sets one file switch, on All repos or on the repo's own page.
func saveFiles(t *testing.T, d *Daemon, allRepos bool, name string, on bool) {
	t.Helper()
	if allRepos {
		var change web.AllRepos
		if err := json.Unmarshal(fmt.Appendf(nil, `{%q:%v}`, name, on), &change); err != nil {
			t.Fatal(err)
		}
		if _, err := web.SetAllRepos(d.allReposPath(), change); err != nil {
			t.Fatal(err)
		}
		if err := d.takeAllRepos(); err != nil {
			t.Fatal(err)
		}
		return
	}
	set := d.settings.view()
	if err := json.Unmarshal(fmt.Appendf(nil, `{%q:%v,"set":[],"filesSet":[%q]}`, name, on, name), &set); err != nil {
		t.Fatal(err)
	}
	if _, err := (pageSource{d}).SetSettings(t.Context(), set); err != nil {
		t.Fatal(err)
	}
}

const recordOfFiles = `{"id":"x","seq":4,"settings":{"sendFiles":true,"receiveFiles":true,"agentsSendOff":%[1]v,"agentsReceiveOff":%[1]v},` +
	`"set":{"sendFiles":1,"receiveFiles":2,"agentsSendOff":3,"agentsReceiveOff":4}}`

// After a settings.json the daemon can't use, Agents too is off each way, and a main switch turned
// on leaves it off, wherever it is turned on and whatever the record says. Turning Agents too on
// turns it on, even where the record has it on already (Opus's review of 6c98d6f0).
func TestAgentsTooStaysOffAfterASettingsFileTheDaemonCannotUse(t *testing.T) {
	t.Parallel()
	places := map[bool]string{true: "All repos", false: "the repo's page"}
	for recordName, record := range map[string]string{
		"no record":                "",
		"a record with agents off": fmt.Sprintf(recordOfFiles, true),
		"a record with agents on":  fmt.Sprintf(recordOfFiles, false),
	} {
		for _, side := range []struct {
			main, agentsOff string
			started, on     fileChoices
			agents          fileChoices
		}{
			{"sendFiles", "agentsSendOff", fileChoices{false, false, true, true}, fileChoices{true, false, true, true}, fileChoices{true, false, false, true}},
			{"receiveFiles", "agentsReceiveOff", fileChoices{false, false, true, true}, fileChoices{false, true, true, true}, fileChoices{false, true, true, false}},
		} {
			for _, mainAll := range []bool{true, false} {
				for _, agentsAll := range []bool{true, false} {
					name := fmt.Sprintf("%s, %s on from %s, then Agents too from %s", recordName, side.main, places[mainAll], places[agentsAll])
					t.Run(name, func(t *testing.T) {
						d := tagsDaemon(t)
						d.opt.Clones = t.TempDir()
						if err := os.WriteFile(d.settingsPath(), []byte(`{"wake":{"when":"someday"},"sendFiles":true,"receiveFiles":true}`), 0o600); err != nil {
							t.Fatal(err)
						}
						if record != "" {
							if err := os.WriteFile(d.allReposPath(), []byte(record), 0o600); err != nil {
								t.Fatal(err)
							}
						}
						d = startedWith(t, d)
						checkFiles(t, d, "at the start", side.started)

						saveFiles(t, d, mainAll, side.main, true)
						checkFiles(t, d, "with the main switch on", side.on)
						d = startedWith(t, d)
						checkFiles(t, d, "with the main switch on, after a restart", side.on)

						saveFiles(t, d, agentsAll, side.agentsOff, false)
						checkFiles(t, d, "with Agents too on", side.agents)
						d = startedWith(t, d)
						checkFiles(t, d, "with Agents too on, after a restart", side.agents)
					})
				}
			}
		}
	}
}

// With no settings.json, the defaults stand and the whole record is taken, and one the daemon can
// use stands as it is: Agents too goes with the main switch unless it is off there.
func TestFileSwitchesWithAMissingOrUsableSettingsFile(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, settings, record string
		want                   fileChoices
	}{
		{"missing, no record", "", "", fileChoices{}},
		{"missing, a record with the agents off", "", fmt.Sprintf(recordOfFiles, true), fileChoices{true, true, true, true}},
		{"missing, a record with the agents on", "", fmt.Sprintf(recordOfFiles, false), fileChoices{true, true, false, false}},
		{"usable, files off", `{"wake":{"when":"within"}}`, "", fileChoices{}},
		{"usable, the agents off", `{"sendFiles":true,"receiveFiles":true,"agentsSendOff":true,"agentsReceiveOff":true}`, "", fileChoices{true, true, true, true}},
		{"usable, the record taken", `{"sendFiles":true,"agentsReceiveOff":true,"allID":"x","allSeq":4}`, fmt.Sprintf(recordOfFiles, true), fileChoices{true, false, false, true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := tagsDaemon(t)
			d.opt.Clones = t.TempDir()
			for path, b := range map[string]string{d.settingsPath(): tc.settings, d.allReposPath(): tc.record} {
				if b == "" {
					continue
				}
				if err := os.WriteFile(path, []byte(b), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			d = startedWith(t, d)
			checkFiles(t, d, "at the start", tc.want)
			// Turning a main switch on leaves Agents too as it was.
			saveFiles(t, d, false, "sendFiles", true)
			saveFiles(t, d, true, "receiveFiles", true)
			want := tc.want
			want.send, want.receive = true, true
			checkFiles(t, d, "with both main switches on", want)
			checkFiles(t, startedWith(t, d), "with both main switches on, after a restart", want)
		})
	}
}

// A record the daemon can't use, read while it doesn't know which write it took, is noted as
// neither "no record" nor any write (#1349). If the same record becomes usable again, none of its
// writes is taken; if the page saves a new record over it, that one is taken whole.
func TestAllReposUnusableRecordWhileTheWriteTakenIsUnknown(t *testing.T) {
	t.Parallel()
	for _, unusable := range []string{
		allReposRecord[:len(allReposRecord)-1], // cut off
		`{"id":"x","seq":"3","settings":{"sendFiles":true},"set":{"sendFiles":2}}`,
		`null`,
	} {
		for _, saved := range []bool{false, true} {
			t.Run(fmt.Sprintf("%.20s, saved over %v", unusable, saved), func(t *testing.T) {
				d := tagsDaemon(t)
				d.opt.Clones = t.TempDir()
				if err := os.WriteFile(d.settingsPath(), []byte(`{"wake":{"when":"someday"}}`), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(d.allReposPath(), []byte(unusable), 0o600); err != nil {
					t.Fatal(err)
				}
				d.loadSettings()
				for range 2 {
					if err := d.takeAllRepos(); err != nil {
						t.Fatal(err)
					}
				}
				if d.settings.AllSeq != allUnknown || d.settings.AllOver == "" {
					t.Fatalf("with an unusable record: %+v, want the write unknown and the record noted", d.settings)
				}
				if saved {
					if _, err := web.SetAllRepos(d.allReposPath(), web.AllRepos{Wake: &web.Wake{When: web.WakeAlways}}); err != nil {
						t.Fatal(err)
					}
				} else if err := os.WriteFile(d.allReposPath(), []byte(allReposRecord), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := d.takeAllRepos(); err != nil {
					t.Fatal(err)
				}
				checkFiles(t, d, "after", fileChoices{agentsSendOff: true, agentsReceiveOff: true})
				if s := d.settings; saved && (s.Wake.When != web.WakeAlways || s.AllSeq != 1) || !saved && (s.Wake.When == web.WakeAlways || s.Busy != web.BusySubject || s.AllSeq != 3) {
					t.Errorf("after: %+v; want the new record's write taken, or the old record's noted and none taken", s)
				}
				if d = startedWith(t, d); saved && d.settings.Wake.When != web.WakeAlways || d.settings.SendFiles || d.settings.ReceiveFiles {
					t.Errorf("after a restart: %+v", d.settings)
				}
			})
		}
	}
}

// A write whose value this release can't read is taken once it can be, by a later read or an
// updated daemon, and the rest of the record isn't taken again (#1348). A choice made on the
// repo's own page since stands over it.
func TestAllReposWriteThatCouldNotBeReadIsTakenLater(t *testing.T) {
	t.Parallel()
	const record = `{"id":"x","seq":3,"settings":{"busy":"whole","wake":%s,"newer":"on"},"set":{"sendFiles":1,"busy":3,"wake":3,"newer":3}}`
	for _, changedHere := range []bool{false, true} {
		t.Run(fmt.Sprintf("changed here %v", changedHere), func(t *testing.T) {
			d := tagsDaemon(t)
			d.opt.Clones = t.TempDir()
			if err := os.WriteFile(d.settingsPath(), []byte(`{"wake":{"when":"within"},"busy":"subject","allID":"x","allSeq":2}`), 0o600); err != nil {
				t.Fatal(err)
			}
			// A wake a newer release brought, and a setting this one doesn't have.
			if err := os.WriteFile(d.allReposPath(), fmt.Appendf(nil, record, `{"when":"later"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			d = startedWith(t, d)
			if s := d.settings; s.Busy != web.BusyWhole || s.Wake.When != web.WakeWithin || s.AllSeq != 3 ||
				!maps.Equal(s.AllMissed, map[string]int64{"wake": 3, "newer": 3}) {
				t.Fatalf("at the start: %+v, want busy taken and the wake and newer writes missed", s)
			}
			if changedHere {
				if _, err := (pageSource{d}).SetSettings(t.Context(), web.Settings{Wake: web.Wake{When: web.WakeNever}, Busy: web.BusySubject, Set: []string{"wake", "busy"}}); err != nil {
					t.Fatal(err)
				}
			}
			d = startedWith(t, d) // still can't be read: nothing changes
			// The daemon updates, and can read the wake now.
			if err := os.WriteFile(d.allReposPath(), fmt.Appendf(nil, record, `{"when":"always"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			d = startedWith(t, d)
			s := d.settings
			if changedHere {
				if s.Wake.When != web.WakeNever || s.Busy != web.BusySubject || !maps.Equal(s.AllMissed, map[string]int64{"newer": 3}) {
					t.Errorf("after the update: %+v, want the repo's own choices to stand", s)
				}
				return
			}
			if s.Wake.When != web.WakeAlways || s.Busy != web.BusyWhole || s.SendFiles || s.AllSeq != 3 || !maps.Equal(s.AllMissed, map[string]int64{"newer": 3}) {
				t.Errorf("after the update: %+v, want the missed wake taken and nothing else", s)
			}
		})
	}
}

// A read of the record that comes to take it after a later one did, as the loop's can after the
// page's callback, is dropped, even while a write is missed: it would note the older write, and the
// later one, taken again, would undo what the repo's page chose since (Sol's review).
func TestAllReposOlderReadAfterALaterOneIsDropped(t *testing.T) {
	t.Parallel()
	d := tagsDaemon(t)
	d.opt.Clones = t.TempDir()
	if err := os.WriteFile(d.settingsPath(), []byte(`{"wake":{"when":"within"},"busy":"subject","allID":"x","allSeq":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.allReposPath(), []byte(`{"id":"x","seq":3,"settings":{"newer":"on"},"set":{"newer":3}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	d.loadSettings()
	older, err := web.ReadAllRepos(d.allReposPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.allReposPath(), []byte(`{"id":"x","seq":4,"settings":{"newer":"on","sendFiles":true},"set":{"newer":3,"sendFiles":4}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := d.takeAllRepos(); err != nil {
		t.Fatal(err)
	}
	if s := d.settings; !s.SendFiles || s.AllSeq != 4 || !maps.Equal(s.AllMissed, map[string]int64{"newer": 3}) {
		t.Fatalf("after the later write: %+v", s)
	}
	saveFiles(t, d, false, "sendFiles", false)
	if err := d.takeAllReposRecord(older); err != nil {
		t.Fatal(err)
	}
	if err := d.takeAllRepos(); err != nil {
		t.Fatal(err)
	}
	if s := d.settings; s.SendFiles || s.AllSeq != 4 {
		t.Errorf("after an older read and the next look: %+v, want sending off as the page left it", s)
	}
}
