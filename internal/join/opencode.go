package join

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/jsonedit"
)

// OpenCode keeps its user config in opencode.json or opencode.jsonc in its config directory,
// ~/.config/opencode, or $XDG_CONFIG_HOME/opencode, the same place for OpenCode 1 and 2. Either may
// be JSONC, with comments and trailing commas, and people edit it by hand, so join edits it as text
// (jsonedit): one member added, replaced or taken out, every other byte left.
//
// The two versions want different shapes (opencode.ai/v1/docs and opencode.ai/v2/docs, read
// 2026-11-10; OpenCode 1.19.5 and 2.2.0 seen):
//
//   - OpenCode 1: the server is mcp.<name>, {"type": "local", "command": [...], "enabled": true},
//     and tools are allowed in the top-level "permission" object, {"murmur_*": "allow"}, where the
//     last matching key counts, so join keeps Murmur's last. 1.19.5 refuses the whole file, with
//     "V2 permissions are not supported by OpenCode V1", when it has a top-level "permissions"
//     (#388), so Murmur never connected there.
//   - OpenCode 2: the server is mcp.servers.<name>, and "codemode": false puts its tools on the
//     agent's own list, as murmur_who and so on; by default OpenCode 2 hides an MCP server's tools
//     behind one `execute` tool of its own, and the agent has to know to look. Rules are a top-level
//     "permissions" list of {"action", "resource", "effect"}, the last match counting: join keeps
//     {"action": "murmur_*", "resource": "*", "effect": "allow"} last.
//   - OpenCode 2 reads version 1's shapes too, quietly (opencode.ai/docs/migrate-v1): only
//     "codemode" is lost, so the tools sit behind `execute`. So join writes version 2's shape where
//     `opencode --version` says 2, and version 1's everywhere else, a version it can't learn
//     included: that one loads in both.
//
// Both versions install as `opencode`; OpenCode 2's npm package also installs `opencode2`, which
// 1.19.5's error names. The rest is the same for both:
//
//   - OpenCode starts one server process per server and directory, which every session there
//     shares. OpenCode 2 names the session in each call's _meta (see internal/mcpserver,
//     sharedAgent); OpenCode 1 names none, and its plugin names the process's sessions as one
//     (opencodeplugin.go). The process gets OpenCode's environment, T3CODE_CLI_PATH included when
//     T3 started OpenCode.
//   - With both opencode.json and opencode.jsonc there, OpenCode reads the .jsonc last (Codex's
//     review of #136, 2026-11-01; its source at v1.19.6, v2.2.0 and v2.4.3): a new entry and the
//     allow rule go there. How each version picks the entry it uses is at openCodeCarried.
//   - It watches its config: a server added while it runs connects within seconds, and a session
//     already open has its tools from its next turn (seen on 2.2.0).

var openCodeArgs = []string{"mcp", "--agent", "opencode"}

// openCodeShape is where Murmur's entries go in one of OpenCode's two config formats.
type openCodeShape struct {
	name   string   // what the report calls the version
	server []string // the server's path
}

var (
	openCodeV1 = openCodeShape{name: "OpenCode 1", server: []string{"mcp", brand.MCPServer}}
	openCodeV2 = openCodeShape{name: "OpenCode 2", server: []string{"mcp", "servers", brand.MCPServer}}
)

func (s openCodeShape) v2() bool { return len(s.server) == 3 }

func (s openCodeShape) other() openCodeShape {
	if s.v2() {
		return openCodeV1
	}
	return openCodeV2
}

// entry is a new entry, for a config that has none: join's fields, and the version's default.
func (s openCodeShape) entry(exe string) *jsonedit.Object {
	o := jsonedit.New()
	for _, f := range s.owned(exe) {
		o.Set(f.path[0], f.val)
	}
	if s.v2() {
		o.Set("codemode", false)
	} else {
		o.Set("enabled", true)
	}
	return o
}

