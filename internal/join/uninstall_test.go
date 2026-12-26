package join

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/clones"
	"github.com/a-Fig/murmur/internal/here"
	"github.com/a-Fig/murmur/internal/jsonedit"
	"github.com/a-Fig/murmur/internal/skills"
)

// uninstallSandbox is newSandbox with the other agents and a record of clones of its own, and a
// home of its own for anything that asks the process for one: nothing reaches the real user's.
func uninstallSandbox(t *testing.T) (*sandbox, string) {
	t.Helper()
	sb := newSandbox(t, true)
	withAgents(sb)
	for _, k := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "APPDATA", "LOCALAPPDATA", "CODEX_HOME", "GROK_HOME", "GEMINI_HOME", "KIRO_HOME", "HERMES_HOME", "PI_CODING_AGENT_DIR"} {
		t.Setenv(k, filepath.Join(sb.root, "home"))
	}
	record := filepath.Join(sb.root, "clones")
	t.Setenv(clones.DirEnv, record)
	return sb, record
}

// Everything join writes per user comes out again, in every agent, and the user's own entries stay:
// another server, another allow rule, another hook, whose trust moves with it to its new place.
func TestUninstallRemovesWhatJoinWrote(t *testing.T) {
	sb, _ := uninstallSandbox(t)
	withOpenCode(t, sb, "opencode v2.2.0")
	ctx := context.Background()
	for _, d := range []string{sb.ClaudeDir, sb.CodexHome, sb.OpenCodeDir, sb.MuseDir, sb.PiDir, sb.GrokHome, filepath.Join(sb.GeminiHome, "antigravity"), sb.KiroHome} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, sb.ClaudeJSON, "{\n  \"mcpServers\": {\"other\": {\"type\": \"stdio\", \"command\": \"o\", \"args\": []}}\n}\n")
	write(t, filepath.Join(sb.ClaudeDir, "settings.json"), "{\n  \"permissions\": {\"allow\": [\"Bash(ls)\"]}\n}\n")
	write(t, filepath.Join(sb.CodexHome, "config.toml"), "model = \"o3\"\n\n[mcp_servers.other]\ncommand = \"o\"\n")
	write(t, filepath.Join(sb.GrokHome, "config.toml"), "[permission]\nallow = [\"Bash(ls)\"]\n")
	write(t, filepath.Join(sb.MuseDir, "settings.json"), "{\n  \"schema_version\": 1,\n  \"mcpServers\": {\"other\": {\"command\": \"o\"}}\n}\n")
	write(t, filepath.Join(sb.OpenCodeDir, "opencode.json"), "{\n  // mine\n  \"model\": \"x/y\",\n}\n")
	write(t, filepath.Join(sb.KiroHome, "settings", "mcp.json"), "{\n  \"mcpServers\": {\"other\": {\"command\": \"o\"}}\n}\n")
	write(t, filepath.Join(sb.KiroHome, "settings", "permissions.json"), "{\n  \"rules\": [{\"capability\": \"shell\", \"match\": [\"git status\"], \"effect\": \"allow\"}]\n}\n")
	for _, a := range agents {
		h := sb.defaultHome(a)
		if _, _, err := a.register(sb.Env, ctx, h); err != nil {
			t.Fatalf("%s: %v", a.label, err)
		}
		if dir := skillsDir(a, h); dir != "" {
			if _, _, err := installSkills(dir, a.label); err != nil {
				t.Fatal(err)
			}
		}
	}

	// A hook of the user's after Murmur's in Codex, trusted at its place.
	hooksPath := filepath.Join(sb.CodexHome, "hooks.json")
	text := read(t, hooksPath)
	text, _, err := jsonedit.AppendIn(text, []string{"hooks", "Stop"}, map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "lint"}}})
	if err != nil {
		t.Fatal(err)
	}
	write(t, hooksPath, text)
	// The sandbox's Codex home is named (CODEX_HOME), so Codex keys its trust by the home's
	// canonical path, as join wrote Murmur's: /private/var on macOS, long names on Windows (#332).
	h := sb.defaultHome(agents[agentIndex("codex")])
	key := codexKeyPath(hooksPath, h.Named)
	cfg := filepath.Join(sb.CodexHome, "config.toml")
	write(t, cfg, read(t, cfg)+"\n[hooks.state."+tomlKey(key+":stop:1:0")+"]\ntrusted_hash = \"sha256:mine\"\n")

	r, err := Uninstall(ctx, sb.Env, false)
	if err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	if len(r.Problems) > 0 || len(r.Left) == 0 {
		t.Errorf("report:\n%s", r)
	}

	claude := read(t, sb.ClaudeJSON)
	if strings.Contains(claude, `"`+brand.MCPServer+`"`) || !strings.Contains(claude, `"other"`) {
		t.Errorf(".claude.json:\n%s", claude)
	}
	if s := read(t, filepath.Join(sb.ClaudeDir, "settings.json")); strings.Contains(s, allowRule) || !strings.Contains(s, "Bash(ls)") {
		t.Errorf("settings.json:\n%s", s)
	}
	codex := read(t, cfg)
	if strings.Contains(codex, "mcp_servers."+brand.MCPServer) || strings.Contains(codex, ":user_prompt_submit:") || strings.Contains(codex, ":post_tool_use:") ||
		!strings.Contains(codex, "[mcp_servers.other]") || !strings.Contains(codex, `model = "o3"`) {
		t.Errorf("config.toml:\n%s", codex)
	}
	if !strings.Contains(codex, tomlKey(key+":stop:0:0")+"]\ntrusted_hash = \"sha256:mine\"") || strings.Contains(codex, ":stop:1:0") {
		t.Errorf("the user's hook's trust didn't move to its new place:\n%s", codex)
	}
	if h := read(t, hooksPath); strings.Contains(h, hookName) || !strings.Contains(h, `"lint"`) || strings.Contains(h, "PostToolUse") {
		t.Errorf("hooks.json:\n%s", h)
	}
	grok := read(t, filepath.Join(sb.GrokHome, "config.toml"))
	if strings.Contains(grok, brand.MCPServer) || !strings.Contains(grok, `allow = ["Bash(ls)"]`) {
		t.Errorf("Grok's config.toml:\n%s", grok)
	}
	for _, f := range []string{"mcp_config.json", "hooks.json"} {
		if agy := read(t, filepath.Join(sb.GeminiHome, "config", f)); strings.Contains(agy, brand.MCPServer) {
			t.Errorf("Antigravity's %s:\n%s", f, agy)
		}
	}
	if muse := read(t, filepath.Join(sb.MuseDir, "settings.json")); strings.Contains(muse, brand.MCPServer) || !strings.Contains(muse, `"other"`) {
		t.Errorf("Muse's settings.json:\n%s", muse)
	}
	oc := read(t, filepath.Join(sb.OpenCodeDir, "opencode.json"))
	if strings.Contains(oc, brand.MCPServer) || strings.Contains(oc, "permissions") || !strings.Contains(oc, "// mine") {
		t.Errorf("opencode.json:\n%s", oc)
	}
	if kiroMCP := read(t, filepath.Join(sb.KiroHome, "settings", "mcp.json")); strings.Contains(kiroMCP, brand.MCPServer) || !strings.Contains(kiroMCP, `"other"`) {
		t.Errorf("Kiro's mcp.json:\n%s", kiroMCP)
	}
	if kiroPerm := read(t, filepath.Join(sb.KiroHome, "settings", "permissions.json")); strings.Contains(kiroPerm, kiroAllowPattern) || !strings.Contains(kiroPerm, `"git status"`) {
		t.Errorf("Kiro's permissions.json:\n%s", kiroPerm)
	}
	for _, gone := range []string{
		piExtensionPath(sb.PiDir),
		filepath.Join(sb.GrokHome, "hooks", grokHookFile),
		filepath.Join(sb.KiroHome, "hooks", kiroHookFile),
		filepath.Join(sb.ClaudeDir, "skills", skills.All()[0].Name),
		filepath.Join(sb.CodexHome, "skills", skills.All()[0].Name),
		filepath.Join(sb.KiroHome, "skills", skills.All()[0].Name),
	} {
		if exists(gone) {
			t.Errorf("%s is still there", gone)
		}
	}

	// Again, nothing is left to do, and nothing changes.
	before := read(t, cfg)
	r, err = Uninstall(ctx, sb.Env, false)
	if err != nil || len(r.Did) != 1 || !strings.HasPrefix(r.Did[0], "Nothing to remove") || read(t, cfg) != before {
		t.Errorf("second: %v\n%s", err, r)
	}
}

