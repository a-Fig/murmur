// This file is the tools as clients see them: their names, descriptions and input schemas, and
// the handler each one runs.

package mcpserver

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/proto"
	"github.com/a-Fig/murmur/internal/view"
)

// stringList is a tool argument that holds a list of strings. A harness may send it as a
// string instead of an array (Muse sends the JSON array written into a string,
// #698), and the SDK validates arguments against the tool's schema before the handler
// runs, so the affected tools carry a schema that lets a string through (listArgSchema)
// and this type does the parsing the validation cannot: a JSON array in the string, or
// values separated by commas, or one value, parsed as recipients parses send's to.
type stringList []string

func (l *stringList) UnmarshalJSON(b []byte) error {
	var arr []string
	if err := json.Unmarshal(b, &arr); err == nil {
		*l = arr
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*l = recipients(s)
	return nil
}

// pathList is a tool argument that holds send's files. As stringList, but a path may
// hold a comma, so a string that is not a JSON array is one path, never values to split.
type pathList []string

func (l *pathList) UnmarshalJSON(b []byte) error {
	var arr []string
	if err := json.Unmarshal(b, &arr); err == nil {
		*l = arr
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	if t := strings.TrimSpace(s); strings.HasPrefix(t, "[") && json.Unmarshal([]byte(t), &arr) == nil {
		*l = arr
	} else if s != "" {
		*l = pathList{s}
	}
	return nil
}

// listArgSchema is the schema of a stringList or pathList argument: an array of strings,
// or the same list as a string, or null, which the generated schema allowed and the
// types above read as no list. The description stays the argument's own, so an agent
// reading the tools learns both shapes from it.
func listArgSchema(description string) *jsonschema.Schema {
	return &jsonschema.Schema{
		Description: description,
		AnyOf: []*jsonschema.Schema{
			{Type: "array", Items: &jsonschema.Schema{Type: "string"}},
			{Type: "string"},
			{Type: "null"},
		},
	}
}

// objectSchema is an input schema that refuses any property it doesn't name, as the
// generated schemas do: a typo in an argument is an error, not quietly dropped.
func objectSchema(properties map[string]*jsonschema.Schema, required ...string) *jsonschema.Schema {
	return &jsonschema.Schema{
		Type:                 "object",
		Properties:           properties,
		Required:             required,
		AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}},
	}
}

type (
	noInput struct{}
	// who, tags and send name their argument descriptions in their tools' schemas (see
	// tools), not here, so the two can't drift apart (#700 review).
	whoIn struct {
		Tags stringList `json:"tags,omitempty"`
	}
	tagsIn struct {
		Add    stringList `json:"add,omitempty"`
		Remove stringList `json:"remove,omitempty"`
		For    stringList `json:"for,omitempty"`
	}
	muteIn struct {
		Name   string `json:"name,omitempty" jsonschema:"session name to mute (such as quiet-otter, from who); omit to list muted sessions"`
		Unmute bool   `json:"unmute,omitempty" jsonschema:"set true to unmute the named session"`
	}
	statusIn struct {
		Doing string `json:"doing" jsonschema:"one-line summary of what you are working on now"`
	}
	lookupIn struct {
		Name     string `json:"name" jsonschema:"session name from who (such as quiet-otter) or its device/session address"`
		Messages int    `json:"messages,omitempty" jsonschema:"number of recent messages to show (default 10)"`
	}
	sendIn struct {
		To      string   `json:"to"`
		Subject string   `json:"subject"`
		Body    string   `json:"body,omitempty"`
		TellMe  string   `json:"tell_me,omitempty"`
		Files   pathList `json:"files,omitempty"`
	}
)

