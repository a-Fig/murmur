package mcpserver

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/a-Fig/murmur/internal/bus"
	"github.com/a-Fig/murmur/internal/proto"
)

// A subject an agent writes is at most 72 characters, and a longer one is refused with nothing
// sent (#876), where a cut one used to run on to the page's edge. Nothing of it is cut, or moved
// into the body. The most is 72 and 73 is refused; characters are counted as the daemon keeps them,
// as runes of the subject cleaned onto one line without the invisible characters it drops.
func TestALongSubjectIsRefused(t *testing.T) {
	zw := "​"
	for _, c := range []struct {
		name    string
		subject string
		length  int // 0 if it is sent, else the length the error gives
	}{
		{"72 characters", strings.Repeat("x", 72), 0},
		{"73 characters", strings.Repeat("x", 73), 73},
		{"72 multi-byte characters", strings.Repeat("é", 36) + strings.Repeat("日", 36), 0},
		{"73 multi-byte characters", strings.Repeat("é", 36) + strings.Repeat("日", 37), 73},
		{"72 emoji", strings.Repeat("🚀", 72), 0},
		{"73 emoji", strings.Repeat("🚀", 73), 73},
		{"invisible characters take no room", strings.Repeat("x", 72) + strings.Repeat(zw, 50), 0},
		{"invisible characters among 73", strings.Repeat("x", 36) + zw + strings.Repeat("x", 37) + zw, 73},
		{"lines that fit once joined", strings.Repeat("a", 35) + "\n" + strings.Repeat("b", 36), 0},
		{"lines that fit once joined, with CRLF and spaces", strings.Repeat("a", 35) + " \r\n  " + strings.Repeat("b", 36), 0},
		{"lines that don't fit once joined", strings.Repeat("a", 36) + "\n" + strings.Repeat("b", 36), 73},
		{"a long first line and a short second", strings.Repeat("a", 100) + "\nok", 103},
		{"a hundred and four characters", strings.Repeat("word ", 20) + "wxyz", 104},
	} {
		for _, body := range []string{"", "  ", zw, "the body"} { // blank or not, a long subject is refused
			s, b, err := subjectAndBody(c.subject, body, "body")
			if c.length == 0 {
				if err != nil || utf8.RuneCountInString(s) > maxSubject || b != body {
					t.Errorf("%s, body %q: %q, %q, %v; want it sent", c.name, body, s, b, err)
				}
				continue
			}
			want := fmt.Sprintf("not sent: the subject is %d characters, and the most is 72. Say it in fewer words, and put the details in body.", c.length)
			if err == nil || err.Error() != want || s != "" || b != "" {
				t.Errorf("%s, body %q: %q, %q, %v; want the refusal %q", c.name, body, s, b, err, want)
			}
		}
	}
}

// subjectAndBody's edges (Opus review of dc334c5d, Sol's of #1037): CRLF, a blank or invisible
// body, invisible characters in a subject, and a body that is the daemon's to refuse.
func TestSubjectAndBodyEdges(t *testing.T) {
	zw := "​"
	for _, c := range []struct{ subject, body, wantSubject, wantBody string }{
		{"first\r\nsecond", "", "first second", ""},
		{"short", "  ", "short", "  "},
		{"​\nreal text", "", "real text", ""},
		{"a  b", "", "a b", ""},
		{"first\nsecond", strings.Repeat(" ", bus.MaxBody+1), "first second", strings.Repeat(" ", bus.MaxBody+1)}, // the daemon refuses a body too long, as before #1022
		{strings.Repeat(zw, 121), "", "", ""}, // no subject at all, which the daemon refuses as empty
		{strings.Repeat(zw, 120) + "ready", "", "ready", ""},
		{"first\nsecond", "\xff\x78", "first second", "\xff\x78"}, // a malformed body is a body
	} {
		s, b, err := subjectAndBody(c.subject, c.body, "body")
		if err != nil || s != c.wantSubject || b != c.wantBody {
			t.Errorf("subjectAndBody(%q, %q) = %q, %q, %v; want %q, %q", c.subject, c.body, s, b, err, c.wantSubject, c.wantBody)
		}
	}
	// A subject as long as a body can be is refused for its length, not as a message too long.
	huge := strings.Repeat("x", bus.MaxBody+1024)
	if _, _, err := subjectAndBody(huge, "", "body"); err == nil || !strings.Contains(err.Error(), "the subject is 33792 characters") || strings.Contains(err.Error(), "KB") {
		t.Errorf("a 33 KB subject: %v", err)
	}
}