func TestUnregisterAntigravityRemovesToolApprovalFromBothSettings(t *testing.T) {
	sb := newSandbox(t, false)
	h := agentHome{Dir: filepath.Join(sb.root, "gemini"), Label: "Antigravity", T3Own: true}
	cli := filepath.Join(h.Dir, "antigravity-cli", "settings.json")
	acp := filepath.Join(h.Dir, "antigravity-acp", "settings.json")
	write(t, cli, `{"permissions":{"allow":["mcp(murmur/*)", "mcp(murmur/*)"]}, "model":"mine"}`)
	write(t, acp, `{"permissions":{"allow":["mcp(other/*)", "mcp(murmur/*)"], "deny":["mcp(blocked/*)"]}}`)
	if got := antigravityRemoval(sb.Env, h); !strings.Contains(got, cli) || !strings.Contains(got, acp) || strings.Count(got, `"mcp(murmur/*)"`) != 2 {
		t.Errorf("manual removal: %q", got)
	}
	if did, _, err := sb.unregisterAntigravityAt(t.Context(), []agentHome{h}); err != nil || len(did) != 2 {
		t.Fatalf("unregister: did=%q err=%v", did, err)
	}
	if got := read(t, cli); strings.Contains(got, `"permissions"`) || !strings.Contains(got, `"model":"mine"`) {
		t.Errorf("CLI settings: %s", got)
	}
	if got := read(t, acp); strings.Contains(got, "murmur/") || !strings.Contains(got, `"allow":["mcp(other/*)"]`) || !strings.Contains(got, `"deny":["mcp(blocked/*)"]`) {
		t.Errorf("ACP settings: %s", got)
	}
	if got := antigravityRemoval(sb.Env, h); got != "" {
		t.Errorf("manual removal after uninstall: %q", got)
	}
	const empty = `{"permissions":{"allow":[]}}`
	write(t, cli, empty)
	if did, _, err := sb.unregisterAntigravityAt(t.Context(), []agentHome{h}); err != nil || len(did) != 0 || read(t, cli) != empty {
		t.Errorf("second unregister: did=%q err=%v", did, err)
	}
}