// owned are the fields join sets on an entry that is there; everything else on it stays, on/off
// included (#1364).
func (s openCodeShape) owned(exe string) []entryField {
	return []entryField{{[]string{"type"}, "local"}, {[]string{"command"}, append([]any{exe}, toAny(openCodeArgs)...)}}
}

// Which entry OpenCode uses, from its source (tags v1.19.6, v2.2.0 and v2.4.3, read by Opus for
// #1401, 2026-11-29). OpenCode 1 merges the version 1 entries of opencode.json and then
// opencode.jsonc, key by key, and ignores version 2's. OpenCode 2 takes one entry whole, the last
// there of: opencode.json's version 1 entry, its version 2 entry, then opencode.jsonc's two in the
// same order. It ignores a version 1 entry with no "type", and one that doesn't say on or off is on.
//
// So join changes no entry OpenCode uses but for its own fields, and on/off stays as it was: it
// updates the entries of the shape it writes where they are; takes out the other shape's where
// that version ignores them; and moves one that version uses to its shape in its own file, saying
// the same there. Version 1 turns a server off with "enabled": false and version 2 with
// "disabled": true. "environment" and "cwd" mean the same in both; version 1's "timeout" (a
// number) is version 2's "catalog" and "execution" (opencode.ai/docs/migrate-v1); version 2 reads
// "codemode" in a version 1 entry too. The rest of a moved entry goes.
var openCodeCarried = []string{"environment", "cwd"}

// onOff is the field that says off, or on, in s.
func (s openCodeShape) onOff(off bool) entryField {
	if s.v2() {
		return entryField{[]string{"disabled"}, off}
	}
	return entryField{[]string{"enabled"}, !off}
}

// openCodeEntryIn is the entry of shape s in text, nil where there is none.
func openCodeEntryIn(text string, s openCodeShape) map[string]any {
	raw, found, err := jsonedit.GetIn(text, s.server)
	if err != nil || !found {
		return nil
	}
	var obj map[string]any
	if json.Unmarshal([]byte(raw), &obj) != nil || obj == nil {
		return map[string]any{} // there, though not an object: the merge refuses it
	}
	return obj
}

// usesOther says text has an entry of the other shape than s that could be moved to s: for
// OpenCode 2, a version 1 entry it reads, one with a "type"; for OpenCode 1, a version 2 entry.
func usesOther(text string, s openCodeShape) bool {
	e := openCodeEntryIn(text, s.other())
	return e != nil && (!s.v2() || e["type"] != nil)
}

// moved is the entry of shape s that the other shape's entry in text says the same as.
func (s openCodeShape) moved(exe, text string) *jsonedit.Object {
	o := s.entry(exe)
	old := s.other()
	raw, _, _ := jsonedit.GetIn(text, old.server)
	was, err := jsonedit.Parse([]byte(raw))
	if err != nil {
		return o
	}
	if v, ok := was.Get(old.onOff(true).path[0]); ok {
		if b, isBool := v.(bool); isBool {
			f := s.onOff(b == old.onOff(true).val)
			o.Set(f.path[0], f.val)
		}
	}
	for _, k := range openCodeCarried {
		if v, ok := was.Get(k); ok {
			o.Set(k, v)
		}
	}
	if s.v2() {
		if v, ok := was.Get("codemode"); ok {
			o.Set("codemode", v)
		}
		if v, ok := was.Get("timeout"); ok {
			if _, isObject := v.(*jsonedit.Object); !isObject {
				t := jsonedit.New()
				t.Set("catalog", v)
				t.Set("execution", v)
				o.Set("timeout", t)
			}
		}
	}
	return o
}

// isOpenCodeRemote says an OpenCode server entry is a remote one: {"type": "remote", "url": ...}.
func isOpenCodeRemote(entry map[string]any) bool {
	if _, ok := entry["url"]; ok {
		return true
	}
	t, ok := entry["type"]
	if !ok || t == nil {
		return false
	}
	s, isString := t.(string)
	return !isString || !strings.EqualFold(s, "local")
}

