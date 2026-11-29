package join

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// #1364: OpenCode's, Antigravity's and Muse's joins set their own fields on a Murmur entry the
// user already has and keep the rest, as Cursor's and Kiro's do (#1199); a remote server named
// murmur is left alone (#1213); and Grok's join leaves a hook file that isn't its own, with a note.

func TestOpenCodeJoinKeepsTheUsersFieldsOnItsServer(t *testing.T) {
	for _, tc := range []struct {
		version, before string
		server          []string
		want            map[string]string // field: value as plain JSON
	}{
		{"1.19.5", `{"mcp": {"murmur": {"type": "local", "command": ["/old/mur", "mcp"], "enabled": false, "timeout": 9000, "environment": {"A": "b"}}}}`,
			[]string{"mcp", "murmur"}, map[string]string{"enabled": "false", "timeout": "9000", "environment": `{"A":"b"}`, "type": `"local"`}},
		{"opencode v2.2.0", "{\n  // mine\n  \"mcp\": {\"servers\": {\"murmur\": {\"command\": [\"/old/mur\"], \"disabled\": true, \"codemode\": true,},},},\n}\n",
			[]string{"mcp", "servers", "murmur"}, map[string]string{"disabled": "true", "codemode": "true", "type": `"local"`}},
	} {
		t.Run(tc.version, func(t *testing.T) {
			sb := newSandbox(t, false)
			withAgents(sb)
			withOpenCode(t, sb, tc.version)
			path := filepath.Join(sb.OpenCodeDir, "opencode.json")
			write(t, path, tc.before)
			h := openCodeHome(sb)
			if _, _, err := sb.registerOpenCodeAt(context.Background(), h); err != nil {
				t.Fatal(err)
			}
			got := read(t, path)
			cmd := `["` + strings.ReplaceAll(sb.Exe, `\`, `\\`) + `","mcp","--agent","opencode"]`
			if v := value(t, got, append(tc.server, "command")...); v != cmd {
				t.Errorf("command: %s, want %s", v, cmd)
			}
			for field, want := range tc.want {
				if v := value(t, got, append(tc.server, field)...); v != want {
					t.Errorf("%s: %s, want the user's %s\n%s", field, v, want, got)
				}
			}
			if did, fresh, err := sb.registerOpenCodeAt(context.Background(), h); err != nil || fresh || len(did) != 0 || read(t, path) != got {
				t.Errorf("second join: did=%q fresh=%v err=%v", did, fresh, err)
			}
			if _, _, err := sb.unregisterOpenCodeAt(context.Background(), []agentHome{h}); err != nil {
				t.Fatal(err)
			}
			if v := value(t, read(t, path), tc.server...); v != "" {
				t.Errorf("after uninstall the entry is %s", v)
			}
		})
	}
}

func TestOpenCodeJoinLeavesARemoteEntryAlone(t *testing.T) {
	for _, body := range []string{
		`{"mcp": {"murmur": {"type": "remote", "url": "https://example.com/mcp", "enabled": true}}}`,
		`{"mcp": {"servers": {"murmur": {"url": "https://example.com/mcp"}}}}`,
	} {
		sb := newSandbox(t, false)
		withAgents(sb)
		withOpenCode(t, sb, "1.19.5")
		path := filepath.Join(sb.OpenCodeDir, "opencode.json")
		write(t, path, body)
		did, fresh, err := sb.registerOpenCodeAt(context.Background(), openCodeHome(sb))
		if err == nil || !strings.Contains(err.Error(), "remote") || !strings.Contains(err.Error(), path) || fresh || len(did) != 0 {
			t.Errorf("%s: did=%q fresh=%v err=%v, want a refusal that names the file", body, did, fresh, err)
		}
		if read(t, path) != body {
			t.Errorf("opencode.json was changed:\n%s", read(t, path))
		}
	}
}

func antigravityHome(t *testing.T, sb *sandbox) agentHome {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(sb.GeminiHome, "antigravity"), 0o755); err != nil {
		t.Fatal(err)
	}
	return sb.defaultHome(agents[agentIndex("antigravity")])
}