func TestUnregisterAntigravityContinuesAfterMalformedFiles(t *testing.T) {
	h := agentHome{Dir: t.TempDir(), Label: "Antigravity", T3Own: true}
	cli := filepath.Join(h.Dir, "antigravity-cli", "settings.json")
	acp := filepath.Join(h.Dir, "antigravity-acp", "settings.json")
	mcp := filepath.Join(h.Dir, "config", "mcp_config.json")
	hook := filepath.Join(h.Dir, "config", "hooks.json")
	write(t, cli, `{`)
	write(t, mcp, `{`)
	write(t, acp, `{"permissions":{"allow":["mcp(murmur/*)"]}}`)
	write(t, hook, `{"murmur":{}, "other":{}}`)
	did, _, err := (Env{}).unregisterAntigravityAt(t.Context(), []agentHome{h})
	if err == nil || !strings.Contains(err.Error(), cli) || !strings.Contains(err.Error(), mcp) || len(did) != 2 {
		t.Fatalf("unregister: did=%q err=%v", did, err)
	}
	if read(t, cli) != `{` || read(t, mcp) != `{` || strings.Contains(read(t, acp), `"permissions"`) || strings.Contains(read(t, hook), `"murmur"`) {
		t.Error("unregister didn't clean up the valid files independently")
	}
}

// OpenCode 1's shape comes out too, and its "permission" keeps what the user had in it.
func TestUninstallOpenCodeV1(t *testing.T) {
	sb, _ := uninstallSandbox(t)
	path := filepath.Join(sb.OpenCodeDir, "opencode.jsonc")
	write(t, path, "{\n  \"mcp\": {\"murmur\": {\"type\": \"local\", \"command\": [\"mur\", \"mcp\"], \"enabled\": true}, \"other\": {\"type\": \"local\"}},\n  \"permission\": {\"*\": \"ask\", \"murmur_*\": \"allow\"}\n}\n")
	did, _, err := sb.unregisterOpenCodeAt(context.Background(), []agentHome{openCodeHome(sb)})
	if err != nil || len(did) != 2 {
		t.Fatalf("did=%q err=%v", did, err)
	}
	got := read(t, path)
	if strings.Contains(got, "murmur") || !strings.Contains(got, `"other"`) || !strings.Contains(got, `"*": "ask"`) {
		t.Errorf("opencode.jsonc:\n%s", got)
	}
}

// A clone still joined stops the uninstall, which names it and changes nothing; --leave leaves it
// first, then removes the rest, the record of clones included.
func TestUninstallLeavesJoinedClonesOnlyWhenAsked(t *testing.T) {
	sb, record := uninstallSandbox(t)
	ctx := context.Background()
	write(t, filepath.Join(sb.CodexHome, "config.toml"), "[mcp_servers.murmur]\ncommand = \"mur\"\nargs = [\"mcp\"]\n")
	p, _ := clone(t)
	if _, err := p.RecordConsent(); err != nil {
		t.Fatal(err)
	}
	if err := clones.Add(record, clones.Clone{GitDir: p.GitDir, Name: "team-repo"}); err != nil {
		t.Fatal(err)
	}

	_, err := Uninstall(ctx, sb.Env, false)
	if err == nil || !strings.Contains(err.Error(), "team-repo") || !strings.Contains(err.Error(), "--leave") {
		t.Fatalf("err = %v", err)
	}
	if !p.Joined() || !strings.Contains(read(t, filepath.Join(sb.CodexHome, "config.toml")), "mcp_servers.murmur") {
		t.Fatal("a refused uninstall changed something")
	}

	r, err := Uninstall(ctx, sb.Env, true)
	if err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	if p.Joined() {
		t.Error("the clone is still joined")
	}
	if strings.Contains(read(t, filepath.Join(sb.CodexHome, "config.toml")), "murmur") {
		t.Error("Codex still has the server")
	}
	if exists(record) {
		t.Error("the record of clones is still there")
	}
	if s := r.String(); !strings.Contains(s, "team-repo: ") || !strings.Contains(s, "Left for you:") {
		t.Errorf("report:\n%s", s)
	}
}

// A clone whose git directory isn't .git, as --separate-git-dir makes, has no working tree that can
// be found from it: uninstall --leave leaves it from its git directory, where it refused before,
// and told the user to leave in a folder where that failed the same way (#749).
func TestUninstallLeavesACloneWithASeparateGitDir(t *testing.T) {
	sb, record := uninstallSandbox(t)
	dir := t.TempDir()
	store := filepath.Join(dir, "store.git")
	git(t, dir, "init", "-q", "--initial-branch=main", "--separate-git-dir="+store, "wt")
	p := Place{GitDir: store}
	if _, err := p.RecordConsent(); err != nil {
		t.Fatal(err)
	}
	c := clones.Clone{GitDir: store, Name: "separate"}
	if c.Top() != store {
		t.Fatalf("Top is %s: the test wants the git directory, which has no working tree", c.Top())
	}
	if err := clones.Add(record, c); err != nil {
		t.Fatal(err)
	}
	r, err := Uninstall(context.Background(), sb.Env, true)
	if err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	if p.Joined() {
		t.Error("the clone is still joined")
	}
	if s := r.String(); !strings.Contains(s, "separate: Removed the record that you joined") {
		t.Errorf("report:\n%s", s)
	}
}

