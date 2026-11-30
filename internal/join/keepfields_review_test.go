package join

import (
	"path/filepath"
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
