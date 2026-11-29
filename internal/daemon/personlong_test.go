package daemon_test

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/a-Fig/murmur/internal/proto"
)

// A person's long first line is sent from the page, as it was (#876): the limit on a subject is
// for the ones an agent writes. The page cuts the line at a word for the subject, 72 characters
// at most, and the whole text is the body.
func TestAPersonsLongFirstLineIsStillSent(t *testing.T) {
	t.Parallel()
	remote := newRemote(t)
	a := newDevice(t, remote, time.Hour)
	bob, _ := a.session("bbbbbb", "")
	bobName := a.named(bob)
	pg := a.page()
	pg.choose("ada-lovelace")
	long := strings.Repeat("a long first line from a person ", 6) + "end"
	pg.sendNote(bobName, long)
	var got []proto.MessageView
	eventually(t, "the message in bob's inbox", func() bool {
		got = a.do(proto.Request{Op: proto.OpInbox, Session: "bbbbbb"}).Messages
		return len(got) == 1
	})
	if n := utf8.RuneCountInString(got[0].Subject); n > 72 || !strings.HasSuffix(got[0].Subject, "…") || got[0].Body != long {
		t.Errorf("subject %q (%d characters), body %q", got[0].Subject, n, got[0].Body)
	}
}