// What uninstall's refusal says to do for such a clone works: `mur join --leave` in its git
// directory, which it names (#749).
func TestLeaveInASeparateGitDir(t *testing.T) {
	sb, record := uninstallSandbox(t)
	dir := t.TempDir()
	store := filepath.Join(dir, "store.git")
	git(t, dir, "init", "-q", "--initial-branch=main", "--separate-git-dir="+store, "wt")
	p := Place{GitDir: store}
	if _, err := p.RecordConsent(); err != nil {
		t.Fatal(err)
	}
	if err := clones.Add(record, clones.Clone{GitDir: store}); err != nil {
		t.Fatal(err)
	}
	if _, err := Uninstall(context.Background(), sb.Env, false); err == nil || !strings.Contains(err.Error(), store) {
		t.Fatalf("the refusal doesn't name the git directory: %v", err)
	}
	if r, err := Leave(context.Background(), sb.Env, store); err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	if p.Joined() {
		t.Error("the clone is still joined")
	}
	// Elsewhere, outside any clone, a leave still says there is none.
	if _, err := Leave(context.Background(), sb.Env, t.TempDir()); err == nil {
		t.Error("left a folder that is no clone")
	}
}

func TestEditTOMLTables(t *testing.T) {
	server := []string{"mcp_servers", "murmur"}
	drop := func(p []string) ([]string, bool) { return nil, hasPrefix(p, server) }
	for _, c := range []struct{ name, in, want string }{
		{"last", "a = 1\n\n[mcp_servers.murmur]\ncommand = \"mur\"\n", "a = 1\n"},
		{"middle", "a = 1\n\n[mcp_servers.murmur]\ncommand = \"mur\"\n\n[x]\nb = 2\n", "a = 1\n\n[x]\nb = 2\n"},
		{"first", "[mcp_servers.murmur]\ncommand = \"mur\"\n\n[x]\nb = 2\n", "[x]\nb = 2\n"},
		{"only", "[mcp_servers.murmur]\ncommand = \"mur\"\n", ""},
		{"subtable", "a = 1\n\n[mcp_servers.murmur]\ncommand = \"mur\"\n\n[mcp_servers.murmur.env]\nX = \"1\"\n\n[x]\n", "a = 1\n\n[x]\n"},
		{"crlf", "a = 1\r\n\r\n[mcp_servers.murmur]\r\ncommand = \"mur\"\r\n\r\n[x]\r\n", "a = 1\r\n\r\n[x]\r\n"},
		{"in a string", "a = \"\"\"\n[mcp_servers.murmur]\n\"\"\"\n", "a = \"\"\"\n[mcp_servers.murmur]\n\"\"\"\n"},
		{"none", "a = 1\n", "a = 1\n"},
		// A comment after Murmur's table is the user's, about the next (#740).
		{"comment after", "a = 1\n\n[mcp_servers.murmur]\ncommand = \"mur\"\n\n# GitHub's, token from GITHUB_PAT\n[mcp_servers.github]\n", "a = 1\n\n# GitHub's, token from GITHUB_PAT\n[mcp_servers.github]\n"},
		{"comment after, first", "[mcp_servers.murmur]\ncommand = \"mur\"\n\n# GitHub's\n[x]\n", "# GitHub's\n[x]\n"},
		{"comment after, last", "a = 1\n\n[mcp_servers.murmur]\ncommand = \"mur\"\n# the end\n", "a = 1\n# the end\n"},
		{"comment inside", "a = 1\n\n[mcp_servers.murmur]\n# ours\ncommand = \"mur\"\n\n[x]\n", "a = 1\n\n[x]\n"},
		// A multi-line string's lines are its value's, though they start with '#' (Opus's review).
		{"string of hashes", "a = 1\n\n[mcp_servers.murmur]\ncommand = \"mur\"\nnote = \"\"\"\n# x\n# y\"\"\"\n\n[x]\n", "a = 1\n\n[x]\n"},
		{"string of hashes, last", "a = 1\n\n[mcp_servers.murmur]\nnote = '''\n#x'''\n", "a = 1\n"},
	} {
		got, _, err := editTOMLTables(c.in, "config.toml", [][]string{server}, drop)
		if err != nil || got != c.want {
			t.Errorf("%s: %q %v, want %q", c.name, got, err, c.want)
		}
	}
	for _, in := range []string{
		"mcp_servers.murmur.command = \"mur\"\n",
		"[mcp_servers]\nmurmur = { command = \"mur\" }\n",
		"mcp_servers = { murmur = { command = \"mur\" } }\n",
	} {
		if _, _, err := editTOMLTables(in, "config.toml", [][]string{server}, drop); err == nil {
			t.Errorf("%q: no error", in)
		}
	}
}

func TestShiftTrust(t *testing.T) {
	p := []string{`C:\h\.codex\hooks.json:`}
	removed := map[string][]int{"stop": {1}, "post_tool_use": {0, 2}}
	for _, c := range []struct {
		key, want string
		drop      bool
	}{
		{p[0] + "stop:0:0", p[0] + "stop:0:0", false},
		{p[0] + "stop:1:0", "", true},
		{p[0] + "stop:2:0", p[0] + "stop:1:0", false},
		{p[0] + "post_tool_use:1:0", p[0] + "post_tool_use:0:0", false},
		{p[0] + "post_tool_use:3:1", p[0] + "post_tool_use:1:1", false},
		{p[0] + "user_prompt_submit:4:0", p[0] + "user_prompt_submit:4:0", false},
		{`D:\other\hooks.json:stop:2:0`, `D:\other\hooks.json:stop:2:0`, false},
	} {
		got, drop := shiftTrust(c.key, p, removed)
		if got != c.want && !drop || drop != c.drop {
			t.Errorf("%s: %q %v, want %q %v", c.key, got, drop, c.want, c.drop)
		}
	}
}

