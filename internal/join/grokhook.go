package join

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/a-Fig/murmur/internal/brand"
)

// Grok's hook (#225). Grok runs every file in hooks/ in its home for every project and never asks
// about them, where a project's own hooks wait for the folder to be trusted (Grok Build's hooks
// docs, read 2026-11-08). Join writes its own file there, and leaves one that isn't its own
// (isGrokHookFile). Grok takes Claude Code's payload (with the session ID as sessionId) and Claude
// Code's answers.
//
// Two events, the fewest that do the work: PostToolUse brings the notices, and Stop ends the turn
// and keeps it going with what wasn't read (#202). Not UserPromptSubmit, which Codex has: Grok
// discards what that hook prints, so notices handed to it would be marked delivered and lost. No
// matcher: Grok's is a regular expression, and none matches every tool.
//
// Grok wasn't installed on any machine this was written on, so none of it has been seen run.

// grokHookFile is the name of join's file in Grok's hooks/.
var grokHookFile = brand.MCPServer + ".json"

// grokHooks is the content of that file, running command.
func grokHooks(command string) ([]byte, error) {
	handler := []map[string]any{{"type": "command", "command": command, "timeout": codexHookTimeout}}
	doc := map[string]any{"hooks": map[string]any{
		"PostToolUse": []map[string]any{{"hooks": handler}},
		"Stop":        []map[string]any{{"hooks": handler}},
	}}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// isGrokHookFile says b is a hooks/murmur.json join wrote: grokHooks's own rendering (a BOM and
// CRLF aside) for a command of a shape agentHookCommand writes, for any path, so a file from an
// older join, or from a binary that has moved since, is join's to update. The file's content has
// been the same since Grok first got the hook (3b34f7c0) but for that command. Any other change, a
// longer timeout or a hook of the user's own, makes it the user's (#1364).
func isGrokHookFile(b []byte) bool {
	norm := bytes.ReplaceAll(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), []byte("\r\n"), []byte("\n"))
	var doc struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if json.Unmarshal(norm, &doc) != nil || len(doc.Hooks["Stop"]) != 1 || len(doc.Hooks["Stop"][0].Hooks) != 1 {
		return false
	}
	cmd := doc.Hooks["Stop"][0].Hooks[0].Command
	if !isWrittenHookCommand(cmd, "grok") {
		return false
	}
	want, err := grokHooks(cmd)
	return err == nil && bytes.Equal(norm, want)
}

// isWrittenHookCommand says cmd is `<path> hook <agent>` in one of the forms agentHookCommand writes,
// on any system, each with the path it writes there: single-quoted for sh, an absolute Unix path
// (os.Executable's, from /); and for Windows, a bare path or PowerShell's call operator with the
// path single-quoted, an absolute Windows path with backslashes (C:\…, \\server\…). The path's file
// name must be Murmur's binary (isMurBinary), so a wrapper script or a relative `mur` someone put
// there is theirs. A binary renamed (mur-dev) isn't recognized either, and another program called
// mur at such a path is.
func isWrittenHookCommand(cmd, agent string) bool {
	path, ok := strings.CutSuffix(cmd, " hook "+agent)
	if !ok || path == "" {
		return false
	}
	if ps, isPS := strings.CutPrefix(path, "& "); isPS {
		inner, ok := singleQuoted(ps)
		// A ' in the path is doubled; the curly quotes are doubled since 89d8fc31, and were left
		// before it.
		if !ok || strings.Contains(strings.ReplaceAll(inner, "''", ""), "'") {
			return false
		}
		path = strings.ReplaceAll(inner, "''", "'")
		return isWindowsAbs(path) && isMurBinary(path)
	}
	if inner, ok := singleQuoted(path); ok {
		if strings.Contains(strings.ReplaceAll(inner, `'\''`, ""), "'") {
			return false
		}
		path = strings.ReplaceAll(inner, `'\''`, "'")
		return strings.HasPrefix(path, "/") && isMurBinary(path)
	}
	return bareSafe(path) && isWindowsAbs(path) && isMurBinary(path)
}

// isWindowsAbs says p is an absolute Windows path written with backslashes, as os.Executable gives
// one there: C:\… or \\server\…, whatever system join runs on, since a file written on one may be
// read on another.
func isWindowsAbs(p string) bool {
	if strings.Contains(p, "/") {
		return false
	}
	if strings.HasPrefix(p, `\\`) {
		return true
	}
	return len(p) >= 3 && p[1] == ':' && p[2] == '\\' && (p[0] >= 'A' && p[0] <= 'Z' || p[0] >= 'a' && p[0] <= 'z')
}

// singleQuoted is s without the ' at each end, and false where s doesn't have one at each.
func singleQuoted(s string) (string, bool) {
	if len(s) < 2 || s[0] != '\'' || s[len(s)-1] != '\'' {
		return "", false
	}
	return s[1 : len(s)-1], true
}

// installGrokHook writes join's hook file in Grok home h, if it isn't there as it would write it. A
// file there that isn't join's (isGrokHookFile), or isn't a regular file, is left as it is, with a
// note: Murmur's server still runs, and the user may have made the file theirs on purpose. As Kiro's
// does (installKiroHook), a new file never replaces one made at the same moment, and an update
// checks again that the file is join's just before it replaces it.
func (e Env) installGrokHook(h agentHome) (did []string, err error) {
	path := filepath.Join(h.Dir, "hooks", grokHookFile)
	want, err := grokHooks(agentHookCommand(e.Exe, "grok"))
	if err != nil {
		return nil, err
	}
	leftAlone := func(why string) error {
		return approvalNote(path + " " + why + ", so it was left as it is. To have " + brand.Product +
			"'s hook again, delete it and run `" + brand.Command + " join`.")
	}
	existed := false
	if fi, lerr := os.Lstat(path); lerr == nil {
		if !fi.Mode().IsRegular() {
			return nil, leftAlone("isn't a regular file (a link, say)")
		}
		have, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil, fmt.Errorf("%s: %w", path, rerr)
		}
		if bytes.Equal(have, want) {
			return nil, nil
		}
		if !isGrokHookFile(have) {
			return nil, leftAlone("isn't the one " + brand.Product + " writes (it was changed, or it is another hook)")
		}
		existed = true
	} else if !errors.Is(lerr, os.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", path, lerr)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if !existed {
		err = createOwnedFile(path, want, 0o600)
	} else {
		err = writeOwnedFile(path, want, 0o600, isGrokHookFile)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return []string{h.Label + ": added " + brand.Product + "'s hook, in every project (" + path + ")"}, nil
}

// fileExists says path is there and isn't a directory.
func fileExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}