// A secret in a subject is reported before its length, and the error doesn't hold the subject.
func TestASecretInALongSubjectIsReportedAsASecret(t *testing.T) {
	long := strings.Repeat("word ", 20) + akiaJoined + " the end"
	if _, _, err := subjectAndBody(long, "", "body"); err == nil || !strings.Contains(err.Error(), "an AWS access key") || strings.Contains(err.Error(), "word word") {
		t.Errorf("the tool: %v", err)
	}
	for _, args := range [][]string{{"a", "--subject", long, "body"}, {"a", long, "body"}} {
		if _, err := commandRequest("send", args, strings.NewReader(""), io.Discard); err == nil || !strings.Contains(err.Error(), "an AWS access key") || strings.Contains(err.Error(), "word word") {
			t.Errorf("mur send %q: %v", args[:2], err)
		}
	}
}

// `mur send` refuses a subject the agent gives, in each way it takes one, and says where the
// details go: TEXT after --subject, BODY in the old form. A text with no subject of its own has
// one made of it, and is never refused for a long first line.
func TestALongSubjectIsRefusedByMurSend(t *testing.T) {
	long := strings.Repeat("word ", 20) + "wxyz" // 104
	ok := strings.Repeat("y", 72)
	run := func(stdin string, args ...string) (proto.Request, error) {
		return commandRequest("send", args, strings.NewReader(stdin), io.Discard)
	}
	const (
		viaFlag = "not sent: the subject is %d characters, and the most is 72. Say it in fewer words, and put the details in TEXT."
		oldForm = "not sent: the subject is %d characters, and the most is 72. Say it in fewer words, and put the details in BODY."
	)
	for _, c := range []struct {
		name string
		args []string
		want string // the whole error, or "" if it is sent
	}{
		{"--subject", []string{"a", "--subject", long, "details"}, fmt.Sprintf(viaFlag, 104)},
		{"--subject=", []string{"a", "--subject=" + long}, fmt.Sprintf(viaFlag, 104)},
		{"-subject", []string{"a", "-subject", long, "details"}, fmt.Sprintf(viaFlag, 104)},
		{"--subject, 73", []string{"a", "--subject", ok + "y", "details"}, fmt.Sprintf(viaFlag, 73)},
		{"--subject, 72", []string{"a", "--subject", ok, "details"}, ""},
		{"--subject, 72 multi-byte", []string{"a", "--subject", strings.Repeat("日", 72)}, ""},
		{"--subject, 73 multi-byte", []string{"a", "--subject", strings.Repeat("日", 73)}, fmt.Sprintf(viaFlag, 73)},
		{"the old form", []string{"a", long, "details"}, fmt.Sprintf(oldForm, 104)},
		{"the old form, 73", []string{"a", ok + "y", "details"}, fmt.Sprintf(oldForm, 73)},
		{"the old form, 72", []string{"a", ok, "details"}, ""},
	} {
		got, err := run("", c.args...)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.want == "" && (utf8.RuneCountInString(got.Subject) > maxSubject || got.Subject == ""):
			t.Errorf("%s: a subject of %d characters", c.name, utf8.RuneCountInString(got.Subject))
		case c.want != "" && (err == nil || err.Error() != c.want || got.Subject != "" || got.Body != ""):
			t.Errorf("%s: %+v, %v; want the refusal %q", c.name, got, err, c.want)
		}
		if err != nil && (strings.Contains(err.Error(), "word word") || strings.Contains(err.Error(), "yyy")) {
			t.Errorf("%s: the error quotes the subject: %v", c.name, err)
		}
	}
	// A subject over 72 is refused when the text after it is blank or missing, too: the agent
	// can't put the whole message in it.
	for _, args := range [][]string{{"a", "--subject", long}, {"a", "--subject", long, "​"}} {
		if _, err := run("", args...); err == nil || err.Error() != fmt.Sprintf(viaFlag, 104) {
			t.Errorf("mur send %q: %v", args[:2], err)
		}
	}
	if _, err := run(" \n", "a", "--subject", long, "-"); err == nil || err.Error() != fmt.Sprintf(viaFlag, 104) {
		t.Errorf("a long subject and a blank stdin: %v", err)
	}

	// With only TEXT, Murmur makes the subject: the first line if it fits, and else its opening
	// words, with the whole text in the body. It is sent either way.
	for _, c := range []struct {
		name, text, stdin string
		subject, body     string
	}{
		{"72 characters", ok + "\nrest", "", ok, "rest"},
		{"72 after blank lines", "\n\n  \n​\r\n" + ok + "\nrest", "", ok, "rest"},
		{"73 characters", ok + "y\nrest", "", strings.Repeat("y", 72-1) + "…", ok + "y\nrest"},
		{"a paragraph of one line", long, "", strings.Repeat("word ", 13) + "word…", long},
		{"a long first line", long + "\nthe rest", "", strings.Repeat("word ", 13) + "word…", long + "\nthe rest"},
		{"a long first line after blank lines", "\n \n" + long + "\nthe rest", "", strings.Repeat("word ", 13) + "word…", long + "\nthe rest"},
		{"from stdin, a long first line", "-", long + "\nthe rest\n", strings.Repeat("word ", 13) + "word…", long + "\nthe rest"},
		{"from stdin, 72 characters", "-", ok + "\nthe rest\n", ok, "the rest"},
		{"multi-byte, 73", strings.Repeat("日", 73), "", strings.Repeat("日", 71) + "…", strings.Repeat("日", 73)},
	} {
		got, err := run(c.stdin, "a", c.text)
		if err != nil || got.Subject != c.subject || got.Body != c.body || utf8.RuneCountInString(got.Subject) > maxSubject {
			t.Errorf("%s: %q, %q, %v; want %q, %q", c.name, got.Subject, got.Body, err, c.subject, c.body)
		}
	}
	// A first line a turn would take for a cut subject keeps the whole text in the body.
	if got, err := run("", "a", "Wait…\nWaitlist rollout starts at noon"); err != nil || got.Subject != "Wait…" || got.Body != "Wait…\nWaitlist rollout starts at noon" {
		t.Errorf("a first line a turn would take for a cut subject: %+v, %v", got, err)
	}
	// Too long a body for the daemon is refused by what the agent gave, as before.
	if _, err := run("", "a", "short subject\n"+strings.Repeat("x", bus.MaxBody+1024)); err == nil || !strings.Contains(err.Error(), "message is over 32 KB") {
		t.Errorf("mur send TO with 33 KB of text: %v", err)
	}
}