// A T3 instance turned off still has what join wrote while it was on, and uninstall takes it out
// (Sol's review of #409): homes passes it over, for join.
func TestUninstallReachesAnInstanceTurnedOff(t *testing.T) {
	sb, _ := uninstallSandbox(t)
	sb.Home = sb.root
	t.Setenv("HOME", sb.root)
	t.Setenv("USERPROFILE", sb.root)
	sb.T3Settings = filepath.Join(sb.root, ".t3", "userdata", "settings.json")
	write(t, sb.T3Settings, t3Settings(sb.root))
	ext := piExtensionPath(filepath.Join(sb.root, "pi-t3")) // the "pi" instance, which is off
	write(t, ext, piExtension(sb.Exe))
	if r, err := Uninstall(context.Background(), sb.Env, false); err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	if exists(ext) {
		t.Error("the extension in the turned-off instance's home is still there")
	}
}

// Codex's two files change together or not at all: a config.toml uninstall won't edit leaves
// hooks.json as it was, so that a rerun still finds Murmur's groups (Sol's review of #409).
func TestUninstallCodexChangesNothingWhenTheTrustCannotBeEdited(t *testing.T) {
	sb, _ := uninstallSandbox(t)
	if err := os.MkdirAll(sb.CodexHome, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := sb.registerCodexAt(sb.defaultHome(agents[1])); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(sb.CodexHome, "config.toml")
	write(t, cfg, "[hooks]\nstate = {}\n\n"+read(t, cfg))
	hooks := read(t, filepath.Join(sb.CodexHome, "hooks.json"))
	if _, _, err := sb.unregisterCodex(context.Background(), [][]agentHome{{sb.defaultHome(agents[agentIndex("codex")])}}); err == nil {
		t.Fatal("no error")
	}
	if read(t, filepath.Join(sb.CodexHome, "hooks.json")) != hooks {
		t.Error("hooks.json changed")
	}
}

// Homes that are one directory on disk, through a link, are one group, with every spelling kept.
func TestSameDirFollowsLinks(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "codex")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "alias")
	linkOrSkip(t, real, link)
	got := sameDir([]agentHome{{Dir: real}, {Dir: link, Named: true}, {Dir: filepath.Join(root, "other")}})
	if len(got) != 2 || len(got[0]) != 2 {
		t.Errorf("groups: %v", got)
	}
}

// A clone whose cleanup didn't finish stays on the record, so a rerun finds it.
func TestRemoveRecordKeepsWhatIsUnfinished(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "clones")
	a, b := clones.Clone{GitDir: filepath.Join(dir, "a", ".git")}, clones.Clone{GitDir: filepath.Join(dir, "b", ".git")}
	for _, c := range []clones.Clone{a, b} {
		if err := clones.Add(dir, c); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := removeRecord(dir, map[string]clones.Clone{a.ID(): a}); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(dir, a.ID()+".json")) || !exists(filepath.Join(dir, b.ID()+".json")) {
		t.Error("the wrong clone's file went")
	}
	if _, err := removeRecord(dir, map[string]clones.Clone{b.ID(): b}); err != nil || exists(dir) {
		t.Errorf("err=%v; the folder is still there: %v", err, exists(dir))
	}
}