// openCodeRemoteAt is the error for a remote server at path in text, nil where there is none.
func openCodeRemoteAt(text string, path []string) error {
	raw, found, err := jsonedit.GetIn(text, path)
	if err != nil || !found {
		return err
	}
	var obj map[string]any
	if json.Unmarshal([]byte(raw), &obj) == nil && obj != nil && isOpenCodeRemote(obj) {
		return remoteEntryError{strings.Join(path, ".")}
	}
	return nil
}

// The allow rules: version 1's key in "permission", version 2's item in "permissions".
var (
	openCodeV1Rule = []string{"permission", brand.MCPServer + "_*"}
	openCodeV2Rule = func() *jsonedit.Object {
		r := jsonedit.New()
		r.Set("action", brand.MCPServer+"_*")
		r.Set("resource", "*")
		r.Set("effect", "allow")
		return r
	}()
)

// openCodeVersionWait is how long join waits for `opencode --version`. OpenCode answers in about a
// second; one that takes longer is a version join can't learn.
const openCodeVersionWait = 10 * time.Second

var openCodeVersionRE = regexp.MustCompile(`(\d+)\.\d+\.\d+`)

// openCodeShapeFor is the shape the OpenCode of h loads (openCodeMajorFor): version 2's from 2 on,
// version 1's otherwise, a version join can't learn included.
func (e Env) openCodeShapeFor(ctx context.Context, h agentHome) openCodeShape {
	return openCodeShapeOf(e.openCodeMajorFor(ctx, h))
}

func openCodeShapeOf(major int) openCodeShape {
	if major >= 2 {
		return openCodeV2
	}
	return openCodeV1
}

// openCodeMajorFor is the major version of the OpenCode of h, asked of its command as T3 runs it,
// else of the one on PATH (2.2.0 prints "opencode v2.2.0", 1.19.5 "1.19.5"). It is 2 where the
// only command there is opencode2, or the command is called that, and 0 where join can't learn it.
func (e Env) openCodeMajorFor(ctx context.Context, h agentHome) int {
	bin := h.Bin
	if bin == "" {
		bin, _ = e.look("opencode")
	}
	if bin == "" {
		if _, err := e.look("opencode2"); err == nil {
			return 2
		}
		return 0
	}
	if e.Run != nil {
		ctx, cancel := context.WithTimeout(ctx, openCodeVersionWait)
		defer cancel()
		if out, err := e.Run(ctx, bin, "--version"); err == nil {
			if m := openCodeVersionRE.FindStringSubmatch(out); m != nil {
				if major, _ := strconv.Atoi(m[1]); major > 0 {
					return major
				}
			}
		}
	}
	if strings.HasPrefix(strings.ToLower(filepath.Base(bin)), "opencode2") {
		return 2
	}
	return 0
}

// openCodeFile is the config file in dir join edits: opencode.jsonc if it is there, which OpenCode
// reads after opencode.json, so that what it says wins; else opencode.json, new if need be. other
// is opencode.json when both are there, "" otherwise.
func openCodeFile(dir string) (path, other string) {
	json, jsonc := filepath.Join(dir, "opencode.json"), filepath.Join(dir, "opencode.jsonc")
	switch {
	case exists(jsonc) && exists(json):
		return jsonc, json
	case exists(jsonc):
		return jsonc, ""
	}
	return json, ""
}

