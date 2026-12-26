package join

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/jsonedit"
)

// Antigravity is Google's agent (#650). Its home is $GEMINI_HOME, else ~/.gemini, and it reads its
// MCP servers from config/mcp_config.json there ({"mcpServers": {<name>: {command, args}}}) and its
// hooks from config/hooks.json ({<hook name>: {<event>: [handlers]}}), each for every project. All
// of this is from the documentation built into Antigravity's harness (1.4.5, read 2026-11-15).
//
// T3 Code runs it with a home of its own for each provider instance: <T3's
// userdata>/providers/antigravity/<sha256 of the instance's ID, in hex> (T3's
// resolveAntigravityInstanceDirectories, seen on T3 0.1.x). Join registers each initialized
// instance and the standalone install.
const (
	antigravityCLI = "antigravity-cli"
	antigravityACP = "antigravity-acp"
	// Uninstall removes Murmur's allow rule, including one added by hand.
	antigravityAllowRule = "mcp(" + brand.MCPServer + "/*)"
)

var antigravityAllowPath = []string{"permissions", "allow"}

// approvalNote is a tool approval rule join couldn't add, or a file of the user's it left alone
// (Grok's hook file, #1364). It is a note, not a problem: Murmur's server still runs.
type approvalNote string

func (n approvalNote) Error() string { return string(n) }

// antigravityArgs are the server's arguments in Antigravity's config.
var antigravityArgs = []string{"mcp", "--agent", "antigravity"}

// antigravityHookName is join's own entry in hooks.json, whose top-level keys name hooks.
var antigravityHookName = brand.MCPServer

// antigravityHomeOf is the home T3 runs Antigravity instance id in, given T3's settings.json, which
// is in the same userdata directory: "" where join doesn't know where T3 keeps its data.
func antigravityHomeOf(t3Settings, id string) string {
	if t3Settings == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(filepath.Dir(t3Settings), "providers", "antigravity", hex.EncodeToString(sum[:]))
}

// isT3AntigravityHome recognizes a managed GEMINI_HOME without T3's settings, by its path:
// userdata/providers/antigravity/<64 hex>, as written or through a link. Its contents say nothing:
// a plain ~/.gemini holds antigravity-acp/ too when Antigravity runs over ACP outside T3.
func isT3AntigravityHome(dir string) bool {
	if dir == "" {
		return false
	}
	if hasAntigravityInstanceLayout(dir) {
		return true
	}
	// On Windows EvalSymlinks can leave a junction as written, but Readlink reads its target.
	if target, err := os.Readlink(dir); err == nil {
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(dir), target)
		}
		dir = target
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	return hasAntigravityInstanceLayout(dir)
}

func hasAntigravityInstanceLayout(dir string) bool {
	decoded, err := hex.DecodeString(filepath.Base(dir))
	if err != nil || len(decoded) != sha256.Size {
		return false
	}
	provider := filepath.Dir(dir)
	return samePath(filepath.Base(provider), "antigravity") &&
		samePath(filepath.Base(filepath.Dir(provider)), "providers") &&
		samePath(filepath.Base(filepath.Dir(filepath.Dir(provider))), "userdata")
}

// registerAntigravityAt installs Murmur's server, hook and tool approval in h. Fresh means the
// server was just added. T3 makes its instance's home when it first runs it.
func (e Env) registerAntigravityAt(h agentHome) (did []string, fresh bool, err error) {
	if !e.hasAntigravity(h) {
		return nil, false, nil
	}
	path := filepath.Join(h.Dir, "config", "mcp_config.json")
	changed, fresh, err := setAntigravityServer(path, e.Exe)
	if err != nil {
		return nil, false, err
	}
	if changed {
		did = append(did, h.Label+": registered the "+brand.MCPServer+" MCP server for you, in every project ("+path+")")
	}
	hooks := filepath.Join(h.Dir, "config", "hooks.json")
	hooked, _, err := setJSONIn(hooks, []string{antigravityHookName}, antigravityHook(e.Exe))
	if err != nil {
		return did, fresh, err
	}
	if hooked {
		did = append(did, h.Label+": added "+brand.Product+"'s hook, in every project ("+hooks+")")
	}
	settingsDir := antigravityACP
	if !h.T3Own {
		settingsDir = antigravityCLI
		// Antigravity 1.5.13 (2026-11-20) stores approvals in the CLI or ACP app data.
		// The shared antigravity/ folder alone doesn't establish a standalone CLI install.
		if _, err := e.look("agy"); err != nil && !isDir(filepath.Join(h.Dir, settingsDir)) {
			return did, fresh, nil
		}
	}
	settings := filepath.Join(h.Dir, settingsDir, "settings.json")
	allowed, err := allowAntigravityTools(settings)
	couldnt := fmt.Sprintf("couldn't add %q to permissions.allow in %s", antigravityAllowRule, settings)
	if errors.Is(err, os.ErrPermission) {
		return did, fresh, approvalNote(couldnt + ", so " + brand.Product + "'s tools will ask before each call. Add it by hand, outside Antigravity.")
	}
	if err != nil {
		return did, fresh, approvalNote(couldnt + ": " + err.Error() + ".")
	}
	if allowed {
		did = append(did, h.Label+": allowed "+brand.Product+"'s tools ("+settings+")")
	}
	return did, fresh, err
}

