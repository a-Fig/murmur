package join

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/a-Fig/murmur/internal/brand"
)

// The edit adds the name to plugins.enabled in each form a person or Hermes writes, and keeps every
// other line; taking it out gives back what was there, but for an emptied block list.
func TestAddYAMLPluginKeepsTheFile(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"empty file", "", "plugins:\n  enabled:\n    - murmur\n"},
		{"no plugins", "# mine\nmodel:\n  default: x  # keep\n", "# mine\nmodel:\n  default: x  # keep\n\nplugins:\n  enabled:\n    - murmur\n"},
		{"block list", "plugins:\n  enabled:\n    - disk-cleanup  # yes\n  disabled: []\nmemory: {}\n",
			"plugins:\n  enabled:\n    - disk-cleanup  # yes\n    - murmur\n  disabled: []\nmemory: {}\n"},
		{"items at the key's indent", "plugins:\n  enabled:\n  - a\n  - 'b'\nx: 1\n", "plugins:\n  enabled:\n  - a\n  - 'b'\n  - murmur\nx: 1\n"},
		{"flow list", "plugins:\n  enabled: [a, \"b\"]  # two\n", "plugins:\n  enabled: [a, \"b\", murmur] # two\n"},
		// Quoted items stay quoted: unquoted, "on" would read as true, and "x #y" would end the line.
		{"quoted flow items", "plugins:\n  enabled: [\"on\", '1.0', \"x #y\"]\n", "plugins:\n  enabled: [\"on\", '1.0', \"x #y\", murmur]\n"},
		{"null plugins", "plugins: ~  # none\n", "plugins: # none\n  enabled:\n    - murmur\n"},
		{"null plugins spelled out", "plugins: null\nz: 1\n", "plugins:\n  enabled:\n    - murmur\nz: 1\n"},
		{"byte-order mark", bom + "plugins:\n  enabled: []\n", bom + "plugins:\n  enabled: [murmur]\n"},
		{"empty flow list", "plugins:\n  enabled: []\n", "plugins:\n  enabled: [murmur]\n"},
		{"null list", "plugins:\n  enabled:\n  disabled:\n    - x\n", "plugins:\n  enabled:\n    - murmur\n  disabled:\n    - x\n"},
		{"no enabled", "plugins:\n    disabled: [x]\n", "plugins:\n    enabled:\n      - murmur\n    disabled: [x]\n"},
		{"empty plugins", "plugins: {}  # none\nz: 2\n", "plugins: # none\n  enabled:\n    - murmur\nz: 2\n"},
		{"crlf", "plugins:\r\n  enabled:\r\n    - a\r\n", "plugins:\r\n  enabled:\r\n    - a\r\n    - murmur\r\n"},
		{"there already", "plugins:\n  enabled:\n    - murmur\n", "plugins:\n  enabled:\n    - murmur\n"},
		{"a nested enabled isn't it", "other:\n  enabled:\n    - a\n", "other:\n  enabled:\n    - a\n\nplugins:\n  enabled:\n    - murmur\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, changed, err := addYAMLPlugin(c.in, "murmur")
			if err != nil || got != c.want || changed != (c.in != c.want) {
				t.Fatalf("got %q changed=%v err=%v, want %q", got, changed, err, c.want)
			}
			on, err := yamlListHas(got, "enabled", "murmur")
			if err != nil || !on {
				t.Errorf("not read back: %v %v", on, err)
			}
			back, changed, err := removeYAMLPlugin(got, "murmur")
			if err != nil || !changed {
				t.Fatalf("remove: changed=%v err=%v", changed, err)
			}
			if on, _ := yamlListHas(back, "enabled", "murmur"); on {
				t.Errorf("still on after removal: %q", back)
			}
		})
	}
}

