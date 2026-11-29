package join

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// What Opus's review of 5f12538b (#1401) found in #1364's joins.

// Finding 1: Muse drops every server when one has both "required" and the "mode" join sets, so join
// takes "required" out, whether it was there alone or beside a mode. The entry's other fields stay.
func TestMuseJoinTakesOutRequired(t *testing.T) {
	for name, entry := range map[string]string{
		"required alone": `{"command": "/old/mur", "args": ["mcp"], "required": true, "timeout": 5}`,
		"both":           `{"command": "/old/mur", "args": ["mcp"], "required": false, "mode": "optional", "timeout": 5}`,
	} {
		t.Run(name, func(t *testing.T) {
			sb := newSandbox(t, false)
			withAgents(sb)
			path := filepath.Join(sb.MuseDir, "settings.json")
			write(t, path, `{"schema_version": 1, "mcpServers": {"murmur": `+entry+`}}`)
			if _, _, err := sb.registerMuseAt(sb.defaultHome(agents[agentIndex("muse")])); err != nil {
				t.Fatal(err)
			}
			got := serverEntry(t, path)
			if _, there := got["required"]; there || got["mode"] != "optional" || got["timeout"] != float64(5) {
				t.Errorf("the entry is %v, want mode and no required, and the user's timeout", got)
			}
		})
	}
}

// Finding 5: a null env is filled in, as a missing one is; a null entry is refused, as Cursor's and
// Kiro's are, and left.
func TestMuseJoinWithNulls(t *testing.T) {
	sb := newSandbox(t, false)
	withAgents(sb)
	h := sb.defaultHome(agents[agentIndex("muse")])
	path := filepath.Join(sb.MuseDir, "settings.json")
	write(t, path, `{"schema_version": 1, "mcpServers": {"murmur": {"command": "/old/mur", "env": null}}}`)
	if _, _, err := sb.registerMuseAt(h); err != nil {
		t.Fatal(err)
	}
	if env := envOf(serverEntry(t, path)); env[t3CLIEnv] != "${"+t3CLIEnv+":-}" {
		t.Errorf("env is %v, want join's variables", env)
	}
	null := `{"schema_version": 1, "mcpServers": {"murmur": null}}`
	write(t, path, null)
	if _, _, err := sb.registerMuseAt(h); err == nil || !strings.Contains(err.Error(), "isn't an object") || read(t, path) != null {
		t.Errorf("a null entry: err %v\n%s", err, read(t, path))
	}
}

// Finding 2: an entry moved from one of OpenCode's shapes to the other stays off when the user
// turned it off, in the field the new shape reads, and keeps the fields both shapes read the same.
func TestOpenCodeShapeMoveKeepsTheServerOff(t *testing.T) {
	v1, v2 := []string{"mcp", "murmur"}, []string{"mcp", "servers", "murmur"}
	for _, c := range []struct {
		name, version, before string
		server                []string
		want                  map[string]string
		gone                  []string
	}{
		{"1 to 2", "opencode v2.2.0", `{"mcp": {"murmur": {"type": "local", "command": ["/old/mur"], "enabled": false, "environment": {"A": "b"}, "cwd": "/w", "timeout": 9000}}}`,
			v2, map[string]string{"disabled": "true", "environment": `{"A":"b"}`, "cwd": `"/w"`, "codemode": "false"}, []string{"timeout", "enabled"}},
		{"2 to 1", "1.19.5", `{"mcp": {"servers": {"murmur": {"type": "local", "command": ["/old/mur"], "disabled": true, "environment": {"A": "b"}, "pool": true}}}}`,
			v1, map[string]string{"enabled": "false", "environment": `{"A":"b"}`}, []string{"pool", "disabled", "codemode"}},
		{"2 to 1, version unknown", "", `{"mcp": {"servers": {"murmur": {"type": "local", "command": ["/old/mur"], "disabled": true}}}}`,
			v1, map[string]string{"enabled": "false"}, nil},
		{"1 to 2, on", "opencode v2.2.0", `{"mcp": {"murmur": {"type": "local", "command": ["/old/mur"], "enabled": true}}}`,
			v2, map[string]string{"disabled": "false"}, nil},
		// Both shapes: the one join writes says; where it doesn't, the other's does.
		{"both, new says", "opencode v2.2.0", `{"mcp": {"murmur": {"enabled": false}, "servers": {"murmur": {"type": "local", "command": ["/old/mur"], "disabled": false}}}}`,
			v2, map[string]string{"disabled": "false"}, nil},
		{"both, old says", "opencode v2.2.0", `{"mcp": {"murmur": {"enabled": false}, "servers": {"murmur": {"type": "local", "command": ["/old/mur"]}}}}`,
			v2, map[string]string{"disabled": "true"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			sb := newSandbox(t, false)
			withAgents(sb)
			withOpenCode(t, sb, c.version)
			path := filepath.Join(sb.OpenCodeDir, "opencode.json")
			write(t, path, c.before)
			if _, _, err := sb.registerOpenCodeAt(context.Background(), openCodeHome(sb)); err != nil {
				t.Fatal(err)
			}
			got := read(t, path)
			for field, want := range c.want {
				if v := value(t, got, append(slices.Clone(c.server), field)...); v != want {
					t.Errorf("%s: %s, want %s\n%s", field, v, want, got)
				}
			}
			for _, field := range c.gone {
				if v := value(t, got, append(slices.Clone(c.server), field)...); v != "" {
					t.Errorf("%s is there (%s), want it gone\n%s", field, v, got)
				}
			}
			old := v2
			if len(c.server) == 3 {
				old = v1
			}
			if v := value(t, got, old...); v != "" {
				t.Errorf("the other shape's entry is still there: %s", v)
			}
		})
	}
}

