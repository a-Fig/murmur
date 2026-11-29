package join

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/a-Fig/murmur/internal/jsonedit"
)

// #1401's review: join never changes whether OpenCode runs Murmur's server, whichever files have
// an entry, in which shapes, and whatever each says.

var (
	ocV1Path = []string{"mcp", "murmur"}
	ocV2Path = []string{"mcp", "servers", "murmur"}
)

// ocEntry is the entry at path in text, nil where there is none.
func ocEntry(t *testing.T, text string, path []string) map[string]any {
	t.Helper()
	if text == "" {
		return nil
	}
	raw, found, err := jsonedit.GetIn(text, path)
	if err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	if !found {
		return nil
	}
	var e map[string]any
	if err := json.Unmarshal([]byte(raw), &e); err != nil {
		t.Fatal(err)
	}
	return e
}

// ocUses is what an OpenCode of the version v2 says makes of Murmur's server, given opencode.json
// and opencode.jsonc ("" for one that isn't there): "none", "on" or "off". It follows OpenCode's
// source (v1.19.6, v2.2.0, v2.4.3), as Opus read it for #1401. OpenCode 1 merges the version 1
// entries of .json then .jsonc key by key, and ignores version 2's. OpenCode 2 takes whole the last
// there of: .json's version 1 entry, its version 2 entry, .jsonc's version 1 entry, its version 2
// entry; a version 1 entry with no type isn't one, and one that doesn't say is on.
func ocUses(t *testing.T, v2 bool, files ...string) string {
	t.Helper()
	state := "none"
	for _, text := range files {
		if l := ocEntry(t, text, ocV1Path); l != nil && (!v2 || l["type"] != nil) {
			b, ok := l["enabled"].(bool)
			switch {
			case ok && !b:
				state = "off"
			case ok || v2 || state == "none":
				state = "on"
			}
		}
		if n := ocEntry(t, text, ocV2Path); n != nil && v2 {
			if b, _ := n["disabled"].(bool); b {
				state = "off"
			} else {
				state = "on"
			}
		}
	}
	return state
}

// ocFile is a config with a version 1 entry saying v1 and a version 2 entry saying v2: "" for none,
// "on", "off", "silent" for one that doesn't say, and for version 1 "bare", an "enabled": false
// with no type, which OpenCode 1 merges and OpenCode 2 ignores.
func ocFile(v1, v2 string) string {
	const loc = `"type": "local", "command": ["/old/mur"]`
	var mcp []string
	switch v1 {
	case "on":
		mcp = append(mcp, `"murmur": {`+loc+`, "enabled": true}`)
	case "off":
		mcp = append(mcp, `"murmur": {`+loc+`, "enabled": false}`)
	case "silent":
		mcp = append(mcp, `"murmur": {`+loc+`}`)
	case "bare":
		mcp = append(mcp, `"murmur": {"enabled": false}`)
	}
	switch v2 {
	case "on":
		mcp = append(mcp, `"servers": {"murmur": {`+loc+`, "disabled": false}}`)
	case "off":
		mcp = append(mcp, `"servers": {"murmur": {`+loc+`, "disabled": true}}`)
	case "silent":
		mcp = append(mcp, `"servers": {"murmur": {`+loc+`}}`)
	}
	if len(mcp) == 0 {
		return "{}\n"
	}
	return `{"mcp": {` + strings.Join(mcp, ", ") + "}}\n"
}

// What OpenCode makes of the server stays as it was: on, off, or, where it had none, now on. Where
// the version join learns doesn't read the entries there (a config from the other version), it is
// what the other version made of them. A version join can't learn is taken for OpenCode 1, as join
// takes it. A second join changes nothing.
func TestOpenCodeJoinKeepsOnOff(t *testing.T) {
	v1States := []string{"", "on", "off", "silent", "bare"}
	v2States := []string{"", "on", "off", "silent"}
	type layout struct{ json, jsonc string } // jsonc "" for no .jsonc
	var layouts []layout
	for _, a := range v1States {
		for _, b := range v2States {
			layouts = append(layouts, layout{ocFile(a, b), ""})
			for _, c := range v1States {
				for _, d := range v2States {
					layouts = append(layouts, layout{ocFile(a, b), ocFile(c, d)})
				}
			}
		}
	}
	failures := 0
	for _, version := range []string{"1.19.5", "opencode v2.2.0", ""} {
		v2 := strings.Contains(version, "v2")
		for _, l := range layouts {
			sb := newSandbox(t, false)
			withAgents(sb)
			withOpenCode(t, sb, version)
			jp, jcp := filepath.Join(sb.OpenCodeDir, "opencode.json"), filepath.Join(sb.OpenCodeDir, "opencode.jsonc")
			write(t, jp, l.json)
			files := func() []string {
				if l.jsonc == "" {
					return []string{read(t, jp)}
				}
				return []string{read(t, jp), read(t, jcp)}
			}
			if l.jsonc != "" {
				write(t, jcp, l.jsonc)
			}
			before := files()
			want := ocUses(t, v2, before...)
			if want == "none" {
				want = ocUses(t, !v2, before...)
			}
			if want == "none" {
				want = "on"
			}
			_, _, err := sb.registerOpenCodeAt(context.Background(), openCodeHome(sb))
			after := files()
			got := ocUses(t, v2, after...)
			if err != nil || got != want {
				failures++
				if failures <= 10 {
					t.Errorf("OpenCode %q, .json %s .jsonc %s: %s after join, want %s (err %v)\nafter: %s", version, l.json, l.jsonc, got, want, err, strings.Join(after, " | "))
				}
				continue
			}
			did, fresh, err := sb.registerOpenCodeAt(context.Background(), openCodeHome(sb))
			if again := files(); err != nil || fresh || len(did) != 0 || fmt.Sprint(again) != fmt.Sprint(after) {
				failures++
				if failures <= 10 {
					t.Errorf("OpenCode %q, .json %s .jsonc %s: a second join did %q (fresh %v, err %v)", version, l.json, l.jsonc, did, fresh, err)
				}
			}
		}
	}
	if failures > 10 {
		t.Errorf("and %d more", failures-10)
	}
}

