package daemon

import (
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/bus"
)

// Where a name is saved for a device, or set aside for one, a send to the name goes to that device,
// whatever another device's presence shows, and whether that device is up or not (#604): to the
// session its presence shows the name on, stale or not, and failing that to the saved address.
func TestResolveNameAmongPresences(t *testing.T) {
	t.Parallel()
	now := time.Now()
	shows := func(live bool) *peer {
		p := &peer{pres: bus.Presence{Sessions: []bus.SessionInfo{{ID: "x", Name: "quiet-otter"}}}, lastChange: now}
		if !live {
			p.lastChange = now.Add(-time.Hour)
		}
		return p
	}
	for _, c := range []struct {
		what           string
		used, reserved string // the registry: quiet-otter's address, or the device that set it aside
		peers          map[string]*peer
		want           string
	}{
		{"the registry's device over one whose ID sorts first", "peer-0002/x", "",
			map[string]*peer{"peer-0001": shows(true), "peer-0002": shows(true)}, "peer-0002/x"},
		{"the registry's device, whichever of its sessions shows the name (#37)", "peer-0002/earlier", "",
			map[string]*peer{"peer-0001": shows(true), "peer-0002": shows(true)}, "peer-0002/x"},
		{"the registry's device gone stale, over a live one showing the name", "peer-0001/x", "",
			map[string]*peer{"peer-0001": shows(false), "peer-0002": shows(true)}, "peer-0001/x"},
		{"the registry's device when every one is stale", "peer-0002/x", "",
			map[string]*peer{"peer-0001": shows(false), "peer-0002": shows(false)}, "peer-0002/x"},
		{"the device that set the name aside", "", "peer-0002",
			map[string]*peer{"peer-0001": shows(true), "peer-0002": shows(true)}, "peer-0002/x"},
		{"the registry's address when its device is away and others show the name", "peer-0009/x", "",
			map[string]*peer{"peer-0001": shows(true), "peer-0002": shows(true)}, "peer-0009/x"},
		{"the registry's address when its device is away and a stale one shows the name", "peer-0009/x", "",
			map[string]*peer{"peer-0001": {lastChange: now}, "peer-0002": shows(false)}, "peer-0009/x"},
		{"the registry's device gone stale, whichever of its sessions shows the name", "peer-0002/earlier", "",
			map[string]*peer{"peer-0001": shows(true), "peer-0002": shows(false)}, "peer-0002/x"},
		{"the registry's address when no presence shows it", "peer-0009/x", "",
			map[string]*peer{"peer-0001": {lastChange: now}}, "peer-0009/x"},
		{"the registry's address when its device is up and the session has stopped", "peer-0002/stopped", "",
			map[string]*peer{"peer-0001": shows(true), "peer-0002": {lastChange: now}}, "peer-0002/stopped"},
		{"this device's own stopped session, whatever a presence shows", "here-0001/stopped", "",
			map[string]*peer{"peer-0001": shows(true)}, "here-0001/stopped"},
	} {
		d := &Daemon{device: "here-0001", opt: Options{StaleAfter: 6 * time.Minute}, lastPollOK: now, peers: c.peers,
			st: state{Used: map[string]string{}, Reserved: map[string]string{}}}
		if c.used != "" {
			d.st.Used["quiet-otter"] = c.used
		}
		if c.reserved != "" {
			d.st.Used["quiet-otter"] = "" // in use, by nobody known
			d.st.Reserved["quiet-otter"] = c.reserved
		}
		d.mu.Lock()
		got, ok := d.resolveNameLocked("quiet-otter")
		d.mu.Unlock()
		if !ok || got != c.want {
			t.Errorf("%s: resolved to %q, %v; want %s", c.what, got, ok, c.want)
		}
	}

	// A name a live device has set aside and not yet given to a session is nobody's to send to,
	// though another device's presence shows it.
	d := &Daemon{device: "here-0001", opt: Options{StaleAfter: 6 * time.Minute}, lastPollOK: now,
		peers: map[string]*peer{"peer-0001": shows(true), "peer-0002": {lastChange: now}},
		st:    state{Used: map[string]string{"quiet-otter": ""}, Reserved: map[string]string{"quiet-otter": "peer-0002"}}}
	d.mu.Lock()
	got, ok := d.resolveNameLocked("quiet-otter")
	d.mu.Unlock()
	if ok {
		t.Errorf("a name set aside by a live device resolved to %q", got)
	}
}