func TestAntigravityJoinKeepsTheUsersFieldsOnItsServer(t *testing.T) {
	sb := newSandbox(t, false)
	withAgents(sb)
	h := antigravityHome(t, sb)
	path := filepath.Join(sb.GeminiHome, "config", "mcp_config.json")
	write(t, path, `{"mcpServers": {"murmur": {"command": "/old/mur", "args": ["mcp"], "env": {"MUR_DEBUG": "1"}, "disabled": true}, "docs": {"serverUrl": "https://example.com/mcp"}}}`)

	if _, fresh, err := sb.registerAntigravityAt(h); err != nil || fresh {
		t.Fatalf("fresh=%v err=%v", fresh, err)
	}
	entry := serverEntry(t, path)
	if entry["command"] != sb.Exe || envOf(entry)["MUR_DEBUG"] != "1" || entry["disabled"] != true {
		t.Errorf("after join, the entry is %v, want join's command and the user's env and disabled", entry)
	}
	got := read(t, path)
	if did, fresh, err := sb.registerAntigravityAt(h); err != nil || fresh || len(did) != 0 || read(t, path) != got {
		t.Errorf("second join: did=%q fresh=%v err=%v", did, fresh, err)
	}
	if _, _, err := sb.unregisterAntigravityAt(context.Background(), []agentHome{h}); err != nil {
		t.Fatal(err)
	}
	if entry := serverEntry(t, path); entry != nil || !strings.Contains(read(t, path), `"docs"`) {
		t.Errorf("after uninstall:\n%s", read(t, path))
	}
}

func TestAntigravityJoinLeavesARemoteEntryAlone(t *testing.T) {
	for _, field := range []string{"serverUrl", "httpUrl", "url"} {
		t.Run(field, func(t *testing.T) {
			sb := newSandbox(t, false)
			withAgents(sb)
			h := antigravityHome(t, sb)
			path := filepath.Join(sb.GeminiHome, "config", "mcp_config.json")
			body := `{"mcpServers": {"murmur": {"` + field + `": "https://example.com/mcp", "headers": {"A": "b"}}}}`
			write(t, path, body)
			did, fresh, err := sb.registerAntigravityAt(h)
			if err == nil || !strings.Contains(err.Error(), "remote") || !strings.Contains(err.Error(), path) || fresh || len(did) != 0 {
				t.Errorf("did=%q fresh=%v err=%v, want a refusal that names the file", did, fresh, err)
			}
			if read(t, path) != body {
				t.Errorf("mcp_config.json was changed:\n%s", read(t, path))
			}
			if exists(filepath.Join(sb.GeminiHome, "config", "hooks.json")) {
				t.Error("a hook was written beside the remote server")
			}
		})
	}
}

func TestMuseJoinKeepsTheUsersFieldsOnItsServer(t *testing.T) {
	sb := newSandbox(t, false)
	withAgents(sb)
	h := sb.defaultHome(agents[agentIndex("muse")])
	path := filepath.Join(sb.MuseDir, "settings.json")
	write(t, path, `{"schema_version": 1, "mcpServers": {"murmur": {"command": "/old/mur", "args": ["mcp"], "env": {"MINE": "1", "T3CODE_HOME": "wrong"}, "mode": "required", "timeout": 5}}}`)

	if _, _, err := sb.registerMuseAt(h); err != nil {
		t.Fatal(err)
	}
	entry := serverEntry(t, path)
	env := envOf(entry)
	if entry["command"] != sb.Exe || entry["mode"] != "optional" || entry["timeout"] != float64(5) {
		t.Errorf("after join, the entry is %v, want join's command and mode, and the user's timeout", entry)
	}
	if env["MINE"] != "1" || env["T3CODE_HOME"] != "${T3CODE_HOME:-}" || env[t3CLIEnv] != "${"+t3CLIEnv+":-}" {
		t.Errorf("env is %v, want the user's MINE beside join's variables", env)
	}
	got := read(t, path)
	if _, fresh, err := sb.registerMuseAt(h); err != nil || fresh || read(t, path) != got {
		t.Errorf("second join: fresh=%v err=%v", fresh, err)
	}
	if _, _, err := sb.unregisterMuseAt(context.Background(), []agentHome{h}); err != nil {
		t.Fatal(err)
	}
	if entry := serverEntry(t, path); entry != nil {
		t.Errorf("after uninstall the entry is %v", entry)
	}
}

func TestMuseJoinLeavesARemoteEntryAlone(t *testing.T) {
	sb := newSandbox(t, false)
	withAgents(sb)
	path := filepath.Join(sb.MuseDir, "settings.json")
	body := `{"schema_version": 1, "mcpServers": {"murmur": {"url": "https://example.com/mcp"}}}`
	write(t, path, body)
	did, fresh, err := sb.registerMuseAt(sb.defaultHome(agents[agentIndex("muse")]))
	if err == nil || !strings.Contains(err.Error(), "remote") || fresh || len(did) != 0 || read(t, path) != body {
		t.Errorf("did=%q fresh=%v err=%v\n%s", did, fresh, err, read(t, path))
	}
}

// grokHookPath is join's hook file in the sandbox's Grok home.
func grokHookPath(sb *sandbox) string { return filepath.Join(sb.GrokHome, "hooks", grokHookFile) }