// The settings for all repos (#816) aren't a clone kept on the record, and go with the last clone.
func TestRemoveRecordTakesTheSettingsForAllReposWithTheLastClone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "clones")
	a, b := clones.Clone{GitDir: filepath.Join(dir, "a", ".git")}, clones.Clone{GitDir: filepath.Join(dir, "b", ".git")}
	for _, c := range []clones.Clone{a, b} {
		if err := clones.Add(dir, c); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{clones.AllReposFile, clones.AllReposFile + ".lock", ".all-repos-123"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if r, err := removeRecord(dir, map[string]clones.Clone{a.ID(): a}); err != nil || r.kept != 1 || !exists(filepath.Join(dir, clones.AllReposFile)) {
		t.Fatalf("with b left: kept %d, err %v, settings there %v; want 1 kept and the settings there", r.kept, err, exists(filepath.Join(dir, clones.AllReposFile)))
	}
	if r, err := removeRecord(dir, map[string]clones.Clone{b.ID(): b}); err != nil || r.kept != 0 || exists(dir) {
		t.Errorf("with the last clone gone: kept %d, err %v; the folder is still there: %v", r.kept, err, exists(dir))
	}
}

// The updaters' shared answers (#1177, update/shared.go) are beside the clones' files too. Neither
// they nor the settings for all repos are a clone, to the uninstall or to the page's list.
func TestOnlyClonesFilesAreClones(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "clones")
	a, b := clones.Clone{GitDir: filepath.Join(root, "a", ".git")}, clones.Clone{GitDir: filepath.Join(root, "b", ".git")}
	for _, c := range []clones.Clone{a, b} {
		if err := os.MkdirAll(c.GitDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := clones.Add(dir, c); err != nil {
			t.Fatal(err)
		}
	}
	answers := []string{"releases.json", "releases.json.tmp", "releases.lock"}
	settings := []string{clones.AllReposFile, clones.AllReposFile + ".lock", ".all-repos-123"}
	for _, name := range slices.Concat(answers, settings) {
		write(t, filepath.Join(dir, name), "{}")
	}
	if list, err := clones.List(dir, func(string) bool { return true }); err != nil || len(list) != 2 {
		t.Errorf("the page's list: %v, %v; want the two clones", list, err)
	}
	if r, err := removeRecord(dir, map[string]clones.Clone{a.ID(): a}); err != nil || r.kept != 1 || len(r.removed)+len(r.held) != 0 {
		t.Errorf("with b left: %+v, %v; want 1 kept, and no other file removed or held", r, err)
	}
	for _, name := range slices.Concat(answers, settings) {
		if !exists(filepath.Join(dir, name)) {
			t.Errorf("with b left, %s is gone", name)
		}
	}
	r, err := removeRecord(dir, map[string]clones.Clone{b.ID(): b})
	if err != nil || r.kept != 0 || !r.gone || exists(dir) {
		t.Errorf("with the last clone gone: %+v, %v; want none kept and no folder", r, err)
	}
	slices.Sort(r.removed)
	if want := slices.Sorted(slices.Values(slices.Concat(answers, settings))); !slices.Equal(r.removed, want) {
		t.Errorf("removed %q, want %q", r.removed, want)
	}
}

// A clone that left without finishing (its hook stayed) and is still on the record is left again,
// which takes the hook out, and only then comes off the record (Sol's second review of #409).
func TestUninstallFinishesALeaveThatDidNot(t *testing.T) {
	sb, record := uninstallSandbox(t)
	p, other := clone(t)
	oldHooks(t, p, sb.Exe)
	if err := clones.Add(record, clones.Clone{GitDir: p.GitDir}); err != nil {
		t.Fatal(err)
	}
	if r, err := Uninstall(context.Background(), sb.Env, false); err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	if exists(filepath.Join(other, filepath.FromSlash(hookFile))) || exists(filepath.Join(p.Top, filepath.FromSlash(hookFile))) {
		t.Error("the hook is still there")
	}
	if exists(record) {
		t.Error("the record is still there")
	}
}

// A clone whose folder isn't there now (a drive not mounted) keeps its record, and says so: it may
// come back with its consent and hooks in it (Sol's second review of #409).
func TestUninstallKeepsTheRecordOfAMissingClone(t *testing.T) {
	sb, record := uninstallSandbox(t)
	gone := clones.Clone{GitDir: filepath.Join(sb.root, "unmounted", ".git")}
	if err := clones.Add(record, gone); err != nil {
		t.Fatal(err)
	}
	r, err := Uninstall(context.Background(), sb.Env, false)
	if err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	if !exists(filepath.Join(record, gone.ID()+".json")) || !strings.Contains(r.String(), "Kept 1 clone") {
		t.Errorf("record dropped, or not said:\n%s", r)
	}
}

// Two Codex homes whose hooks.json is one file (links to a dotfiles repository's) each get their
// own trust moved, though the first edit takes Murmur's groups out of the file both read (Sol's
// second review of #409).
func TestUninstallCodexHomesSharingAHooksFile(t *testing.T) {
	sb, _ := uninstallSandbox(t)
	if err := os.MkdirAll(sb.CodexHome, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := sb.registerCodexAt(sb.defaultHome(agents[1])); err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(sb.CodexHome, "hooks.json")
	text, _, err := jsonedit.AppendIn(read(t, shared), []string{"hooks", "Stop"}, map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "lint"}}})
	if err != nil {
		t.Fatal(err)
	}
	write(t, shared, text)
	second := filepath.Join(sb.root, "codex-work")
	// A hard link, which needs no privilege on Windows, is one file to os.SameFile as a symbolic one is.
	if err := os.MkdirAll(second, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(shared, filepath.Join(second, "hooks.json")); err != nil {
		t.Fatal(err)
	}
	key := codexKeyPath(filepath.Join(second, "hooks.json"), true)
	write(t, filepath.Join(second, "config.toml"), "[hooks.state."+tomlKey(key+":stop:0:0")+"]\ntrusted_hash = \"sha256:m\"\n\n[hooks.state."+tomlKey(key+":stop:1:0")+"]\ntrusted_hash = \"sha256:mine\"\n")
	groups := [][]agentHome{{sb.defaultHome(agents[agentIndex("codex")])}, {{Dir: second, Label: "Codex (work)", Named: true}}}
	if _, _, err := sb.unregisterCodex(context.Background(), groups); err != nil {
		t.Fatal(err)
	}
	got := read(t, filepath.Join(second, "config.toml"))
	if got != "[hooks.state."+tomlKey(key+":stop:0:0")+"]\ntrusted_hash = \"sha256:mine\"\n" {
		t.Errorf("the second home's config.toml:\n%s", got)
	}
}