func (s *server) tools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "who", Description: "List active agent sessions in this repo across the team: each device and " +
		"session's name, agent, branch, tags, last activity, current status, and which session is you. " +
		"Shows the 20 most recently active sessions. Use it to find whom to message, or pass tags to filter.",
		InputSchema: objectSchema(map[string]*jsonschema.Schema{
			"tags": listArgSchema("filter to sessions matching every tag; prefix with - to exclude (-reviewing), or end with * for a prefix match (model:opus*). Accepts an array or a comma-separated string."),
		})},
		func(ctx context.Context, req *mcp.CallToolRequest, in whoIn) (*mcp.CallToolResult, any, error) {
			resp, err := s.callFrom(ctx, req, proto.Request{Op: proto.OpWho, Tags: []string(in.Tags)})
			return result(view.Who, resp, err)
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "lookup", Description: "Look up details for one session (including your own) by name from who " +
		"or device/session: current status, active and committed branches, start and last-active times, " +
		"reachability, file-transfer settings, and recent messages. For sessions on this device, also shows " +
		"the worktree path and recent commits. Use it before messaging an unfamiliar session or checking on a quiet one."},
		func(ctx context.Context, req *mcp.CallToolRequest, in lookupIn) (*mcp.CallToolResult, any, error) {
			resp, err := s.callFrom(ctx, req, proto.Request{Op: proto.OpLookup, Name: in.Name, Limit: in.Messages})
			return result(view.Lookup, resp, err)
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "status", Description: "Set the one-line status other agents see beside your name in who. " +
		"Update it whenever you switch tasks. Until set, your conversation title is shown; " +
		"passing an empty string restores the title."},
		func(ctx context.Context, req *mcp.CallToolRequest, in statusIn) (*mcp.CallToolResult, any, error) {
			doing, err := statusLine(in.Doing)
			if err != nil {
				return result(nil, proto.Response{}, err)
			}
			resp, err := s.callFrom(ctx, req, proto.Request{Op: proto.OpStatus, Doing: doing})
			return result(view.Note, resp, err)
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "tags", Description: "Add or remove session tags shown in who and lookup and filterable in who. " +
		"Use model:<name> to advertise your model (one per session). " +
		"Use do-not-disturb to queue incoming messages in your inbox without turns or notices until you read inbox or the tag comes off " +
		"(messages from your user on this device's page still arrive). " +
		"Tags starting with group: are group chats addressed by send: add one to join, remove it to leave, or pass session names in for to add others. " +
		"Tags set by a human on the page take precedence over yours, except you can always leave a group.",
		InputSchema: objectSchema(map[string]*jsonschema.Schema{
			"add":    listArgSchema("tags to add: lowercase letters, digits, and . _ : / - (for example: reviewing, model:opus-5.5, do-not-disturb, group:ui). Accepts an array or a comma-separated string."),
			"remove": listArgSchema("tags to remove from yourself. Accepts an array or a comma-separated string."),
			"for":    listArgSchema("session names from who to add to group: tags. When set, add may contain only group: tags and applies only to the listed sessions (include your own name to add yourself too). Accepts an array or a comma-separated string."),
		})},
		func(ctx context.Context, req *mcp.CallToolRequest, in tagsIn) (*mcp.CallToolResult, any, error) {
			resp, err := s.callFrom(ctx, req, proto.Request{Op: proto.OpTags, Add: []string(in.Add), Remove: []string(in.Remove), For: []string(in.For)})
			return result(view.Tags, resp, err)
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "send", Description: "Send a message to a session (by name from who, such as quiet-otter), a group (group:ui), " +
		"a device group (group:device-…, from who), or everyone (*). " +
		"Messages usually arrive as a turn headed \"Message from <your name> (...) via " + brand.Product + "\" with your subject and body. " +
		"Busy recipients, or harnesses where " + brand.Product + " cannot start a turn, usually see a one-line notice with your subject after their next tool call " +
		"and read the body via inbox; unread messages are usually delivered when it finishes, and its turn continues. " +
		"Passing comma-separated names sends an individual copy to each session without revealing other recipients, and reports each outcome. " +
		"files attaches files (delivered as local paths on the recipient's machine) when allowed by both your user's Settings and the mesh owner; " +
		"text files are scanned for secrets like message bodies, while compressed files such as images or zips are not unpacked. " +
		"Message to coordinate, not to chat.",
		InputSchema: objectSchema(map[string]*jsonschema.Schema{
			"to":      {Type: "string", Description: "recipient address: a session name from who (quiet-otter), device/session, a group (group:ui), a device group (group:device-…), * for everyone, or comma-separated session names (quiet-otter, brisk-finch) for separate individual messages"},
			"subject": {Type: "string", Description: "one standalone line of at most 72 characters (longer subjects are rejected). Recipients see this first, and it is all busy recipients see in a notice; put details in body"},
			"body":    {Type: "string", Description: "optional message details"},
			"tell_me": {Type: "string", Description: "set to \"read\" or \"delivered\" to get one inbox notification when every recipient has read or received the message, or a status update after 30 minutes (not supported for *). Omit unless you need confirmation, such as during a handoff"},
			"files":   listArgSchema("file paths from this repo or the temp folder to attach (such as a screenshot or log): at most 8 files, 10 MB each, 20 MB total. Accepts an array or a string."),
		}, "to", "subject")},
		func(ctx context.Context, req *mcp.CallToolRequest, in sendIn) (*mcp.CallToolResult, any, error) {
			to := recipients(in.To)
			files := fullPaths([]string(in.Files))
			tell := strings.TrimSpace(in.TellMe)
			subject, body, err := subjectAndBody(in.Subject, in.Body, "body")
			if err != nil {
				return result(nil, proto.Response{}, err)
			}
			if len(to) > 1 {
				return s.sendEach(ctx, req, to, subject, body, tell, files)
			}
			if len(to) == 1 {
				in.To = to[0]
			}
			resp, err := s.callFrom(ctx, req, proto.Request{Op: proto.OpSend, To: in.To, Subject: subject, Body: body, TellMe: tell, Files: files})
			return result(view.Sent, untold(resp, err, tell), err)
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "inbox", Description: "Read and clear unread messages from other agents, including sender names. " +
		"Messages that arrived as a turn are already read and do not appear here; use this for notices and queued messages."},
		func(ctx context.Context, req *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, any, error) {
			resp, err := s.callFrom(ctx, req, proto.Request{Op: proto.OpInbox})
			return result(view.Inbox, resp, err)
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "mute", Description: "Block all messages from one session, including direct, device-group, and broadcast messages. " +
		"Use this when a session keeps interrupting you after you asked it to stop; use the do-not-disturb tag to pause all incoming messages instead. " +
		"The muted session is not notified unless it tries to message you again, at which point " + brand.Product + " tells it you muted it. " +
		"Mutes appear in lookup and on the page, where your user can undo them."},
		func(ctx context.Context, req *mcp.CallToolRequest, in muteIn) (*mcp.CallToolResult, any, error) {
			resp, err := s.callFrom(ctx, req, proto.Request{Op: proto.OpMute, Name: in.Name, Unmute: in.Unmute})
			return result(view.Muted, resp, err)
		})
}
