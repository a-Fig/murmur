package hook

import (
	"encoding/json"
	"os"
)

// Muse Code's hook (#461). Muse takes Claude Code's hooks in its settings.json, with Claude Code's
// payload and answers (Muse 1.4.14 on Windows, 2026-11-16; docs/design/clients.md, "Muse's hook").
// Its session_id is the session's MUSE_SESSION_ID, which Murmur's MCP server registers with.
//
// Muse also runs side sessions of its own inside a turn, some after the turn's Stop. Their hooks
// carry the side session's own session_id and the real session's MUSE_SESSION_ID in the
// environment. The hook skips them: what it gave one would land in that side session's context, and
// its call after Stop would mark the session at work again.
//
// Muse gives a hook a cut-down environment, on Windows with no APPDATA, which finds the records of
// the sessions' MCP servers (here.DefaultDir), so fillUserDirs gives the hook Windows' own folders
// for the variables it lacks.

// museSessionEnv is where Muse gives what it runs the session's ID.
const museSessionEnv = "MUSE_SESSION_ID"

// museSideSession recognizes the side sessions Muse runs after Stop. On 1.4.28 (2026-12-08)
// the reminder model's PreLLMCall used the terminal's own session_id, with only its decision tool.
func museSideSession(in input) bool {
	own := os.Getenv(museSessionEnv)
	if own != "" && in.SessionID != own {
		return true
	}
	if in.Event != preLLM {
		return false
	}
	var tools []struct {
		Name string `json:"name"`
	}
	return json.Unmarshal(in.Tools, &tools) == nil && len(tools) == 1 && tools[0].Name == "submit_reminder_decision"
}