// Taking the name out leaves the rest of the list, and an emptied list as [].
func TestRemoveYAMLPlugin(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"plugins:\n  enabled:\n    - a\n    - murmur # x\n    - b\n", "plugins:\n  enabled:\n    - a\n    - b\n"},
		{"plugins:\n  enabled:  # on\n    - murmur\n", "plugins:\n  enabled: [] # on\n"},
		{"plugins:\n  enabled: [a, murmur]\n", "plugins:\n  enabled: [a]\n"},
		{"plugins:\n  enabled: [a]\n", "plugins:\n  enabled: [a]\n"},
		{"x: 1\n", "x: 1\n"},
	} {
		got, _, err := removeYAMLPlugin(c.in, "murmur")
		if err != nil || got != c.want {
			t.Errorf("%q: got %q err=%v, want %q", c.in, got, err, c.want)
		}
	}
}

// A form the edit can't be sure of is refused, never guessed at: above all, one where adding the
// key could give the mapping the key twice.
func TestAddYAMLPluginRefusesFormsItCantRead(t *testing.T) {
	for name, in := range map[string]string{
		"quoted key":          "\"plugins\":\n  enabled: []\n",
		"quoted child":        "plugins:\n  \"enabled\": []\n",
		"flow mapping":        "plugins: {enabled: [a]}\n",
		"flow mapping below":  "plugins:\n  {enabled: [a]}\n",
		"no space":            "plugins:\n  enabled:[a]\n",
		"multi-line flow":     "plugins:\n  enabled: [a,\n    b]\n",
		"anchor":              "plugins:\n  enabled: &on\n    - a\n",
		"alias":               "plugins:\n  enabled: *on\n",
		"mapping item":        "plugins:\n  enabled:\n    - name: a\n",
		"tab":                 "plugins:\n\tenabled: []\n",
		"second document":     "a: 1\n---\nplugins: {}\n",
		"scalar":              "plugins:\n  enabled: murmur\n",
		"plugins twice":       "plugins:\n  enabled: []\nx: 1\nplugins:\n  enabled: [a]\n",
		"plugins scalar":      "plugins: off\n",
		"whole file is JSON":  "{\"plugins\": {}}\n",
		"item with odd chars": "plugins:\n  enabled:\n    - \"a\\\"b\"\n",
		// #1363: a list isn't the mapping Hermes documents, and an enabled beside its items isn't YAML.
		"plugins a list":                 "model: x\nplugins:\n  - foo\n  - bar\nother: 1\n",
		"plugins a list at its indent":   "model: x\nplugins:\n- foo\n- bar\nother: 1\n",
		"plugins a list after a comment": "plugins:\n  # mine\n  -\n    foo\n",
		// findKey ends the block at a bare - in column 0, so these items come after it.
		"a bare dash at its indent":          "model: x\nplugins:\n-\n  name: foo\n  path: /x\nother: 1\n",
		"a bare dash, then a value":          "plugins:\n-\n  foo\n",
		"a bare dash after a blank, in CRLF": "plugins:\r\n\r\n# mine\r\n-\r\n  foo\r\n",
		// #1404: the same one level down, where enabled's first item is a bare - at its own indent.
		"enabled's bare dash at its indent":   "plugins:\n  enabled:\n  -\nother: 1\n",
		"enabled's bare dash, then a value":   "plugins:\n  enabled:\n  -\n    foo\n",
		"enabled's bare dash after a comment": "plugins:\n  enabled:\n  # mine\n\n  -\n",
	} {
		t.Run(name, func(t *testing.T) {
			got, changed, err := addYAMLPlugin(in, "murmur")
			if !errors.Is(err, errYAMLForm) || changed || got != in {
				t.Errorf("got %q changed=%v err=%v", got, changed, err)
			}
		})
	}
}

