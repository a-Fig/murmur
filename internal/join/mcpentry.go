package join

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/jsonedit"
)

// Cursor's and Kiro's mcp.json hold Murmur's server as mcpServers.murmur, which a user may have
// written first, with fields of their own (env, say). Join sets command and args on it and keeps
// every other field, as Codex's join does with a TOML table (#1199). Uninstall takes the whole entry
// out, as Codex's does with its table: left with only the user's fields it would be a server with no
// command, which Cursor and Kiro may refuse the file over. It says which fields went with it.
//
// An entry that is a remote server (a url, or a type other than stdio) isn't Murmur's to set up: a
// command added to it would leave a mixed entry, and the allow rule for the name would approve that
// server's tools (#1213). Join refuses it before it edits the file or writes any approval, and
// uninstall leaves it.
//
// OpenCode, Antigravity and Muse get the same merge through mergeServerEntry, for their own shapes
// (#1364), and refuse a remote entry as well. Their uninstalls take the whole entry out without
// listing the user's fields that went with it.

// errRemoteServer is a `murmur` entry in mcp.json that is a remote server.
var errRemoteServer = errors.New(`"mcpServers.` + brand.MCPServer + `" is a remote server (it has a url, or a type other than stdio), not a local one ` +
	brand.Command + ` can set up, so it was left alone and no allow rule was added for it; rename it or take it out of the file, then run ` +
	"`" + brand.Command + " join` again")

// isRemoteServer says an mcp.json entry is a remote server.
func isRemoteServer(entry map[string]any) bool {
	if _, ok := entry["url"]; ok {
		return true
	}
	// Cursor and Kiro read only url and type. A type left empty, or spelled in capitals, is stdio.
	t, ok := entry["type"]
	if !ok || t == nil {
		return false
	}
	s, isString := t.(string)
	return !isString || (s != "" && !strings.EqualFold(s, "stdio"))
}

// hasLocalServer says text has Murmur's entry, and it isn't a remote server.
func hasLocalServer(text string) bool {
	raw, found, err := jsonedit.GetIn(text, []string{"mcpServers", brand.MCPServer})
	if err != nil || !found {
		return false
	}
	var obj map[string]any
	return json.Unmarshal([]byte(raw), &obj) != nil || obj == nil || !isRemoteServer(obj)
}

// mergeMCPServer returns text with Murmur's server running exe with args. added is true where the
// entry is new. An entry that is there keeps every field but command and args.
func mergeMCPServer(text, exe string, args []string) (out string, changed, added bool, err error) {
	path := []string{"mcpServers", brand.MCPServer}
	raw, found, err := jsonedit.GetIn(text, path)
	if err != nil {
		return "", false, false, err
	}
	if !found {
		entry := jsonedit.New()
		entry.Set("command", exe)
		entry.Set("args", toAny(args))
		out, changed, err = jsonedit.SetIn(text, path, entry)
		return out, changed, true, err
	}
	var obj map[string]any
	if json.Unmarshal([]byte(raw), &obj) != nil || obj == nil {
		return "", false, false, fmt.Errorf(`"mcpServers.%s" isn't an object`, brand.MCPServer)
	}
	if isRemoteServer(obj) {
		return "", false, false, errRemoteServer
	}
	out = text
	for _, kv := range []struct {
		key string
		val any
	}{{"command", exe}, {"args", toAny(args)}} {
		var did bool
		if out, did, err = jsonedit.SetIn(out, append(slices.Clone(path), kv.key), kv.val); err != nil {
			return "", false, false, err
		}
		changed = changed || did
	}
	return out, changed, false, nil
}

// entryField is one field join sets on Murmur's server entry, at path inside the entry.
type entryField struct {
	path []string
	val  any
}