// hasAntigravity says Antigravity is installed for home h.
func (e Env) hasAntigravity(h agentHome) bool {
	if h.Dir == "" || h.SkillsOnly {
		return false
	}
	if h.T3Own {
		return isDir(h.Dir)
	}
	if h.Bin != "" {
		return true
	}
	if _, err := e.look("agy"); err == nil {
		return true
	}
	return isDir(filepath.Join(h.Dir, "antigravity")) || isDir(filepath.Join(h.Dir, antigravityCLI))
}

// isAntigravityRemote says an entry in Antigravity's mcp_config.json is a remote server. Antigravity
// reads a remote server's address from serverUrl; older pages of its docs also name url and httpUrl
// (antigravity.google/docs/mcp, read 2026-11-29).
func isAntigravityRemote(entry map[string]any) bool {
	for _, k := range []string{"serverUrl", "httpUrl"} {
		if _, ok := entry[k]; ok {
			return true
		}
	}
	return isRemoteServer(entry)
}

// setAntigravityServer writes Murmur's server in the mcp_config.json at file, making the file and
// its directory where they aren't there. An entry the user already has keeps every field but
// command and args, as Cursor's does (#1364); a remote server named murmur is refused, and with it
// the hook and the approval that would follow (#1213). added is true where the entry is new.
func setAntigravityServer(file, exe string) (changed, added bool, err error) {
	b, err := readForEdit(file)
	if err != nil && !os.IsNotExist(err) {
		return false, false, err
	}
	text := string(b)
	if strings.TrimSpace(text) == "" {
		text = "{}\n"
	}
	path := []string{"mcpServers", brand.MCPServer}
	whole := jsonedit.New()
	whole.Set("command", exe)
	whole.Set("args", toAny(antigravityArgs))
	out, changed, added, err := mergeServerEntry(text, entrySpec{path: path, whole: whole,
		owned:  []entryField{{[]string{"command"}, exe}, {[]string{"args"}, toAny(antigravityArgs)}},
		remote: isAntigravityRemote, errRemote: remoteEntryError{"mcpServers." + brand.MCPServer}})
	if err != nil {
		return false, false, fmt.Errorf("%s: %w", file, err)
	}
	if !changed {
		return false, false, nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return false, false, err
	}
	if err := writeAtomic(file, []byte(out), 0o600); err != nil {
		return false, false, fmt.Errorf("%s: %w", file, err)
	}
	return true, added, nil
}

// setJSONIn sets path in the JSON file at path to v, making the file, and its directory, if they
// aren't there. Added reports whether the key was new.
func setJSONIn(file string, path []string, v any) (changed, added bool, err error) {
	b, err := readForEdit(file)
	if err != nil && !os.IsNotExist(err) {
		return false, false, err
	}
	text := string(b)
	if strings.TrimSpace(text) == "" {
		text = "{}\n"
	}
	out, changed, err := jsonedit.SetIn(text, path, v)
	if err != nil {
		return false, false, fmt.Errorf("%s: %w", file, err)
	}
	if !changed {
		return false, false, nil
	}
	if _, found, err := jsonedit.GetIn(text, path); err != nil {
		return false, false, fmt.Errorf("%s: %w", file, err)
	} else {
		added = !found
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return false, false, err
	}
	// Only once it parses, as every other JSON edit is saved (#1365).
	if err := writeJSONConfig(file, out, 0o600); err != nil {
		return false, false, err
	}
	return true, added, nil
}