// Hermes' home: HERMES_HOME, else %LOCALAPPDATA%\hermes on Windows and ~/.hermes elsewhere, with
// the suffix.
func TestHermesHome(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	home := t.TempDir()
	for _, c := range []struct {
		vars    map[string]string
		windows bool
		want    string
	}{
		{map[string]string{"HERMES_HOME": filepath.Join(home, "x")}, true, filepath.Join(home, "x")},
		{map[string]string{"HERMES_HOME": "~/h"}, false, filepath.Join(home, "h")},
		{map[string]string{"LOCALAPPDATA": filepath.Join("l", "a")}, true, filepath.Join("l", "a", "hermes")},
		{nil, true, filepath.Join(home, "AppData", "Local", "hermes")},
		{nil, false, filepath.Join(home, ".hermes")},
		{map[string]string{"HERMES_DATA_DIR_SUFFIX": "-dev"}, false, filepath.Join(home, ".hermes-dev")},
	} {
		if got := hermesHomeFor(env(c.vars), home, c.windows); got != c.want {
			t.Errorf("%v windows=%v: %q, want %q", c.vars, c.windows, got, c.want)
		}
	}
}

// hermesSandbox is a sandbox with Hermes set up: its home, with a config.yaml, and a profile.
func hermesSandbox(t *testing.T) *sandbox {
	t.Helper()
	sb := newSandbox(t, false)
	withAgents(sb)
	write(t, filepath.Join(sb.HermesHome, "config.yaml"), "# my settings\nmodel:\n  default: stub\nplugins:\n  enabled:\n    - disk-cleanup\n")
	write(t, filepath.Join(sb.HermesHome, "profiles", "work", "SOUL.md"), "work\n")
	// Not a profile: Hermes counts only a folder with one of its files.
	if err := os.MkdirAll(filepath.Join(sb.HermesHome, "profiles", "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	return sb
}

// Join writes the plugin and turns it on in the home and in each profile, keeping the user's
// settings; a second join changes nothing; uninstall takes it all out again.
func TestHermesJoinAndUninstall(t *testing.T) {
	sb := hermesSandbox(t)
	byAgent, _ := sb.homes()
	hs := byAgent[agentIndex("hermes")]
	if len(hs) != 2 || hs[1].Dir != filepath.Join(sb.HermesHome, "profiles", "work") {
		t.Fatalf("homes %+v, want the home and the work profile", hs)
	}
	cfg := filepath.Join(sb.HermesHome, "config.yaml")
	before := read(t, cfg)
	for _, h := range hs {
		did, fresh, err := sb.registerHermesAt(h)
		if err != nil || !fresh || len(did) != 3 {
			t.Fatalf("%s: did=%q fresh=%v err=%v", h.Label, did, fresh, err)
		}
		init := read(t, filepath.Join(hermesPluginDir(h.Dir), "__init__.py"))
		if !strings.HasPrefix(init, hermesMarker) || !strings.Contains(init, `"tool", "--agent", "hermes"`) {
			t.Errorf("%s: the plugin is\n%s", h.Label, init)
		}
		if !strings.Contains(read(t, filepath.Join(hermesPluginDir(h.Dir), "plugin.yaml")), "name: "+brand.MCPServer) {
			t.Errorf("%s: plugin.yaml", h.Label)
		}
		if dir := skillsDir(agents[agentIndex("hermes")], h); dir != filepath.Join(h.Dir, "skills") {
			t.Errorf("%s: skills in %q", h.Label, dir)
		}
	}
	grant := "  entries:\n    murmur:\n      allow_gateway_injection: true\n"
	if got := read(t, cfg); got != "# my settings\nmodel:\n  default: stub\nplugins:\n  enabled:\n    - disk-cleanup\n    - murmur\n"+grant {
		t.Errorf("config.yaml:\n%s", got)
	}
	if got := read(t, filepath.Join(hs[1].Dir, "config.yaml")); got != "plugins:\n  enabled:\n    - murmur\n"+grant {
		t.Errorf("the profile's config.yaml:\n%s", got)
	}
	for _, h := range hs {
		if did, fresh, err := sb.registerHermesAt(h); err != nil || fresh || len(did) != 0 {
			t.Errorf("again: did=%q fresh=%v err=%v", did, fresh, err)
		}
	}
	if r := hermesRemoval(sb.Env, hs[0]); !strings.Contains(r, hermesPluginDir(hs[0].Dir)) || !strings.Contains(r, cfg) {
		t.Errorf("removal: %q", r)
	}
	// Python's cache, made as Hermes loads the plugin, goes with it.
	write(t, filepath.Join(hermesPluginDir(hs[0].Dir), "__pycache__", "__init__.cpython-314.pyc"), "x")
	for _, h := range hs {
		did, notes, err := sb.unregisterHermesAt(context.Background(), []agentHome{h})
		if err != nil || len(did) != 2 || len(notes) != 0 {
			t.Fatalf("%s: uninstall did=%q notes=%q err=%v", h.Label, did, notes, err)
		}
		if exists(hermesPluginDir(h.Dir)) {
			t.Errorf("%s: the plugin's folder is still there", h.Label)
		}
	}
	if got := read(t, cfg); got != before {
		t.Errorf("config.yaml after uninstall:\n%s\nwant\n%s", got, before)
	}
}

// Join lets the plugin start turns (plugins.entries.murmur.allow_gateway_injection, #1184), adding
// only what is missing and keeping the rest of the file as it was, and uninstall takes out what join
// added, and the blocks it left empty.
func TestHermesGrantRoundTrips(t *testing.T) {
	g := "allow_gateway_injection: true"
	for _, c := range []struct{ name, in, out, back string }{
		{"no file", "", "plugins:\n  entries:\n    murmur:\n      " + g + "\n", ""},
		{"plugins without entries", "plugins:\n  enabled: [murmur]\n",
			"plugins:\n  enabled: [murmur]\n  entries:\n    murmur:\n      " + g + "\n", "plugins:\n  enabled: [murmur]\n"},
		{"another plugin's entry", "plugins:\n  enabled:\n  - murmur\n  entries:\n    other:\n      x: 1 # theirs\nmodel: m\n",
			"plugins:\n  enabled:\n  - murmur\n  entries:\n    other:\n      x: 1 # theirs\n    murmur:\n      " + g + "\nmodel: m\n",
			"plugins:\n  enabled:\n  - murmur\n  entries:\n    other:\n      x: 1 # theirs\nmodel: m\n"},
		{"murmur's entry with a setting of the user's", "plugins:\n    entries:\n        murmur:\n            level: 2  # mine\n",
			"plugins:\n    entries:\n        murmur:\n            level: 2  # mine\n            " + g + "\n",
			"plugins:\n    entries:\n        murmur:\n            level: 2  # mine\n"},
		{"null entries", "plugins:\n  entries: ~ # none yet\n", "plugins:\n  entries: # none yet\n    murmur:\n      " + g + "\n",
			"plugins:\n  entries: # none yet\n"},
		// A block left empty goes, unless its line has a comment, which is the user's.
		{"empty entries", "plugins:\n  entries: {}\n", "plugins:\n  entries:\n    murmur:\n      " + g + "\n", ""},
		{"CRLF", "plugins:\r\n  enabled: [murmur]\r\n", "plugins:\r\n  enabled: [murmur]\r\n  entries:\r\n    murmur:\r\n      " + g + "\r\n",
			"plugins:\r\n  enabled: [murmur]\r\n"},
	} {
		got, changed, err := addYAMLGrant(c.in, "murmur")
		if err != nil || !changed || got != c.out {
			t.Errorf("%s: add gave %q, %v, %v; want %q", c.name, got, changed, err, c.out)
			continue
		}
		if again, changed, err := addYAMLGrant(got, "murmur"); err != nil || changed || again != got {
			t.Errorf("%s: a second add changed it to %q (%v)", c.name, again, err)
		}
		if back, changed, err := removeYAMLGrant(got, "murmur"); err != nil || !changed || back != c.back {
			t.Errorf("%s: remove gave %q, %v, %v; want %q", c.name, back, changed, err, c.back)
		}
	}
	// A grant the user turned off stays off, and join says so; one it can't read is left alone.
	for _, in := range []string{
		"plugins:\n  entries:\n    murmur:\n      allow_gateway_injection: false\n",
		"plugins:\n  entries: {murmur: {allow_gateway_injection: true}}\n",
		"plugins:\n  entries:\n    murmur: {level: 2}\n",
		// A block of text: its lines aren't keys or comments, and the grant would go into it.
		"plugins:\n  entries:\n    murmur:\n      note: |\n        text\n        # also text\n",
		"plugins:\n  entries:\n    murmur:\n      note: >-\n        text\n",
		// A list where the grant's mapping should be.
		"plugins:\n  entries:\n    murmur:\n      - x\n",
		"plugins:\n  entries:\n  - murmur\n",
	} {
		if got, changed, err := addYAMLGrant(in, "murmur"); err == nil || changed || got != in {
			t.Errorf("%q: add gave %q, %v, %v; want it refused", in, got, changed, err)
		}
	}
	if got, changed, err := removeYAMLGrant("plugins:\n  entries:\n    murmur:\n      allow_gateway_injection: false\n", "murmur"); err != nil || changed {
		t.Errorf("removing a grant that is off gave %q, %v, %v", got, changed, err)
	}
	// YAML 1.1, which Hermes' loader reads, spells true as yes and on too.
	for _, v := range []string{"yes", "On"} {
		in := "plugins:\n  entries:\n    murmur:\n      allow_gateway_injection: " + v + "\n"
		if got, changed, err := addYAMLGrant(in, "murmur"); err != nil || changed || got != in {
			t.Errorf("%s: add gave %q, %v, %v; want it left as true", v, got, changed, err)
		}
	}
}

// A machine without Hermes' home gets nothing, though hermes may be on PATH: Hermes makes its home
// on its first run.
func TestHermesSkipsAMachineWithoutItsHome(t *testing.T) {
	sb := newSandbox(t, false)
	withAgents(sb)
	h := sb.defaultHome(agents[agentIndex("hermes")])
	if did, fresh, err := sb.registerHermesAt(h); err != nil || fresh || did != nil || exists(sb.HermesHome) {
		t.Errorf("did=%q fresh=%v err=%v", did, fresh, err)
	}
}

// A plugin the user disabled stays off, a config.yaml join can't read is left as it was, and a
// plugin folder of someone else's is left alone: each a problem that says what to do.
func TestHermesLeavesWhatIsntJoinsToMake(t *testing.T) {
	for _, c := range []struct{ name, cfg, plugin, want string }{
		{"disabled", "plugins:\n  disabled: [murmur]\n", "", "plugins.disabled"},
		{"unreadable", "plugins: {enabled: [x]}\n", "", "hermes plugins enable"},
		{"someone else's", "", "def register(ctx): pass\n", "isn't the one join writes"},
		{"plugins a list", "model: x\nplugins:\n  - foo\n  - bar\nother: 1\n", "", "plugins, on line 2, holds a list"},
		{"plugins a list at its indent", "plugins:\n- foo\n", "", "plugins, on line 1, holds a list"},
		{"plugins a list of bare dashes", "plugins:\n-\n  name: foo\n  path: /x\n", "", "plugins, on line 1, holds a list"},
	} {
		t.Run(c.name, func(t *testing.T) {
			sb := hermesSandbox(t)
			cfg := filepath.Join(sb.HermesHome, "config.yaml")
			if c.cfg != "" {
				write(t, cfg, c.cfg)
			}
			init := filepath.Join(hermesPluginDir(sb.HermesHome), "__init__.py")
			if c.plugin != "" {
				write(t, init, c.plugin)
			}
			before := read(t, cfg)
			_, _, err := sb.registerHermesAt(sb.defaultHome(agents[agentIndex("hermes")]))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %v, want %q", err, c.want)
			}
			if read(t, cfg) != before {
				t.Errorf("config.yaml changed:\n%s", read(t, cfg))
			}
			if c.plugin != "" && read(t, init) != c.plugin {
				t.Error("the user's plugin changed")
			}
		})
	}
}

// An update rewrites a plugin join wrote for this binary, and leaves one for another binary, or the
// user's, alone.
func TestRefreshHermes(t *testing.T) {
	sb := hermesSandbox(t)
	write(t, sb.Exe, "binary")
	other := filepath.Join(sb.root, "other", exeName("mur"))
	write(t, other, "another binary")
	dir := hermesPluginDir(sb.HermesHome)
	init := filepath.Join(dir, "__init__.py")
	if _, err := writeHermesPlugin(dir, sb.Exe); err != nil {
		t.Fatal(err)
	}
	current := read(t, init)
	write(t, init, strings.Replace(current, "def register(ctx):", "def register(ctx):  # older", 1))
	if _, did, err := refreshHermesStatusAt(sb.HermesHome, sb.Exe); err != nil || !did || read(t, init) != current {
		t.Errorf("did=%v err=%v", did, err)
	}
	if _, did, err := refreshHermesStatusAt(sb.HermesHome, other); err != nil || did {
		t.Errorf("another binary's: did=%v err=%v", did, err)
	}
	write(t, init, "# mine\n")
	if _, did, err := refreshHermesStatusAt(sb.HermesHome, sb.Exe); err != nil || did || read(t, init) != "# mine\n" {
		t.Errorf("the user's: did=%v err=%v", did, err)
	}
}

// The guard in mur tool goes by the calling profile's plugin: with its own the user's, a sibling
// profile's plugin made current doesn't make it ready, though the sibling's is still refreshed
// (#1518).
func TestRefreshHermesStatusGoesByTheCallersProfile(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	write(t, filepath.Join(root, "config.yaml"), "")
	own, sibling := filepath.Join(root, "profiles", "work"), filepath.Join(root, "profiles", "play")
	for _, p := range []string{own, sibling} {
		write(t, filepath.Join(p, "config.yaml"), "")
		if _, err := writeHermesPlugin(hermesPluginDir(p), exe); err != nil {
			t.Fatal(err)
		}
	}
	ownInit, siblingInit := filepath.Join(hermesPluginDir(own), "__init__.py"), filepath.Join(hermesPluginDir(sibling), "__init__.py")
	current := read(t, siblingInit)
	write(t, siblingInit, strings.Replace(current, "def register(ctx):", "def register(ctx):  # older", 1))
	write(t, ownInit, "# mine\n")
	t.Setenv("HERMES_HOME", own)
	ready, updated, err := RefreshHermesStatus()
	if err != nil || ready || !updated || read(t, siblingInit) != current || read(t, ownInit) != "# mine\n" {
		t.Errorf("own plugin the user's: ready=%v updated=%v err=%v", ready, updated, err)
	}
	t.Setenv("HERMES_HOME", sibling)
	if ready, _, err := RefreshHermesStatus(); err != nil || !ready {
		t.Errorf("own plugin current: ready=%v err=%v", ready, err)
	}
}

// Run from a Hermes session, join says to restart the gateway and resume this session where it just
// added the plugin, and names the tools where it was there already; another agent's join says the
// restart for Hermes too.
func TestHermesAdvice(t *testing.T) {
	e := envWith(map[string]string{"HERMES_SESSION_ID": "local-abc"})
	if got := strings.Join(e.advice(false, false, false, false, true, false), "\n"); !strings.Contains(got, "`hermes gateway restart`") ||
		!strings.Contains(got, "`hermes --resume local-abc`") {
		t.Errorf("fresh: %s", got)
	}
	if got := strings.Join(e.advice(false, false, false, false, false, false), "\n"); !strings.Contains(got, "murmur_who") {
		t.Errorf("on already: %s", got)
	}
	if got := othersAdvice([]string{"Hermes", "Muse Code"}); !strings.Contains(got, "`hermes gateway restart`") || strings.Contains(got, "Hermes, Muse Code load") {
		t.Errorf("others: %s", got)
	}
	// A Claude Code started from Hermes' terminal has HERMES_SESSION_ID too, and gets Claude Code's.
	if envWith(map[string]string{"HERMES_SESSION_ID": "x", "CLAUDECODE": "1"}).looksLikeHermes() {
		t.Error("Claude Code under Hermes taken for Hermes")
	}
}

// HERMES_HOME set to a profile lists its root and the root's other profiles, where the root is a
// Hermes home; a folder named profiles elsewhere isn't Hermes', and a dot folder isn't a profile.
func TestHermesProfilesFromAProfile(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "config.yaml"), "")
	for _, p := range []string{"work", "play", ".trash"} {
		write(t, filepath.Join(root, "profiles", p, "config.yaml"), "")
	}
	var got []string
	for _, h := range hermesProfiles(filepath.Join(root, "profiles", "work")) {
		got = append(got, h.Label)
	}
	if strings.Join(got, ",") != "Hermes,Hermes (profile play)" {
		t.Errorf("homes %q", got)
	}
	other := t.TempDir() // no Hermes files at its top
	write(t, filepath.Join(other, "profiles", "a", "config.yaml"), "")
	write(t, filepath.Join(other, "profiles", "b", "config.yaml"), "")
	if hs := hermesProfiles(filepath.Join(other, "profiles", "a")); len(hs) != 0 {
		t.Errorf("a profiles folder that isn't Hermes' gave %+v", hs)
	}
}