// A refused `mur send` is refused before the command has a session, so the daemon hears nothing:
// no hello, no message, no recipient reached.
func TestARefusedMurSendNeverReachesTheDaemon(t *testing.T) {
	f := &fakeDaemon{}
	commandRepo(t, f)
	long := strings.Repeat("word ", 20) + "wxyz"
	for _, args := range [][]string{{"quiet-otter", "--subject", long, "body"}, {"quiet-otter,brisk-finch", "--subject", long, "body"}, {"group:ui", long, "body"}} {
		var out strings.Builder
		err := Command(context.Background(), "send", args, strings.NewReader(""), &out, io.Discard)
		if err == nil || !strings.HasPrefix(err.Error(), "not sent: the subject is 104 characters") || out.Len() != 0 {
			t.Errorf("mur send %q: %v, output %q", args[:2], err, out.String())
		}
	}
	if n, h := f.requestCount(), f.helloCount(); n != 0 || h != 0 {
		t.Errorf("the daemon heard %d requests and %d hellos", n, h)
	}
	// A long text with no subject of the agent's is sent, to each of the recipients, with a subject made of it.
	var out strings.Builder
	if err := Command(context.Background(), "send", []string{"quiet-otter,brisk-finch", long}, strings.NewReader(""), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	got := f.requestsOf(proto.OpSend)
	if len(got) != 2 || utf8.RuneCountInString(got[0].Subject) > maxSubject || got[0].Body != long || got[1].Body != long {
		t.Errorf("sent %+v", got)
	}
}

// The send tool refuses a long subject before it asks the daemon anything, for one recipient or a
// list, with a file or without: nobody gets the message and no file is read. A subject of 72 goes.
func TestTheSendToolRefusesALongSubject(t *testing.T) {
	long := strings.Repeat("word ", 20) + "wxyz"
	want := "not sent: the subject is 104 characters, and the most is 72. Say it in fewer words, and put the details in body."
	f := &fakeDaemon{}
	p := repo(t, true, f)
	if _, err := p.RecordConsent(); err != nil {
		t.Fatal(err)
	}
	cs, _ := open(t, p.Top, time.Hour)
	waitFor(t, "the session to register", func() bool { return f.helloCount() == 1 })
	call := func(args map[string]any) (bool, string) {
		t.Helper()
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "send", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return res.IsError, res.Content[0].(*mcp.TextContent).Text
	}
	file := p.Top + "/screenshot.png"
	for name, args := range map[string]map[string]any{
		"one recipient, no body":  {"to": "quiet-otter", "subject": long},
		"one recipient, a body":   {"to": "quiet-otter", "subject": long, "body": "details"},
		"a blank body":            {"to": "quiet-otter", "subject": long, "body": "​ "},
		"a list of recipients":    {"to": "quiet-otter, brisk-finch, calm-heron", "subject": long, "body": "details"},
		"a file":                  {"to": "quiet-otter", "subject": long, "files": []string{file}},
		"a list and a file":       {"to": "quiet-otter,brisk-finch", "subject": long, "body": "details", "files": []string{file}, "tell_me": "read"},
		"a group":                 {"to": "group:ui", "subject": long},
		"lines too long to join":  {"to": "quiet-otter", "subject": strings.Repeat("word ", 10) + "\n" + strings.Repeat("word ", 10) + "wxyz"},
		"a secret in the subject": {"to": "quiet-otter", "subject": long + " " + akiaJoined},
	} {
		isErr, text := call(args)
		if name == "a secret in the subject" {
			if !isErr || !strings.Contains(text, "an AWS access key") || strings.Contains(text, "word word") || strings.Contains(text, "characters, and the most") {
				t.Errorf("%s: error %v, %q", name, isErr, text)
			}
		} else if !isErr || text != want {
			t.Errorf("%s: error %v, %q; want %q", name, isErr, text, want)
		}
	}
	if got := f.requestsOf(proto.OpSend); len(got) != 0 || f.requestCount() != 0 {
		t.Errorf("the daemon was asked %d times, to send %+v", f.requestCount(), got)
	}
	if isErr, text := call(map[string]any{"to": "quiet-otter", "subject": strings.Repeat("x", 72), "body": "details"}); isErr {
		t.Errorf("a subject of 72: %q", text)
	}
	got := f.requestsOf(proto.OpSend)
	if len(got) != 1 || got[0].Subject != strings.Repeat("x", 72) || got[0].Body != "details" {
		t.Errorf("sent %+v", got)
	}
}