// registerOpenCodeAt puts Murmur's server in OpenCode's config in h, in the shape its OpenCode
// loads, and allows its tools; it also writes Murmur's plugin there, which runs its hook, in the
// shape of that version's plugins (opencodeplugin.go). OpenCode isn't touched where neither its
// command nor the directory is there.
func (e Env) registerOpenCodeAt(ctx context.Context, h agentHome) (did []string, fresh bool, err error) {
	if h.Dir == "" {
		return nil, false, nil
	}
	if !e.hasOpenCode() && h.Bin == "" && !isDir(h.Dir) {
		return nil, false, nil
	}
	major := e.openCodeMajorFor(ctx, h)
	did, fresh, err = e.registerOpenCodeConfigAt(h, openCodeShapeOf(major))
	if err != nil {
		return did, fresh, err
	}
	var want, what string
	switch {
	case major >= 2:
		want, what = openCodePlugin(e.Exe), "tells a session of its messages while it works"
	case major == 1:
		want, what = openCode1Plugin(e.Exe), "tells a session of its messages while it works, and gives it a turn when idle"
	default:
		// Each version's plugin is an error to the other, so where the version isn't known a plugin
		// join wrote stays as it is, and none is added.
		return did, fresh, nil
	}
	wrote, err := writeOpenCodePlugin(h.Dir, want)
	if wrote {
		did = append(did, h.Label+": added "+brand.Product+"'s plugin, which "+what+" ("+openCodePluginPath(h.Dir)+")")
	}
	return did, fresh || wrote, err
}

// registerOpenCodeConfigAt is registerOpenCodeAt's edit of OpenCode's config files, in shape. Each
// file is edited on its own, and on/off can't change, whichever of them is written: nothing is
// copied from one to the other (#1401's review).
func (e Env) registerOpenCodeConfigAt(h agentHome, shape openCodeShape) (did []string, fresh bool, err error) {
	path, other := openCodeFile(h.Dir)
	files := []string{path}
	if other != "" {
		files = append(files, other)
	}
	texts := make([]string, len(files))
	// An entry of shape in either file; one of the other shape that shape's version uses; any of it.
	here, used, others := false, false, false
	for i, f := range files {
		if texts[i], err = readOpenCode(f); err != nil {
			return nil, false, err
		}
		for _, s := range []openCodeShape{shape, shape.other()} {
			if err := openCodeRemoteAt(texts[i], s.server); err != nil {
				return nil, false, fmt.Errorf("%s: %w", f, err)
			}
		}
		here = here || openCodeEntryIn(texts[i], shape) != nil
		used = used || usesOther(texts[i], shape)
		others = others || openCodeEntryIn(texts[i], shape.other()) != nil
	}
	// OpenCode 2 uses the last of the entries, so a version 1 entry it reads moves in its own file.
	// OpenCode 1 ignores version 2's, so they move only where it has none of its own: an OpenCode
	// that was version 2, or a version join can't learn. Where the version uses none at all, every
	// entry of the other shape moves, saying what it said there (a version 1 entry with no type,
	// "enabled": false, that OpenCode 2 ignores, stays off), and only a config with none gets a new
	// one.
	m := openCodeMoves{used: shape.v2() || !here, all: !here && !used, add: !here && !others}
	eds := make([]openCodeEdit, len(files))
	for i := range files {
		if eds[i], err = editOpenCode(texts[i], shape, e.Exe, i == 0, m); err != nil {
			if i == 0 {
				err = fmt.Errorf("%w, so the server wasn't added", err)
			}
			return nil, false, fmt.Errorf("%s: %w", files[i], err)
		}
	}
	for i := len(files) - 1; i >= 0; i-- {
		f, ed := files[i], eds[i]
		if ed.out == texts[i] {
			continue
		}
		if err := parses(ed.out); err != nil {
			return did, fresh, fmt.Errorf("%s: %w", f, err)
		}
		if err := writeAtomic(f, []byte(ed.out), 0o644); err != nil {
			return did, fresh, fmt.Errorf("%s: %w", f, err)
		}
		if ed.moved {
			did = append(did, h.Label+": moved "+brand.Product+"'s entries in "+f+" to the shape "+shape.name+" loads")
		}
		if ed.set {
			did = append(did, h.Label+": registered the "+brand.MCPServer+" MCP server for you, in every project ("+f+")")
		}
		if ed.ruleOut {
			did = append(did, h.Label+": took "+brand.Product+"'s permission rule out of "+f+", so that the one in "+path+" comes last")
		}
		if ed.allowed {
			did = append(did, h.Label+": allowed "+brand.Product+"'s tools, so they don't ask each time ("+f+")")
		}
		fresh = fresh || ed.set || ed.moved
	}
	return did, fresh, nil
}