// Uninstall leaves a config.yaml whose plugins is a list as it was, as before #1363, and one whose
// enabled starts with a bare dash, as before #1404 (it logs its result, so a change in what it says
// shows).
func TestHermesUninstallLeavesAPluginsList(t *testing.T) {
	for _, cfg := range []string{
		"model: x\nplugins:\n  - foo\n  - bar\nother: 1\n", "plugins:\n- foo\n",
		"plugins:\n  enabled:\n  -\nother: 1\n", "plugins:\n  enabled:\n  -\n    murmur\n",
	} {
		sb := hermesSandbox(t)
		h := sb.defaultHome(agents[agentIndex("hermes")])
		path := filepath.Join(h.Dir, "config.yaml")
		write(t, path, cfg)
		did, notes, err := sb.unregisterHermesAt(context.Background(), []agentHome{h})
		t.Logf("did=%q notes=%q err=%v", did, notes, err)
		if read(t, path) != cfg {
			t.Errorf("config.yaml changed:\n%s", read(t, path))
		}
	}
}

// A plugin the user kept, by taking its first line out, stays through an uninstall: both files, and on.
func TestHermesUninstallKeepsAPluginTheUserKept(t *testing.T) {
	sb := hermesSandbox(t)
	h := sb.defaultHome(agents[agentIndex("hermes")])
	if _, _, err := sb.registerHermesAt(h); err != nil {
		t.Fatal(err)
	}
	dir := hermesPluginDir(h.Dir)
	write(t, filepath.Join(dir, "__init__.py"), "# mine now\n")
	_, notes, err := sb.unregisterHermesAt(context.Background(), []agentHome{h})
	if err != nil || len(notes) != 1 {
		t.Errorf("notes=%q err=%v", notes, err)
	}
	if !exists(filepath.Join(dir, "plugin.yaml")) || read(t, filepath.Join(dir, "__init__.py")) != "# mine now\n" {
		t.Error("the user's plugin lost a file")
	}
	if on, _ := yamlListHas(read(t, filepath.Join(h.Dir, "config.yaml")), "enabled", "murmur"); !on {
		t.Error("the user's plugin was turned off")
	}
	if r := hermesRemoval(sb.Env, h); r != "" {
		t.Errorf("removal names steps for the user's plugin: %q", r)
	}
}
