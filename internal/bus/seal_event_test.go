package bus

import (
	"strings"
	"testing"
)

// An event's seal holds only on the log and after the commit it was sealed for, and neither an
// event's seal nor a record's passes for the other. A daemon from before sealed events reads a
// sealed event as it reads any.
func TestAnEventsSealHoldsOnlyWhereItWasWritten(t *testing.T) {
	k := NewSignKey()
	const dev, ref = "dev-0001", "refs/murmur/mesh/dev-0001"
	parent := strings.Repeat("a", 40)
	e := Event{V: Version, ID: NewID(), Type: Message, From: dev + "/s", To: "*", Subject: "hi"}
	msg, err := EncodeSealedEvent(e, EventSubject, k, dev, ref, parent)
	if err != nil {
		t.Fatal(err)
	}
	if st, s := OpenEventSeal(msg, ref, parent); st != Sealed || s.By != dev || s.Key != SignPublic(k) {
		t.Fatalf("where it was written: %v %+v", st, s)
	}
	for name, c := range map[string]struct{ ref, parent string }{
		"another log":         {"refs/murmur/mesh/dev-0002", parent},
		"after another":       {ref, strings.Repeat("b", 40)},
		"as the first commit": {ref, ""},
	} {
		if st, _ := OpenEventSeal(msg, c.ref, c.parent); st != BadSeal {
			t.Errorf("%s: %v, want a seal that doesn't hold", name, st)
		}
	}
	if st, _ := OpenSeal(msg, ref); st != BadSeal {
		t.Errorf("an event's seal, read as a record's: %v", st)
	}
	rec, err := EncodeSealed(e, EventSubject, k, dev, ref)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"", parent} {
		if st, _ := OpenEventSeal(rec, ref, p); st != BadSeal {
			t.Errorf("a record's seal, read as an event's after %q: %v", p, st)
		}
	}
	plain, err := Encode(e, EventSubject)
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := OpenEventSeal(plain, ref, parent); st != Unsealed {
		t.Errorf("an event without a seal: %v", st)
	}
	var older struct {
		Type    string `json:"type"`
		Subject string `json:"subject"`
	}
	if err := Decode(msg, &older); err != nil || older.Type != Message || older.Subject != "hi" {
		t.Fatalf("read as a daemon from before: %+v %v", older, err)
	}
}