func (e Env) hasOpenCode() bool {
	for _, name := range []string{"opencode", "opencode2"} {
		if _, err := e.look(name); err == nil {
			return true
		}
	}
	return false
}

// readOpenCode is a config file's text, "" for one that isn't there. Anything but a regular file,
// or a link to one, is refused, and a huge one is cut short, so it doesn't parse and isn't written.
func readOpenCode(path string) (string, error) {
	b, err := jsonedit.ReadText(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	return string(b), nil
}

// parses checks an edit's result before it is written: the editors keep every other byte, and a
// slip there would leave a config OpenCode can't load at all.
func parses(text string) error {
	if _, _, err := jsonedit.GetIn(text, nil); err != nil {
		return fmt.Errorf("an edit would leave it unreadable (%w), so it was left alone", err)
	}
	return nil
}

// openCodeEdit is what editOpenCode did to a file's text.
type openCodeEdit struct {
	out     string
	set     bool // the server's entry added or changed
	moved   bool // an entry of the other shape taken out
	allowed bool // the allow rule added, or moved last
	ruleOut bool // version 1's rule taken out of the file read first
}

// openCodeMoves says which entries of the other shape editOpenCode moves to the shape it writes:
// those that shape's version uses (used), or any (all); and whether the file join writes gets a new
// entry (add).
type openCodeMoves struct{ used, all, add bool }

// editOpenCode puts Murmur's server in text in shape, and takes out the other shape's entry and
// rule. An entry of shape there gets join's own fields and keeps the rest. Where there is none, one
// of the other shape moves to it as m says (openCodeCarried), and main, the file join writes, gets
// a new one if m says so. main also gets the allow rule.
func editOpenCode(text string, shape openCodeShape, exe string, main bool, m openCodeMoves) (ed openCodeEdit, err error) {
	old := shape.other()
	ed.out = text
	switch {
	case openCodeEntryIn(text, shape) != nil:
		ed.out, ed.set, _, err = mergeServerEntry(ed.out, entrySpec{path: shape.server, whole: shape.entry(exe),
			owned: shape.owned(exe), remote: isOpenCodeRemote, errRemote: remoteEntryError{strings.Join(shape.server, ".")}})
	case openCodeEntryIn(text, old) != nil && (m.all || m.used && usesOther(text, shape)):
		ed.out, ed.set, err = jsonedit.SetIn(ed.out, shape.server, shape.moved(exe, text))
	case main && m.add:
		ed.out, ed.set, err = jsonedit.SetIn(ed.out, shape.server, shape.entry(exe))
	}
	if err != nil {
		return ed, err
	}
	// The other shape's server and rule go, and what held them if nothing else is left in it: an
	// empty "permissions" is still one OpenCode 1 refuses.
	type step func(string) (string, bool, error)
	var steps []step
	if old.v2() {
		steps = []step{
			func(t string) (string, bool, error) { return jsonedit.DeleteIn(t, old.server) },
			func(t string) (string, bool, error) { return deleteIfEmpty(t, []string{"mcp", "servers"}) },
			func(t string) (string, bool, error) {
				return jsonedit.RemoveIn(t, []string{"permissions"}, openCodeV2Rule)
			},
			func(t string) (string, bool, error) { return deleteIfEmpty(t, []string{"permissions"}) },
		}
	} else {
		steps = []step{
			func(t string) (string, bool, error) { return jsonedit.DeleteIn(t, old.server) },
			func(t string) (string, bool, error) { return jsonedit.DeleteIn(t, openCodeV1Rule) },
			func(t string) (string, bool, error) { return deleteIfEmpty(t, []string{"permission"}) },
		}
	}
	for _, s := range steps {
		var did bool
		if ed.out, did, err = s(ed.out); err != nil {
			return ed, err
		}
		ed.moved = ed.moved || did
	}
	if !main {
		// OpenCode 1 merges "permission" keeping each key where the file read first has it, so a
		// "murmur_*" there would stay ahead of a "*" after it, wherever join puts its own: it goes
		// (Sol's second review of #396; OpenCode's config.ts and remeda's mergeDeep, 1.19.5).
		if !shape.v2() {
			for _, s := range []step{
				func(t string) (string, bool, error) { return jsonedit.DeleteIn(t, openCodeV1Rule) },
				func(t string) (string, bool, error) { return deleteIfEmpty(t, []string{"permission"}) },
			} {
				var did bool
				if ed.out, did, err = s(ed.out); err != nil {
					return ed, err
				}
				ed.ruleOut = ed.ruleOut || did
			}
		}
		return ed, nil
	}
	if shape.v2() {
		ed.out, ed.allowed, err = jsonedit.AppendIn(ed.out, []string{"permissions"}, openCodeV2Rule)
		return ed, err
	}
	// Version 1's "permission" may be one word for every tool. "allow" needs no rule; any other is
	// made the object that says the same, "*" first, so that Murmur's key after it counts.
	raw, found, err := jsonedit.GetIn(ed.out, []string{"permission"})
	if err != nil {
		return ed, err
	}
	var word string
	if found && json.Unmarshal([]byte(raw), &word) == nil {
		if word == "allow" {
			return ed, nil
		}
		o := jsonedit.New()
		o.Set("*", word)
		o.Set(openCodeV1Rule[1], "allow")
		ed.out, ed.allowed, err = jsonedit.SetIn(ed.out, []string{"permission"}, o)
		return ed, err
	}
	ed.out, ed.allowed, err = jsonedit.SetLastIn(ed.out, openCodeV1Rule, "allow")
	return ed, err
}

// deleteIfEmpty takes out the object or list at path if there is nothing in it.
func deleteIfEmpty(text string, path []string) (string, bool, error) {
	raw, found, err := jsonedit.GetIn(text, path)
	if err != nil || !found {
		return text, false, nil // not there, or under something that isn't an object: nothing to do
	}
	var v any
	if json.Unmarshal([]byte(raw), &v) != nil {
		return text, false, nil
	}
	switch v := v.(type) {
	case map[string]any:
		if len(v) > 0 {
			return text, false, nil
		}
	case []any:
		if len(v) > 0 {
			return text, false, nil
		}
	default:
		return text, false, nil
	}
	return jsonedit.DeleteIn(text, path)
}

// openCodeRemoval names Murmur's entries, of either shape, in each of the two files (Codex's second
// review of #136: join keeps an entry in each when both are there).
func openCodeRemoval(_ Env, h agentHome) string {
	var steps []string
	for _, name := range []string{"opencode.json", "opencode.jsonc"} {
		path := filepath.Join(h.Dir, name)
		text, err := readOpenCode(path)
		if err != nil || text == "" {
			continue
		}
		var what []string
		if _, found, _ := jsonedit.GetIn(text, openCodeV2.server); found {
			what = append(what, "\""+brand.MCPServer+"\" from mcp.servers")
		}
		if _, found, _ := jsonedit.GetIn(text, openCodeV1.server); found {
			what = append(what, "\""+brand.MCPServer+"\" from mcp")
		}
		// The rule is in the file join writes, and the server may be in the other (#1401's re-check).
		if _, removed, _ := jsonedit.RemoveIn(text, []string{"permissions"}, openCodeV2Rule); removed {
			what = append(what, "the "+brand.MCPServer+"_* rule from permissions")
		}
		if _, found, _ := jsonedit.GetIn(text, openCodeV1Rule); found {
			what = append(what, "\""+openCodeV1Rule[1]+"\" from permission")
		}
		if len(what) == 0 {
			continue
		}
		steps = append(steps, "delete "+strings.Join(what, ", ")+" in "+path)
	}
	if path := openCodePluginPath(h.Dir); exists(path) {
		steps = append(steps, "delete "+path)
	}
	return strings.Join(steps, "; ")
}

func toAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}