// Murmur's folder in the user's config directory goes too (#430): the old check-ins' user ID, the
// records of MCP servers that exited, and the record of clones. A server still running keeps its
// record and the folder, and the report says so.
func TestUninstallRemovesTheUserFolder(t *testing.T) {
	sb, _ := uninstallSandbox(t)
	// The default folders, which the sandbox's home holds, in place of the ones tests name.
	t.Setenv(clones.DirEnv, "")
	t.Setenv(brand.SessionsDirEnv, "")
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(config, sb.root) {
		t.Fatalf("the config directory %s isn't the sandbox's", config)
	}
	dir := filepath.Join(config, brand.Name)
	sessions := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(filepath.Join(dir, "clones"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "id"), "0123456789abcdef0123456789abcdef\n")
	if err := here.Publish(sessions, here.Session{ServerPID: exitedPID(t)}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// A server still running: this test's process stands in for it.
	if err := here.Publish(sessions, here.Session{ServerPID: os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	r, err := Uninstall(ctx, sb.Env, false)
	if err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	if _, err := os.Stat(filepath.Join(dir, "id")); !os.IsNotExist(err) {
		t.Errorf("the old user ID is still there: %v", err)
	}
	if left, _ := here.Sessions(sessions); len(left) != 1 || left[0].ServerPID != os.Getpid() {
		t.Errorf("sessions' records left = %+v, want only the running server's", left)
	}
	if _, err := os.Stat(filepath.Join(dir, "clones")); !os.IsNotExist(err) {
		t.Errorf("the record of clones is still there: %v", err)
	}
	want := brand.Product + "'s folder in your config directory (" + dir + "), which still holds sessions (the records of 1 agent session whose " + brand.Product + " server still runs"
	if s := r.String(); !strings.Contains(s, want) || !strings.Contains(s, "Removed the user ID") || strings.Contains(s, "Nothing to remove") {
		t.Errorf("the report doesn't say what went and what stayed:\n%s", s)
	}

	// Once that server has exited, uninstall again takes the rest.
	here.Withdraw(sessions, os.Getpid())
	r, err = Uninstall(ctx, sb.Env, false)
	if err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		entries, _ := os.ReadDir(dir)
		t.Fatalf("the folder is still there (%v), holding %v\n%s", err, entries, r)
	}
	s := r.String()
	if !strings.Contains(s, "Removed "+brand.Product+"'s folder in your config directory ("+dir+")") || strings.Contains(s, "your config directory ("+dir+"), which") {
		t.Errorf("report:\n%s", s)
	}
}

// A folder that isn't the default one, as tests and MURMUR_CLONES_DIR name, is never removed
// whole: only the record of clones in it is.
func TestUninstallLeavesANamedFolder(t *testing.T) {
	sb, record := uninstallSandbox(t)
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(config, brand.Name)
	write(t, filepath.Join(dir, "id"), "0123456789abcdef0123456789abcdef\n")
	if err := os.MkdirAll(record, 0o700); err != nil {
		t.Fatal(err)
	}
	if r, err := Uninstall(context.Background(), sb.Env, false); err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	if _, err := os.Stat(filepath.Join(dir, "id")); err != nil {
		t.Errorf("the default folder was touched while another was named: %v", err)
	}
}

func exitedPID(t *testing.T) int {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

// A config folder that is a link isn't removed: that would take the link away and leave what it
// points to, a running server's record and all (from the review).
func TestUninstallLeavesALinkedFolder(t *testing.T) {
	sb, _ := uninstallSandbox(t)
	t.Setenv(clones.DirEnv, "")
	t.Setenv(brand.SessionsDirEnv, "")
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(sb.root, "elsewhere")
	write(t, filepath.Join(real, "id"), "0123456789abcdef0123456789abcdef\n")
	if err := os.MkdirAll(config, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(config, brand.Name)
	if err := os.Symlink(real, dir); err != nil {
		t.Skipf("can't make a link here: %v", err)
	}
	r, err := Uninstall(context.Background(), sb.Env, false)
	if err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	if fi, err := os.Lstat(dir); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link is gone or changed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(real, "id")); err != nil {
		t.Errorf("what the link points to was touched: %v", err)
	}
	if s := r.String(); !strings.Contains(s, "which is a link or a file rather than a folder") {
		t.Errorf("report:\n%s", s)
	}

	// The same for its sessions folder, which holds a running server's record (from the second review).
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	sessions := filepath.Join(sb.root, "sessions-elsewhere")
	if err := here.Publish(sessions, here.Session{ServerPID: os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sessions, filepath.Join(dir, "sessions")); err != nil {
		t.Fatal(err)
	}
	if r, err = Uninstall(context.Background(), sb.Env, false); err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	if fi, err := os.Lstat(filepath.Join(dir, "sessions")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the sessions link is gone or changed: %v", err)
	}
	if left, _ := here.Sessions(sessions); len(left) != 1 {
		t.Errorf("the running server's record = %+v", left)
	}
	if s := r.String(); !strings.Contains(s, "whose sessions ("+filepath.Join(dir, "sessions")+") is a link or a file") || strings.Contains(s, "Removed "+brand.Product+"'s folder") {
		t.Errorf("report:\n%s", s)
	}
}

// A clone that owns its mesh stops an uninstall until --owner-ok, and a leave there warns (#1287):
// the mesh needs that clone's keys, and the uninstall's report says the daemon's folder can go.
func TestUninstallRefusesWhereACloneOwnsItsMesh(t *testing.T) {
	sb, record := uninstallSandbox(t)
	ctx := context.Background()
	p, _ := clone(t)
	if _, err := p.RecordConsent(); err != nil {
		t.Fatal(err)
	}
	if err := clones.Add(record, clones.Clone{GitDir: p.GitDir, Name: "owned-repo"}); err != nil {
		t.Fatal(err)
	}
	sb.Env.OwnsMesh = func(gitDir string) bool { return sameEntry(gitDir, p.GitDir) }

	_, err := Uninstall(ctx, sb.Env, true)
	if err == nil || !strings.Contains(err.Error(), "owned-repo") || !strings.Contains(err.Error(), "owner transfer") || !strings.Contains(err.Error(), "--owner-ok") {
		t.Fatalf("err = %v", err)
	}
	if !p.Joined() {
		t.Fatal("a refused uninstall left the clone")
	}

	sb.Env.OwnerOK = true
	if r, err := Uninstall(ctx, sb.Env, true); err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	if p.Joined() {
		t.Error("the clone is still joined")
	}

	// A leave keeps the keys, and a join again gets everything back, so it only warns.
	if _, err := p.RecordConsent(); err != nil {
		t.Fatal(err)
	}
	r, err := Leave(ctx, sb.Env, p.Top)
	if err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	if s := r.String(); !strings.Contains(s, "owns its repo's mesh") || !strings.Contains(s, "owner transfer") {
		t.Errorf("the leave didn't warn:\n%s", s)
	}
}

// A clone's file on the record that is a link counts as a clone, wherever it points, so the files
// the clones share stay for it, and the link stays; a folder named like a clone's file doesn't
// count (#1356).
func TestRemoveRecordCountsALinkedClone(t *testing.T) {
	for _, target := range []string{"there", "missing"} {
		t.Run(target, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "clones")
			a, linked := clones.Clone{GitDir: filepath.Join(root, "a", ".git")}, clones.Clone{GitDir: filepath.Join(root, "b", ".git")}
			elsewhere := filepath.Join(root, "elsewhere")
			for _, c := range []struct {
				dir string
				c   clones.Clone
			}{{dir, a}, {elsewhere, linked}} {
				if err := clones.Add(c.dir, c.c); err != nil {
					t.Fatal(err)
				}
			}
			link := filepath.Join(dir, linked.ID()+".json")
			if err := os.Symlink(filepath.Join(elsewhere, linked.ID()+".json"), link); err != nil {
				t.Skipf("can't make a link here: %v", err)
			}
			if target == "missing" {
				if err := os.RemoveAll(elsewhere); err != nil {
					t.Fatal(err)
				}
			}
			write(t, filepath.Join(dir, clones.AllReposFile), "{}")
			write(t, filepath.Join(dir, "releases.json"), "{}")
			r, err := removeRecord(dir, map[string]clones.Clone{a.ID(): a})
			if err != nil || r.kept != 1 || !slices.Equal(r.links, []string{linked.ID() + ".json"}) {
				t.Errorf("removeRecord: %+v, %v; want the linked clone kept, and named as a link", r, err)
			}
			if !exists(filepath.Join(dir, clones.AllReposFile)) || !exists(filepath.Join(dir, "releases.json")) {
				t.Error("what the clones share went, with a linked clone on the record")
			}
			if _, err := os.Lstat(link); err != nil {
				t.Errorf("the link went: %v", err)
			}
		})
	}
	dir := filepath.Join(t.TempDir(), "clones")
	a := clones.Clone{GitDir: filepath.Join(dir, "a", ".git")}
	if err := clones.Add(dir, a); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, clones.Clone{GitDir: "/b/.git"}.ID()+".json"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, clones.AllReposFile), "{}")
	if r, err := removeRecord(dir, map[string]clones.Clone{a.ID(): a}); err != nil || r.kept != 0 || exists(filepath.Join(dir, clones.AllReposFile)) {
		t.Errorf("a folder named like a clone's file: %+v, %v; want nothing kept and the settings gone", r, err)
	}
}