// allowAntigravityTools adds Murmur's rule to the settings at path. Its own errors don't name the
// file, which the note they go in names already; an error from the file system may still.
func allowAntigravityTools(path string) (bool, error) {
	b, err := jsonedit.ReadText(resolveLinks(path))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	text := string(b)
	if strings.TrimSpace(text) == "" {
		text = "{}\n"
	}
	raw, found, err := jsonedit.GetIn(text, antigravityAllowPath)
	if err != nil {
		return false, err
	}
	if found {
		var rules []any
		if err := json.Unmarshal([]byte(raw), &rules); err != nil || rules == nil {
			return false, errors.New("permissions.allow isn't a list")
		}
		if slices.Contains(rules, any(antigravityAllowRule)) {
			return false, nil
		}
	}
	out, changed, err := jsonedit.AppendIn(text, antigravityAllowPath, antigravityAllowRule)
	if err != nil {
		return false, err
	}
	if !changed {
		return false, nil
	}
	if err := parses(out); err != nil {
		return false, err
	}
	return true, writeAtomic(path, []byte(out), 0o600)
}

// antigravityHook is join's entry in hooks.json. PreInvocation brings notices before each model
// call, and Stop ends the turn or keeps it going with what wasn't read (#202). PreToolUse and
// PostToolUse bracket shell commands for commit credit (#894), so only those two take a matcher.
func antigravityHook(exe string) *jsonedit.Object {
	handler := func(event string) []any {
		h := jsonedit.New()
		h.Set("type", "command")
		h.Set("command", antigravityHookCommand(exe, event))
		h.Set("timeout", codexHookTimeout)
		return []any{h}
	}
	o := jsonedit.New()
	o.Set("PreInvocation", handler("PreInvocation"))
	o.Set("Stop", handler("Stop"))
	for _, event := range []string{"PreToolUse", "PostToolUse"} {
		group := jsonedit.New()
		group.Set("matcher", "run_command")
		group.Set("hooks", handler(event))
		o.Set(event, []any{group})
	}
	return o
}

// antigravityHookCommand is the command line of the hook for event. Antigravity runs it with cmd /c
// on Windows and sh -c elsewhere, with the event, which its payload doesn't name, as an argument.
func antigravityHookCommand(exe, event string) string {
	args := " hook --event " + event + " antigravity"
	if event == "PreToolUse" {
		return cmdHookCommand(exe, args, `echo {"decision":"allow"}`, `printf '{"decision":"allow"}\n'`, true)
	}
	return cmdHookCommand(exe, args, "", "", true)
}

// cmdHookCommand formats a hook command line for agents that run command hooks via cmd.exe on
// Windows (such as Antigravity and Node's child_process.spawn(..., {shell: true}) in Kiro) and
// sh elsewhere. When winFallback / unixFallback are non-empty, they are appended after ` || `.
// When preferShort is true on Windows, an existing 8.3 short path is preferred over quoting; Kiro
// passes false so hooks/murmur.json stores the exact executable path recorded in settings/mcp.json.
func cmdHookCommand(exe, args, winFallback, unixFallback string, preferShort bool) string {
	if runtime.GOOS == "windows" {
		if winFallback != "" {
			args += " || " + winFallback
		}
		if bareSafe(exe) {
			return exe + args
		}
		if preferShort {
			if short := shortPath(exe); bareSafe(short) {
				return short + args
			}
		}
		quoted := cmdQuotePath(exe)
		if winFallback != "" && strings.HasPrefix(quoted, `"`) {
			// cmd /c strips the first and last quote when the command starts with one and contains
			// more quotes (like the JSON fallback), so wrap the whole command in an outer pair.
			return `"` + quoted + args + `"`
		}
		return quoted + args
	}
	if unixFallback != "" {
		args += " || " + unixFallback
	}
	return "'" + strings.ReplaceAll(exe, "'", `'\''`) + "'" + args
}

