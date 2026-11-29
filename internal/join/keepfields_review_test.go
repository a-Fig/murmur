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
			v2, map[string]string{"disabled": "true", "environment": `{"A":"b"}`, "cwd": `"/w"`, "codemode": "false", "timeout": `{"catalog":9000,"execution":9000}`}, []string{"enabled"}},
		{"2 to 1", "1.19.5", `{"mcp": {"servers": {"murmur": {"type": "local", "command": ["/old/mur"], "disabled": true, "environment": {"A": "b"}, "pool": true}}}}`,
			v1, map[string]string{"enabled": "false", "environment": `{"A":"b"}`}, []string{"pool", "disabled", "codemode"}},
		{"2 to 1, version unknown", "", `{"mcp": {"servers": {"murmur": {"type": "local", "command": ["/old/mur"], "disabled": true}}}}`,
			v1, map[string]string{"enabled": "false"}, nil},
		{"1 to 2, on", "opencode v2.2.0", `{"mcp": {"murmur": {"type": "local", "command": ["/old/mur"], "enabled": true}}}`,
			v2, map[string]string{"disabled": "false"}, nil},
		// Both shapes: OpenCode 2 takes the version 2 entry, and ignores a version 1 entry with no
		// type (#1401's re-check); the version 2 entry stays as it was.
		{"both, new says", "opencode v2.2.0", `{"mcp": {"murmur": {"enabled": false}, "servers": {"murmur": {"type": "local", "command": ["/old/mur"], "disabled": false}}}}`,
			v2, map[string]string{"disabled": "false"}, nil},
		{"both, old says", "opencode v2.2.0", `{"mcp": {"murmur": {"enabled": false}, "servers": {"murmur": {"type": "local", "command": ["/old/mur"]}}}}`,
			v2, map[string]string{"disabled": ""}, nil},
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