// Uninstall keeps a clone whose file on the record is a link, when the clone's folder isn't there,
// says what to do about the link, and doesn't say every clone is off the record (#1356).
func TestUninstallKeepsALinkedCloneAndSaysWhatToDo(t *testing.T) {
	sb, record := uninstallSandbox(t)
	p, _ := clone(t)
	if err := clones.Add(record, clones.Clone{GitDir: p.GitDir}); err != nil {
		t.Fatal(err)
	}
	away := clones.Clone{GitDir: filepath.Join(sb.root, "unmounted", ".git")}
	elsewhere := filepath.Join(sb.root, "elsewhere")
	if err := clones.Add(elsewhere, away); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(record, away.ID()+".json")
	if err := os.Symlink(filepath.Join(elsewhere, away.ID()+".json"), link); err != nil {
		t.Skipf("can't make a link here: %v", err)
	}
	write(t, filepath.Join(record, clones.AllReposFile), "{}")
	write(t, filepath.Join(record, "releases.json"), "{}")
	r, err := Uninstall(context.Background(), sb.Env, false)
	if err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	out := r.String()
	if !strings.Contains(out, "Kept 1 clone") || !strings.Contains(out, away.ID()+".json in "+record+" isn't an ordinary file, a link most likely") || strings.Contains(out, "Took every clone off") {
		t.Errorf("report:\n%s", out)
	}
	if !exists(filepath.Join(record, clones.AllReposFile)) || !exists(filepath.Join(record, "releases.json")) {
		t.Error("what the clones share went")
	}
	if _, err := os.Lstat(link); err != nil {
		t.Errorf("the link went: %v", err)
	}
}

// Left for you doesn't say nothing reads a clone's .git/murmur: a clone that joins again while
// uninstall runs is still joined at the end, and its folder holds its consent and keys. It says to
// leave such a clone first, and still tells a mesh's owner to keep the folder (#1359).
func TestUninstallSaysWhichClonesFoldersCanGo(t *testing.T) {
	sb, record := uninstallSandbox(t)
	p, _ := clone(t)
	if err := clones.Add(record, clones.Clone{GitDir: p.GitDir}); err != nil {
		t.Fatal(err)
	}
	late, _ := clone(t) // joins as uninstall reads the record
	onReadDir(t, func(n int, dir string) ([]os.DirEntry, error) {
		if n == 1 {
			rejoin(t, dir, clones.Clone{GitDir: late.GitDir})
		}
		return os.ReadDir(dir)
	})
	r, err := Uninstall(context.Background(), sb.Env, false)
	if err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	if !Joined(late.GitDir) {
		t.Fatal("no clone is joined at the end, so this tests nothing")
	}
	s := r.String()
	for _, want := range []string{"In each clone that has left", "`" + brand.Command + " join --leave` there first", "its keys are the ownership"} {
		if !strings.Contains(s, want) {
			t.Errorf("no %q in:\n%s", want, s)
		}
	}
	if strings.Contains(s, "nothing reads any more") {
		t.Errorf("says nothing reads the clones' folders:\n%s", s)
	}
}