// cmdQuotePath quotes a Windows executable path for cmd.exe so spaces, metacharacters, and %VAR%
// stay literal. Paths without % use plain double quotes. When % is present, each % sits outside
// quotes as ^% and any leading bareSafe prefix (such as C:\ or \\) stays unquoted so the command
// never starts with " and avoids cmd /c's first-and-last-quote stripping across both cmd /c
// (Antigravity) and Node's cmd /d /s /c "..." (Kiro).
func cmdQuotePath(p string) string {
	if !strings.Contains(p, "%") {
		return `"` + p + `"`
	}
	parts := strings.Split(p, "%")
	for i, part := range parts {
		if part == "" {
			continue
		}
		if i == 0 {
			j := 0
			for j < len(part) && bareSafe(part[j:j+1]) {
				j++
			}
			if j > 0 {
				if j < len(part) {
					parts[i] = part[:j] + `"` + part[j:] + `"`
				}
				continue
			}
		}
		parts[i] = `"` + part + `"`
	}
	return strings.Join(parts, "^%")
}

// antigravityRemoval tells how to remove the server, hook and tool approval by hand.
func antigravityRemoval(_ Env, h agentHome) string {
	if h.SkillsOnly {
		return ""
	}
	var steps []string
	path := filepath.Join(h.Dir, "config", "mcp_config.json")
	if b, err := os.ReadFile(path); err == nil && hasLocalServer(string(b), isAntigravityRemote) {
		steps = append(steps, "delete \""+brand.MCPServer+"\" from mcpServers in "+path)
	}
	path = filepath.Join(h.Dir, "config", "hooks.json")
	if b, err := os.ReadFile(path); err == nil {
		if _, found, _ := jsonedit.GetIn(string(b), []string{antigravityHookName}); found {
			steps = append(steps, "delete \""+antigravityHookName+"\" from "+path)
		}
	}
	for _, dir := range []string{antigravityCLI, antigravityACP} {
		path := filepath.Join(h.Dir, dir, "settings.json")
		if text, err := readConfig(path); err == nil && text != "" {
			if _, found, _ := jsonedit.RemoveIn(text, antigravityAllowPath, antigravityAllowRule); found {
				steps = append(steps, "delete \""+antigravityAllowRule+"\" from permissions.allow in "+path)
			}
		}
	}
	return strings.Join(steps, "; ")
}

// unregisterAntigravityAt takes Murmur's server, hook and tool approval out of an Antigravity home.
// A remote server with Murmur's name is the user's own, and stays.
func (e Env) unregisterAntigravityAt(_ context.Context, hs []agentHome) (did, notes []string, err error) {
	h := hs[0]
	if h.SkillsOnly {
		return nil, nil, nil
	}
	var problems []error
	for _, f := range []struct {
		file   string
		steps  []func(string) (string, bool, error)
		what   string
		server bool
	}{
		{filepath.Join("config", "mcp_config.json"), []func(string) (string, bool, error){deleteStep("mcpServers", brand.MCPServer), emptyStep("mcpServers")}, "the " + brand.MCPServer + " MCP server", true},
		{filepath.Join("config", "hooks.json"), []func(string) (string, bool, error){deleteStep(antigravityHookName)}, brand.Product + "'s hook", false},
		{filepath.Join(antigravityCLI, "settings.json"), []func(string) (string, bool, error){removeAntigravityAllow}, "the rule that allowed " + brand.Product + "'s tools", false},
		{filepath.Join(antigravityACP, "settings.json"), []func(string) (string, bool, error){removeAntigravityAllow}, "the rule that allowed " + brand.Product + "'s tools", false},
	} {
		path := filepath.Join(h.Dir, f.file)
		text, err := readConfig(path)
		if err != nil || text == "" {
			if err != nil {
				problems = append(problems, err)
			}
			continue
		}
		if f.server {
			if _, remote := serverIn(text, isAntigravityRemote); remote {
				notes = append(notes, leftRemoteNote(h.Label, path))
				continue
			}
		}
		out, changed, err := jsonSteps(text, f.steps...)
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", path, err))
			continue
		}
		if !changed {
			continue
		}
		if err := writeJSONConfig(path, out, 0o600); err != nil {
			problems = append(problems, err)
			continue
		}
		did = append(did, h.Label+": removed "+f.what+" ("+path+")")
	}
	return did, notes, errors.Join(problems...)
}

func removeAntigravityAllow(text string) (string, bool, error) {
	out, removed, err := jsonedit.RemoveIn(text, antigravityAllowPath, antigravityAllowRule)
	if err != nil || !removed {
		return out, removed, err
	}
	out, _, err = jsonSteps(out, emptyStep(antigravityAllowPath...), emptyStep("permissions"))
	return out, true, err
}