func mustGrokHooks(t *testing.T, command string) string {
	t.Helper()
	b, err := grokHooks(command)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A hook file an older join wrote, for a binary somewhere else, is join's: it is updated, and
// uninstall still takes out what join writes.
func TestGrokJoinUpdatesItsOwnHookFile(t *testing.T) {
	sb := newSandbox(t, false)
	withAgents(sb)
	h := sb.defaultHome(agents[agentIndex("grok")])
	path := grokHookPath(sb)
	write(t, path, mustGrokHooks(t, agentHookCommand(filepath.Join(sb.root, "old place", "mur"), "grok")))

	did, err := sb.installGrokHook(h)
	if err != nil || len(did) != 1 {
		t.Fatalf("did=%q err=%v", did, err)
	}
	if want := mustGrokHooks(t, agentHookCommand(sb.Exe, "grok")); read(t, path) != want {
		t.Errorf("the hook file:\n%s\nwant:\n%s", read(t, path), want)
	}
	if did, err := sb.installGrokHook(h); err != nil || len(did) != 0 {
		t.Errorf("second join: did=%q err=%v", did, err)
	}
	did, _, err = sb.unregisterGrokAt(context.Background(), []agentHome{h})
	if err != nil || exists(path) || !strings.Contains(strings.Join(did, "\n"), "hook") {
		t.Errorf("uninstall: did=%q err=%v exists=%v", did, err, exists(path))
	}
}

// A hook file that isn't join's, a longer timeout edited in or a hook of the user's own, is left as
// it is, with a note that names it; Grok's config still gets the server.
func TestGrokJoinLeavesAHookFileThatIsntJoins(t *testing.T) {
	ours := func(t *testing.T, sb *sandbox) string { return mustGrokHooks(t, agentHookCommand(sb.Exe, "grok")) }
	for name, body := range map[string]func(*testing.T, *sandbox) string{
		"longer timeout": func(t *testing.T, sb *sandbox) string {
			return strings.ReplaceAll(ours(t, sb), `"timeout": 30`, `"timeout": 120`)
		},
		"another hook": func(t *testing.T, sb *sandbox) string {
			return strings.Replace(ours(t, sb), `"Stop": [`, `"PreToolUse": [{"hooks": [{"type": "command", "command": "lint"}]}], "Stop": [`, 1)
		},
		"wrapped command": func(t *testing.T, sb *sandbox) string {
			return mustGrokHooks(t, "nice "+agentHookCommand(sb.Exe, "grok"))
		},
		"not JSON": func(*testing.T, *sandbox) string { return "mine\n" },
		// Opus's review of 5f12538b: commands of a shape join writes, but not join's.
		"mur on PATH": func(t *testing.T, _ *sandbox) string { return mustGrokHooks(t, "mur hook grok") },
		"a wrapper": func(t *testing.T, _ *sandbox) string {
			return mustGrokHooks(t, `'/home/me/bin/mur-with-logging.sh' hook grok`)
		},
		"a cmd wrapper": func(t *testing.T, _ *sandbox) string { return mustGrokHooks(t, "wrapper.cmd hook grok") },
		"a renamed build": func(t *testing.T, sb *sandbox) string {
			return mustGrokHooks(t, agentHookCommand(filepath.Join(sb.root, "bin", "mur-dev"), "grok"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			sb := newSandbox(t, false)
			withAgents(sb)
			h := sb.defaultHome(agents[agentIndex("grok")])
			path := grokHookPath(sb)
			before := body(t, sb)
			write(t, path, before)

			did, fresh, err := sb.registerGrokAt(h)
			var note approvalNote
			if !errors.As(err, &note) || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "left as it is") {
				t.Errorf("err=%v, want a note that names the hook file", err)
			}
			if !fresh || !strings.Contains(strings.Join(did, "\n"), "registered") {
				t.Errorf("the server wasn't registered: did=%q fresh=%v", did, fresh)
			}
			if read(t, path) != before {
				t.Errorf("the hook file was changed:\n%s", read(t, path))
			}
		})
	}
}

func TestGrokJoinLeavesALinkedHookFile(t *testing.T) {
	sb := newSandbox(t, false)
	withAgents(sb)
	h := sb.defaultHome(agents[agentIndex("grok")])
	target := filepath.Join(sb.root, "elsewhere.json")
	write(t, target, mustGrokHooks(t, agentHookCommand(filepath.Join(sb.root, "old", "mur"), "grok")))
	path := grokHookPath(sb)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	before := read(t, target)
	did, err := sb.installGrokHook(h)
	var note approvalNote
	if !errors.As(err, &note) || len(did) != 0 {
		t.Errorf("did=%q err=%v, want a note", did, err)
	}
	if fi, lerr := os.Lstat(path); lerr != nil || fi.Mode()&os.ModeSymlink == 0 || read(t, target) != before {
		t.Errorf("the link or its file was changed")
	}
}
