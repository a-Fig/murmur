package bus_test

import (
	"testing"

	"github.com/a-Fig/murmur/internal/bus"
)

// A new event's ID is 64 random bits, 16 hex digits, and an event from a version that wrote 32,
// 8 digits, is still valid (#1368).
func TestEventIDsOldAndNew(t *testing.T) {
	t.Parallel()
	if id := bus.NewID(); len(id) != 16 {
		t.Errorf("a new ID is %q, want 16 hex digits", id)
	}
	for _, id := range []string{bus.NewID(), "0a1b2c3d"} {
		e := bus.Event{V: bus.Version, ID: id, Type: bus.Message, From: "dev-0001/s", To: "*", Subject: "hi"}
		if !e.Valid() {
			t.Errorf("an event with the ID %q isn't valid", id)
		}
	}
}