// mergeServerEntry is mergeMCPServer for an agent whose entry has another shape (OpenCode's,
// Antigravity's, Muse's, #1364). A new entry at path is whole; on one that is there, join sets the
// owned fields, sets each of defaults only where it is missing (OpenCode's "enabled", which a user
// turning the server off sets to false), and keeps every other field. A remote server (remote says
// which) is refused, with errRemote, before anything is changed.
func mergeServerEntry(text string, path []string, whole *jsonedit.Object, owned, defaults []entryField,
	remote func(map[string]any) bool, errRemote error) (out string, changed, added bool, err error) {
	raw, found, err := jsonedit.GetIn(text, path)
	if err != nil {
		return "", false, false, err
	}
	if !found {
		out, changed, err = jsonedit.SetIn(text, path, whole)
		return out, changed, true, err
	}
	var obj map[string]any
	if json.Unmarshal([]byte(raw), &obj) != nil || obj == nil {
		return "", false, false, fmt.Errorf("%q isn't an object", strings.Join(path, "."))
	}
	if remote(obj) {
		return "", false, false, errRemote
	}
	out = text
	for i, f := range append(slices.Clone(owned), defaults...) {
		at := append(slices.Clone(path), f.path...)
		if i >= len(owned) {
			if _, there, err := jsonedit.GetIn(out, at); err != nil {
				return "", false, false, err
			} else if there {
				continue
			}
		}
		var did bool
		if out, did, err = jsonedit.SetIn(out, at, f.val); err != nil {
			return "", false, false, err
		}
		changed = changed || did
	}
	return out, changed, false, nil
}

// remoteEntryError is Murmur's entry at path (dotted) being a remote server, which join leaves as it
// is.
type remoteEntryError struct{ path string }

func (r remoteEntryError) Error() string {
	return `"` + r.path + `" is a remote server, not a local one ` + brand.Command +
		` can set up, so it was left alone; rename it or take it out of the file, then run ` + "`" + brand.Command + " join` again"
}

// setMCPServerFile writes Murmur's server into the file at path, making the file and its directory
// where they aren't there (mergeMCPServer). added reports whether the entry was new.
func setMCPServerFile(file, exe string, args []string) (changed, added bool, err error) {
	text, err := readConfig(file)
	if err != nil {
		return false, false, err
	}
	if strings.TrimSpace(text) == "" {
		text = "{}\n"
	}
	out, changed, added, err := mergeMCPServer(text, exe, args)
	if err != nil {
		return false, false, fmt.Errorf("%s: %w", file, err)
	}
	if !changed {
		return false, false, nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return false, false, err
	}
	if err := writeJSONConfig(file, out, 0o600); err != nil {
		return false, false, err
	}
	return true, added, nil
}

// removeMCPServer returns text without Murmur's server, the whole entry, with the names of the
// user's own fields on it (all but command and args) in dropped. changed is false where the entry
// isn't there, and the error is errRemoteServer where it is a remote server, which isn't taken out.
func removeMCPServer(text string) (out string, changed bool, dropped []string, err error) {
	path := []string{"mcpServers", brand.MCPServer}
	raw, found, err := jsonedit.GetIn(text, path)
	if err != nil || !found {
		return text, false, nil, err
	}
	var obj map[string]any
	if json.Unmarshal([]byte(raw), &obj) == nil && obj != nil && isRemoteServer(obj) {
		return text, false, nil, errRemoteServer
	}
	if entry, perr := jsonedit.Parse([]byte(raw)); perr == nil {
		for _, k := range entry.Keys() {
			if k != "command" && k != "args" {
				dropped = append(dropped, k)
			}
		}
	}
	out, changed, err = jsonSteps(text, deleteStep(path...), emptyStep("mcpServers"))
	return out, changed, dropped, err
}

// droppedFieldsNote says the user's fields on Murmur's entry in path went with it.
func droppedFieldsNote(label, path string, dropped []string) string {
	return label + ": the " + brand.MCPServer + " MCP server in " + path + " had fields of yours (" + strings.Join(dropped, ", ") +
		"), which went with it"
}