// What OpenCode used of an entry, environment and timeout among it, still applies after join, as
// long as its version is the same.
func TestOpenCodeJoinKeepsWhatOpenCodeUsed(t *testing.T) {
	for _, c := range []struct {
		name, version, json, jsonc string
		check                      func(t *testing.T, json, jsonc string)
	}{
		{"1: the .json's, merged under the .jsonc's", "1.19.5",
			`{"mcp": {"murmur": {"type": "local", "command": ["/old/mur"], "enabled": true, "environment": {"A": "b"}, "timeout": 9000}}}`,
			`{"mcp": {"murmur": {"type": "local", "command": ["/old/mur"]}}}`,
			func(t *testing.T, json, jsonc string) {
				if value(t, json, "mcp", "murmur", "environment") != `{"A":"b"}` || value(t, json, "mcp", "murmur", "timeout") != "9000" {
					t.Errorf("opencode.json lost them:\n%s", json)
				}
			}},
		{"2: the .json's, the .jsonc having none", "opencode v2.2.0",
			`{"mcp": {"servers": {"murmur": {"type": "local", "command": ["/old/mur"], "environment": {"A": "b"}, "timeout": {"execution": 5}}}}}`, "{}\n",
			func(t *testing.T, json, jsonc string) {
				if value(t, json, "mcp", "servers", "murmur", "environment") != `{"A":"b"}` || value(t, json, "mcp", "servers", "murmur", "timeout") != `{"execution":5}` {
					t.Errorf("opencode.json lost them:\n%s", json)
				}
				if value(t, jsonc, "mcp") != "" {
					t.Errorf("opencode.jsonc got an entry, which would replace the .json's:\n%s", jsonc)
				}
			}},
		{"2: a version 1 entry it used, moved", "opencode v2.2.0",
			`{"mcp": {"murmur": {"type": "local", "command": ["/old/mur"], "environment": {"A": "b"}, "timeout": 9000, "codemode": true}}}`, "",
			func(t *testing.T, json, _ string) {
				p := []string{"mcp", "servers", "murmur"}
				if value(t, json, append(p, "environment")...) != `{"A":"b"}` || value(t, json, append(p, "timeout")...) != `{"catalog":9000,"execution":9000}` ||
					value(t, json, append(p, "codemode")...) != "true" {
					t.Errorf("the moved entry:\n%s", json)
				}
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			sb := newSandbox(t, false)
			withAgents(sb)
			withOpenCode(t, sb, c.version)
			jp, jcp := filepath.Join(sb.OpenCodeDir, "opencode.json"), filepath.Join(sb.OpenCodeDir, "opencode.jsonc")
			write(t, jp, c.json)
			if c.jsonc != "" {
				write(t, jcp, c.jsonc)
			}
			if _, _, err := sb.registerOpenCodeAt(context.Background(), openCodeHome(sb)); err != nil {
				t.Fatal(err)
			}
			jsonc := ""
			if c.jsonc != "" {
				jsonc = read(t, jcp)
			}
			c.check(t, read(t, jp), jsonc)
		})
	}
}

// A write that fails, of either file, leaves the server on or off as it was: each file is edited on
// its own, and nothing is copied from one to the other. Needs a user permissions apply to.
func TestOpenCodeFailedWriteKeepsOnOff(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("needs a user that permissions apply to")
	}
	for _, c := range []struct {
		name, version, json, jsonc string
		v2                         bool
	}{
		{"1, .json off", "1.19.5", ocFile("off", ""), ocFile("silent", ""), false},
		{"2, .json off", "opencode v2.2.0", ocFile("", "off"), ocFile("", "silent"), true},
		{"2, .jsonc's old shape off", "opencode v2.2.0", ocFile("", "on"), ocFile("off", ""), true},
	} {
		for _, readOnly := range []string{"opencode.json", "opencode.jsonc"} {
			t.Run(c.name+", "+readOnly+" can't be written", func(t *testing.T) {
				sb := newSandbox(t, false)
				withAgents(sb)
				withOpenCode(t, sb, c.version)
				ro := filepath.Join(sb.root, "readonly")
				texts := map[string]string{"opencode.json": c.json, "opencode.jsonc": c.jsonc}
				for name, text := range texts {
					p := filepath.Join(sb.OpenCodeDir, name)
					if name == readOnly {
						write(t, filepath.Join(ro, name), text)
						if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
							t.Fatal(err)
						}
						if err := os.Symlink(filepath.Join(ro, name), p); err != nil {
							t.Skipf("no symlinks: %v", err)
						}
					} else {
						write(t, p, text)
					}
				}
				if err := os.Chmod(ro, 0o555); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.Chmod(ro, 0o755) })
				want := ocUses(t, c.v2, c.json, c.jsonc)
				_, _, err := sb.registerOpenCodeAt(context.Background(), openCodeHome(sb))
				got := ocUses(t, c.v2, read(t, filepath.Join(sb.OpenCodeDir, "opencode.json")), read(t, filepath.Join(sb.OpenCodeDir, "opencode.jsonc")))
				if got != want {
					t.Errorf("%s after a failed join (err %v), want %s as before", got, err, want)
				}
			})
		}
	}
}