// Finding 3: with both opencode.json and opencode.jsonc, a server turned off in either stays off
// once OpenCode merges them. OpenCode reads the .jsonc last, so it wins where it says; the entry in
// opencode.json is still made join's whole, and the off goes in the .jsonc.
func TestOpenCodeBothFilesKeepTheServerOff(t *testing.T) {
	v1, v2 := []string{"mcp", "murmur"}, []string{"mcp", "servers", "murmur"}
	const v2Off = `{"mcp": {"servers": {"murmur": {"type": "local", "command": ["/old/mur"], "disabled": true}}}}`
	const v1Off = `{"mcp": {"murmur": {"type": "local", "command": ["/old/mur"], "enabled": false}}}`
	for _, c := range []struct {
		name, version, json, jsonc string
		server                     []string
		off                        bool
	}{
		{"2, .jsonc has none", "opencode v2.2.0", v2Off, "{\n  // mine\n}\n", v2, true},
		{"2, .jsonc's doesn't say", "opencode v2.2.0", v2Off, `{"mcp": {"servers": {"murmur": {"type": "local", "command": ["/old/mur"], "cwd": "/w"}}}}`, v2, true},
		{"2, .jsonc says on", "opencode v2.2.0", v2Off, `{"mcp": {"servers": {"murmur": {"type": "local", "command": ["/old/mur"], "disabled": false}}}}`, v2, false},
		{"1, .jsonc has none", "1.19.5", v1Off, "{\n  // mine\n}\n", v1, true},
		{"1, .jsonc's doesn't say", "1.19.5", v1Off, `{"mcp": {"murmur": {"type": "local", "command": ["/old/mur"], "cwd": "/w"}}}`, v1, true},
		{"1, the .json's in 2's shape", "1.19.5", v2Off, "{}\n", v1, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			sb := newSandbox(t, false)
			withAgents(sb)
			withOpenCode(t, sb, c.version)
			jsonPath, jsoncPath := filepath.Join(sb.OpenCodeDir, "opencode.json"), filepath.Join(sb.OpenCodeDir, "opencode.jsonc")
			write(t, jsonPath, c.json)
			write(t, jsoncPath, c.jsonc)
			if _, _, err := sb.registerOpenCodeAt(context.Background(), openCodeHome(sb)); err != nil {
				t.Fatal(err)
			}
			if got := mergedOpenCodeOff(t, read(t, jsonPath), read(t, jsoncPath), c.server); got != c.off {
				t.Errorf("after OpenCode merges the files the server is off=%v, want %v\n.json:\n%s\n.jsonc:\n%s",
					got, c.off, read(t, jsonPath), read(t, jsoncPath))
			}
			// opencode.json's entry is still join's whole, with no off of its own (#136's review).
			if v := value(t, read(t, jsonPath), c.server...); strings.Contains(v, "/old/mur") || strings.Contains(v, `"disabled":true`) {
				t.Errorf("opencode.json keeps the stale entry: %s", v)
			}
		})
	}
}

// mergedOpenCodeOff is whether the server is off once OpenCode merges opencode.json and then
// opencode.jsonc over it: version 1 merges the two entries key by key (remeda's mergeDeep), and
// version 2 takes the .jsonc's entry whole where it has one (opencode.ai/docs/mcp-servers). Either
// way a key the .jsonc's entry has wins.
func mergedOpenCodeOff(t *testing.T, json, jsonc string, server []string) bool {
	t.Helper()
	key, offWhen := "enabled", "false"
	if len(server) == 3 {
		key, offWhen = "disabled", "true"
	}
	if v := value(t, jsonc, append(slices.Clone(server), key)...); v != "" {
		return v == offWhen
	}
	if len(server) == 3 && value(t, jsonc, server...) != "" {
		return false // version 2: the .jsonc's entry, whole, doesn't say, so the server is on
	}
	return value(t, json, append(slices.Clone(server), key)...) == offWhen
}
