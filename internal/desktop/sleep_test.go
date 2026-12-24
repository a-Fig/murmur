//go:build windows || darwin || (linux && desktop)

package desktop

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// sleepyView is a fakeView that can be without its page. Dispatch only queues, and run runs what is
// queued, as the UI thread would between two messages.
type sleepyView struct {
	fakeView
	queue     chan func()
	slept     int
	woken     int
	fail      bool
	uncovered int
	plained   int
	packed    int
	during    func() // what the UI thread does while the web view is being made
	colour    [3]byte
	theme     string
	rethemed  int
}

func (v *sleepyView) Dispatch(f func())                 { v.queue <- f }
func (v *sleepyView) sleep()                            { v.slept++ }
func (v *sleepyView) setColour(c [3]byte, theme string) { v.colour, v.theme = c, theme }
func (v *sleepyView) retheme()                          { v.rethemed++ }
func (v *sleepyView) onActivate(func())                 {}
func (v *sleepyView) onSight(func())                    {}
func (v *sleepyView) uncover()                          { v.uncovered++ }
func (v *sleepyView) plain()                            { v.plained++ }
func (v *sleepyView) pack()                             { v.packed++ }
func (v *sleepyView) lastPage() string                  { return v.navigate[len(v.navigate)-1] }
func (v *sleepyView) asked() (n int) {
	for _, js := range v.evals {
		if strings.Contains(js, "murmurSleep") {
			n++
		}
	}
	return n
}

func (v *sleepyView) wake() error {
	v.woken++
	if v.during != nil {
		v.during()
	}
	if v.fail {
		return errors.New("no web view")
	}
	return nil
}

func (v *sleepyView) run() {
	for {
		select {
		case f := <-v.queue:
			f()
		default:
			return
		}
	}
}

// runOne waits for one thing to be queued, such as a daemon's answer, and runs it.
func (v *sleepyView) runOne(t *testing.T) {
	t.Helper()
	select {
	case f := <-v.queue:
		f()
	case <-time.After(10 * time.Second):
		t.Fatal("nothing was dispatched")
	}
}

type sleepyNative struct {
	fakeNative
	hidden bool
}

func (n *sleepyNative) unseen() bool   { return n.hidden }
func (n *sleepyNative) lowMemory(bool) {}

// unreadDaemon answers GET /api/unread with body, or with status alone when that is set.
type unreadDaemon struct {
	*httptest.Server
	body   atomic.Value
	status atomic.Int32
	asked  atomic.Int32
}

func newUnreadDaemon(t *testing.T) *unreadDaemon {
	d := &unreadDaemon{}
	d.body.Store(`{"unread":null}`)
	d.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.asked.Add(1)
		if r.URL.Path != "/api/unread" || r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get("X-Page-App") != "1" || r.Header.Get("X-Page-Hidden") != "1" {
			t.Errorf("asked %s with %v", r.URL, r.Header)
		}
		if s := d.status.Load(); s != 0 {
			w.WriteHeader(int(s))
			return
		}
		fmt.Fprint(w, d.body.Load())
	}))
	t.Cleanup(d.Close)
	return d
}

func (d *unreadDaemon) host() string { return strings.TrimPrefix(d.URL, "http://") }

func (d *unreadDaemon) unread(ids ...string) {
	var list []string
	for _, id := range ids {
		list = append(list, fmt.Sprintf(`{"id":%q,"from":"quiet-otter","subject":"about %s"}`, id, id))
	}
	d.body.Store(`{"unread":[` + strings.Join(list, ",") + `]}`)
}

func sleepy() (*app, *sleepyView, *sleepyNative) {
	v := &sleepyView{queue: make(chan func(), 100)}
	n := &sleepyNative{fakeNative: fakeNative{notes: make(chan [2]string, 10)}}
	return &app{w: v, native: n, sleeper: v}, v, n
}

func (a *app) ticks(n int) {
	for range n {
		a.tellFront()
	}
}

func asleepAt(t *testing.T, host string, unread ...string) (*app, *sleepyView, *sleepyNative) {
	t.Helper()
	a, v, n := sleepy()
	n.hidden = true
	a.ticks(sleepAfter)
	a.pageSleeps(restNote{Host: host, Token: "tok", Kept: `{"hash":"#recent&x"}`, Unread: unread, Colour: [3]int{1, 2, 3}, Theme: "sky"})
	v.run()
	if v.slept != 1 || a.rest == nil {
		t.Fatalf("slept %d times, rest %v", v.slept, a.rest)
	}
	return a, v, n
}

// Out of sight for a minute, the page is asked whether it can be let go, and asked again a minute
// later if it didn't answer; a look at the window starts the minute again.
func TestThePageIsAskedOnceTheWindowIsOutOfSight(t *testing.T) {
	a, v, n := sleepy()
	a.ticks(3 * sleepAfter) // behind, but in sight
	n.hidden = true
	a.ticks(sleepAfter - 1)
	n.hidden = false
	a.ticks(1)
	n.hidden = true
	a.ticks(sleepAfter - 1)
	if v.asked() != 0 {
		t.Fatal("asked too soon")
	}
	a.ticks(1)
	if v.asked() != 1 {
		t.Fatalf("asked %d times, want 1", v.asked())
	}
	a.ticks(sleepAfter)
	if v.asked() != 2 {
		t.Fatalf("asked %d times, want 2", v.asked())
	}
}

// A window that stays behind, in sight or not, has its picture take less memory, once.
func TestThePictureIsPackedBehind(t *testing.T) {
	a, v, _ := sleepy()
	a.ticks(lightAfter - 1)
	if v.packed != 0 {
		t.Error("packed too soon")
	}
	a.ticks(2 * lightAfter)
	if v.packed != 1 {
		t.Errorf("packed %d times, want 1", v.packed)
	}
}

// The page's word counts only as an answer, while the window is still out of sight, and only from a
// page on this machine.
func TestThePageIsLetGoOnlyWhenAskedAndUnseen(t *testing.T) {
	good := restNote{Host: "127.0.0.1:9", Token: "tok"}
	for name, c := range map[string]struct {
		ask, seen bool
		note      restNote
		want      int
	}{
		"asked":           {ask: true, note: good, want: 1},
		"not asked":       {note: good},
		"seen since":      {ask: true, seen: true, note: good},
		"another machine": {ask: true, note: restNote{Host: "example.com:80", Token: "tok"}},
		"no host":         {ask: true, note: restNote{Token: "tok"}},
		"too much kept":   {ask: true, note: restNote{Host: "127.0.0.1:9", Kept: strings.Repeat("x", maxKept+1)}},
	} {
		a, v, n := sleepy()
		n.hidden = true
		if c.ask {
			a.ticks(sleepAfter)
		}
		n.hidden = !c.seen
		a.pageSleeps(c.note)
		a.pageSleeps(c.note) // a second word changes nothing
		v.run()
		if v.slept != c.want {
			t.Errorf("%s: slept %d times, want %d", name, v.slept, c.want)
		}
	}
}

// A web view made again shows once its page is drawn, or after a while if the page never says so.
func TestTheNewPageShowsOnceItIsDrawn(t *testing.T) {
	d := newUnreadDaemon(t)
	for name, c := range map[string]struct {
		says  bool
		after int
	}{"says it is drawn": {true, 0}, "says nothing": {false, drawnWithin}} {
		a, v, n := asleepAt(t, d.host())
		n.hidden = false
		a.ticks(1)
		v.runOne(t)
		before := v.uncovered
		if c.says {
			a.fromPage(pageNote{Host: d.host(), Title: "Murmur"}) // it has its messages, and hasn't drawn them
			v.run()
			if v.uncovered != before {
				t.Errorf("%s: shown too soon", name)
			}
			a.pageDrawn()
			v.run()
		} else {
			a.ticks(c.after - 1)
			if v.uncovered != before {
				t.Errorf("%s: shown too soon", name)
			}
			a.ticks(1)
		}
		if v.uncovered != before+1 {
			t.Errorf("%s: shown %d times, want 1", name, v.uncovered-before)
		}
	}
}

// In sight again, the web view is made again, once, with the page where it was, and the page is
// told afresh whether the window is in front.
func TestThePageComesBackWhereItWas(t *testing.T) {
	d := newUnreadDaemon(t)
	a, v, n := asleepAt(t, d.host())
	if v.colour != [3]byte{1, 2, 3} || v.theme != "sky" {
		t.Errorf("colour %v, theme %q", v.colour, v.theme)
	}
	a.ticks(3)
	if v.woken != 0 {
		t.Fatal("woken out of sight")
	}
	d.unread("m2", "m1")
	n.hidden = false
	v.during = func() { a.ticks(2) } // making it handles the window's messages, checks among them
	a.ticks(1)
	v.runOne(t) // the daemon's answer
	if want := "http://" + d.host() + "/#token=tok&kept=%7B%22hash%22%3A%22%23recent%26x%22%7D&told=m1,m2"; v.woken != 1 || v.lastPage() != want {
		t.Fatalf("woken %d times, at %s, want %s", v.woken, v.lastPage(), want)
	}
	if a.rest != nil || a.unseen != 0 {
		t.Errorf("still at rest: %v, %d", a.rest, a.unseen)
	}
	a.here(d.host())
	before := len(v.evals)
	a.ticks(1)
	if len(v.evals) != before+1 {
		t.Error("the page made again wasn't told whether the window is in front")
	}
}

// Each check without a page looks at the theme, which can be changed elsewhere meanwhile (#1663).
func TestTheThemeIsCheckedWhileThereIsNoPage(t *testing.T) {
	d := newUnreadDaemon(t)
	a, v, n := asleepAt(t, d.host())
	if v.rethemed != 0 {
		t.Fatalf("checked %d times before a check", v.rethemed)
	}
	a.ticks(3)
	if v.rethemed != 3 {
		t.Errorf("checked %d times in 3 checks", v.rethemed)
	}
	n.hidden = false // and once more as it comes into sight, which may not paint it
	a.inSight()
	if v.rethemed != 4 {
		t.Errorf("checked %d times, want 4", v.rethemed)
	}
}

// Something that says the window may be in sight wakes it ahead of the next check, once, and only if
// it is.
func TestTheWindowWakesAheadOfTheCheck(t *testing.T) {
	d := newUnreadDaemon(t)
	a, v, n := asleepAt(t, d.host())
	for range 2 * askEvery {
		a.inSight()
		a.cameFront()
	}
	if d.asked.Load() != 0 || a.rest.wanted != 0 {
		t.Fatal("woken out of sight")
	}
	n.hidden = false
	for range 5 {
		a.inSight()
	}
	if a.rest.wanted != 1 {
		t.Errorf("counted as %d checks, want 1", a.rest.wanted)
	}
	v.runOne(t)
	if v.woken != 1 || a.rest != nil {
		t.Errorf("woken %d times", v.woken)
	}
	a.inSight() // awake: nothing to do
}

// The picture of the last page goes if the next one is long in coming.
func TestThePictureGoesWhenTheDaemonIsDown(t *testing.T) {
	d := newUnreadDaemon(t)
	a, v, n := asleepAt(t, d.host())
	d.Close()
	n.hidden = false
	for i := range plainAfter + 2 {
		a.ticks(1)
		v.runOne(t)
		for range 5 { // clicks on it, and other windows moving, aren't seconds
			a.cameFront()
			a.inSight()
		}
		v.run()
		if want := min(1, i/plainAfter); v.plained != want {
			t.Errorf("after %d checks: gone %d times, want %d", i+1, v.plained, want)
		}
	}
}

// A web view that can't be made is tried again a few checks later, not on every one.
func TestAWebViewThatFailsIsTriedAgain(t *testing.T) {
	d := newUnreadDaemon(t)
	a, v, n := asleepAt(t, d.host())
	n.hidden, v.fail = false, true
	a.ticks(1)
	v.runOne(t)
	a.ticks(retryAfter)
	if v.woken != 1 || a.rest == nil {
		t.Fatalf("tried %d times, rest %v", v.woken, a.rest)
	}
	v.fail = false
	a.ticks(1)
	v.runOne(t)
	if v.woken != 2 || a.rest != nil {
		t.Fatalf("tried %d times, rest %v", v.woken, a.rest)
	}
}

// While there is no page, the app asks the daemon what is unread, keeps the count, and tells the
// person of each new message once.
func TestTheAppTellsOfMessagesWithNoPage(t *testing.T) {
	d := newUnreadDaemon(t)
	a, v, n := asleepAt(t, d.host(), "old")
	ask := func(ids ...string) {
		t.Helper()
		d.unread(ids...)
		a.ticks(askEvery)
		v.runOne(t) // the answer
		v.run()     // and what it changes in the window
	}
	told := func(want ...string) {
		t.Helper()
		for _, w := range want {
			select {
			case got := <-n.notes:
				if got[0]+": "+got[1] != w {
					t.Errorf("told %q, want %q", got, w)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("not told %q", w)
			}
		}
	}
	ask("old")
	ask("old", "m1")
	told("quiet-otter: about m1")
	ask("old", "m1")
	ask("m1", "a", "b", "c", "d")
	told("Murmur: 4 new messages")
	ask()
	if got := d.asked.Load(); got != 5 {
		t.Errorf("asked the daemon %d times, want 5", got)
	}
	select {
	case extra := <-n.notes:
		t.Errorf("told of %q as well", extra)
	default:
	}
	if want := []int{1, 2, 5, 0}; !slices.Equal(n.badges, want) {
		t.Errorf("counts %v, want %v", n.badges, want)
	}
	if got := v.titles[len(v.titles)-2:]; !slices.Equal(got, []string{"(5) Murmur", "Murmur"}) {
		t.Errorf("titles %q", got)
	}
	if v.woken != 0 || a.rest == nil {
		t.Error("the page was made again for it")
	}
}

// A message found as the page is made again is history to the page, so the app tells of it, and
// leaves the count to the page.
func TestAMessageThatComesAsThePageWakes(t *testing.T) {
	d := newUnreadDaemon(t)
	a, v, n := asleepAt(t, d.host())
	d.unread("m1")
	n.hidden = false
	a.ticks(1)
	titles := len(v.titles)
	v.runOne(t)
	if got := <-n.notes; got[1] != "about m1" {
		t.Errorf("told %q", got)
	}
	if v.run(); len(v.titles) != titles || len(n.badges) != 0 {
		t.Errorf("the app set titles %q and counts %v with the page there", v.titles, n.badges)
	}
}

// The app asks for another repo as it brings the window up, so the page of the last one may be on its
// way by then: its picture goes too, and the new page says when it is drawn.
func TestAWindowThatIsWakingMoves(t *testing.T) {
	d := newUnreadDaemon(t)
	a, v, n := asleepAt(t, d.host())
	n.hidden = false
	a.ticks(1)
	v.runOne(t)
	a.ticks(drawnWithin - 1)
	a.goTo("http://127.0.0.1:7/#token=theirs", false)
	v.run()
	before := v.uncovered
	a.ticks(drawnWithin - 1)
	if v.uncovered != before {
		t.Error("the new page was shown too soon")
	}
	if want := "http://127.0.0.1:7/#token=theirs&kept="; v.plained != 1 || v.lastPage() != want {
		t.Errorf("the picture went %d times, and the page is %s, want %s", v.plained, v.lastPage(), want)
	}
	a.ticks(drawnWithin)
	a.goTo("http://127.0.0.1:8/#token=other", false)
	v.run()
	if want := "http://127.0.0.1:8/#token=other"; v.plained != 1 || v.lastPage() != want {
		t.Errorf("once it is awake: the picture went %d times, and the page is %s, want %s", v.plained, v.lastPage(), want)
	}
}

// An answer that comes once the page is back is left to the page, which finds the same messages.
func TestAnAnswerThatComesAfterThePage(t *testing.T) {
	d := newUnreadDaemon(t)
	a, v, n := asleepAt(t, d.host())
	d.unread("m1")
	n.hidden = false
	a.ticks(1)
	late := <-v.queue
	a.openPage()
	opened := v.woken
	late()
	select {
	case got := <-n.notes:
		t.Errorf("told %q", got)
	case <-time.After(50 * time.Millisecond):
	}
	if v.woken != opened {
		t.Error("the page was made again")
	}
}

// A daemon that is down leaves the page asleep, as follow starts it again; one that refuses the
// token brings the page back, which says what is wrong.
func TestADaemonThatDoesNotAnswer(t *testing.T) {
	d := newUnreadDaemon(t)
	a, v, _ := asleepAt(t, d.host())
	d.status.Store(http.StatusInternalServerError)
	a.ticks(askEvery)
	v.runOne(t)
	if v.woken != 0 {
		t.Fatal("woken by a daemon in trouble")
	}
	d.status.Store(http.StatusUnauthorized)
	a.ticks(askEvery)
	v.runOne(t)
	if v.woken != 1 || a.rest != nil {
		t.Fatalf("woken %d times by a daemon that refused, want 1", v.woken)
	}
}

// A window brought up while its daemon is down waits for it, so the page opens where it was and not
// on the browser's own error; one that stays down brings the page back without it.
func TestThePageWaitsForItsDaemon(t *testing.T) {
	d := newUnreadDaemon(t)
	a, v, n := asleepAt(t, d.host())
	d.status.Store(http.StatusInternalServerError)
	n.hidden = false
	for range 3 {
		a.ticks(1)
		v.runOne(t)
	}
	if v.woken != 0 {
		t.Fatal("opened with the daemon down")
	}
	d.status.Store(0)
	a.ticks(1)
	v.runOne(t)
	if v.woken != 1 || !strings.Contains(v.lastPage(), "recent") {
		t.Fatalf("woken %d times, at %s", v.woken, v.lastPage())
	}

	a, v, n = asleepAt(t, d.host())
	d.status.Store(http.StatusInternalServerError)
	n.hidden = false
	for range downFor {
		a.ticks(1)
		v.runOne(t)
	}
	if v.woken != 0 {
		t.Fatal("opened too soon")
	}
	a.ticks(1)
	if v.woken != 1 {
		t.Fatal("not opened")
	}
}

// follow and a repo switch move a window without its page too: to the same clone's daemon on
// another port, where the page goes on where it was, or to another clone's, where it starts afresh.
func TestAWindowWithoutItsPageMoves(t *testing.T) {
	d := newUnreadDaemon(t)
	a, v, n := asleepAt(t, "127.0.0.1:9", "old")
	a.goTo("http://"+d.host()+"/#token=tok", true)
	v.run()
	d.unread("old", "m1")
	a.ticks(askEvery)
	v.runOne(t)
	v.run()
	if got := <-n.notes; got[1] != "about m1" {
		t.Errorf("told %q", got)
	}

	if v.plained != 0 {
		t.Error("the picture went, with the same page to come")
	}

	a.goTo("http://"+d.host()+"/#token=tok", false)
	v.run()
	if v.plained != 1 {
		t.Error("the picture of the other repo stayed")
	}
	d.unread("theirs")
	a.ticks(askEvery)
	v.runOne(t)
	v.run()
	select {
	case got := <-n.notes:
		t.Errorf("told %q, which was unread in the other repo already", got)
	default:
	}
	n.hidden = false
	a.ticks(1)
	v.runOne(t)
	if got := v.lastPage(); got != "http://"+d.host()+"/#token=tok&kept=&told=theirs" {
		t.Errorf("opened %s", got)
	}
}

// woken has a sleeping window come into sight and make its page again, and gives the page's address.
func woken(t *testing.T, d *unreadDaemon) (*app, *sleepyView, *sleepyNative, string) {
	t.Helper()
	a, v, n := asleepAt(t, d.host())
	n.hidden = false
	a.ticks(1)
	v.runOne(t) // the daemon's answer
	if v.woken != 1 {
		t.Fatalf("woken %d times", v.woken)
	}
	return a, v, n, v.lastPage()
}

// A page made again that says nothing is loaded again, once, where it was (#1669). Each time the
// window comes into sight after that it can be tried once more, so it is never stuck for good.
func TestASilentPageIsLoadedAgain(t *testing.T) {
	d := newUnreadDaemon(t)
	a, v, n, page := woken(t, d)
	sent := len(v.navigate)
	a.ticks(reloadAfter - 1)
	a.pageDrawn() // drawn isn't alive: a page whose call to the daemon hangs is drawn all the same
	v.run()
	if len(v.navigate) != sent {
		t.Fatal("loaded again too soon")
	}
	a.ticks(1)
	if want := again(page, 1); len(v.navigate) != sent+1 || v.lastPage() != want {
		t.Fatalf("loaded %v, want %s once", v.navigate[sent:], want)
	}
	a.ticks(5 * reloadAfter)
	if len(v.navigate) != sent+1 {
		t.Fatalf("loaded again %d times in one wake", len(v.navigate)-sent)
	}
	n.hidden = true // minimized and restored
	a.ticks(1)
	n.hidden = false
	a.ticks(1)
	if want := again(page, 2); len(v.navigate) != sent+2 || v.lastPage() != want {
		t.Fatalf("loaded %v, want %s next", v.navigate[sent:], want)
	}
	n.hidden = true // restored again at once: this load has as long as the first had
	a.ticks(1)
	n.hidden = false
	a.ticks(reloadAfter - 2)
	if len(v.navigate) != sent+2 {
		t.Fatal("a load just made was made again")
	}
	a.ticks(1)
	if len(v.navigate) != sent+3 {
		t.Fatalf("loaded %v", v.navigate[sent:])
	}
}

// A page that has said anything is never loaded again, as someone may be typing in it: whatever it
// says, a note to the window or an answer to being asked to sleep, and nor is one typed in.
func TestAPageThatHasSaidAnythingIsLeftAlone(t *testing.T) {
	d := newUnreadDaemon(t)
	for name, says := range map[string]func(a *app){
		"a note":   func(a *app) { a.pageSays(pageNote{Host: d.host(), Title: "Murmur"}) },
		"typed in": func(a *app) { a.pageTyped("127.0.0.1:9") },
		"no sleep": func(a *app) { a.pageSleeps(restNote{Host: d.host()}) }, // unasked: it is busy
	} {
		a, v, n, _ := woken(t, d)
		sent := len(v.navigate)
		a.ticks(1)
		says(a)
		v.run()
		a.ticks(3 * reloadAfter)
		n.hidden = true
		a.ticks(1)
		n.hidden = false
		a.ticks(3 * reloadAfter)
		if len(v.navigate) != sent {
			t.Errorf("%s: loaded again: %v", name, v.navigate[sent:])
		}
	}
}

// A silent page that has moved meanwhile, to another port or repo, is loaded again where it went.
func TestASilentPageThatMovedIsLoadedAgainThere(t *testing.T) {
	d := newUnreadDaemon(t)
	a, v, _, _ := woken(t, d)
	a.ticks(2)
	moved := "http://127.0.0.1:9/#token=new"
	a.goTo(moved, true)
	v.run()
	a.ticks(reloadAfter)
	if want := again(moved, 1); v.lastPage() != want {
		t.Fatalf("loaded %v, want %s last", v.navigate, want)
	}
}

// A page whose script couldn't be loaded never comes up by itself, so it is loaded again without the
// wait, a few times in a row, and a few more when the window comes back into sight (#1671).
func TestAPageWhoseScriptFailedIsLoadedAgainAtOnce(t *testing.T) {
	const page = "http://127.0.0.1:9/#token=tok"
	a, v, n := sleepy()
	a.watch(page, startAfter)
	for i := range failedTries {
		a.pageFailed("")
		v.run()
		a.ticks(failedAfter - 1)
		if len(v.navigate) != i {
			t.Fatalf("loaded %v too soon", v.navigate)
		}
		a.ticks(1)
		if want := again(page, i+1); len(v.navigate) != i+1 || v.lastPage() != want {
			t.Fatalf("loaded %v, want %s next", v.navigate, want)
		}
	}
	a.pageFailed("") // still failing: it has only the wait of any silent page left
	v.run()
	a.ticks(startAfter - 1)
	if len(v.navigate) != failedTries {
		t.Fatalf("loaded %v", v.navigate)
	}
	a.ticks(1)
	a.pageFailed("")
	v.run()
	a.ticks(5 * startAfter)
	if len(v.navigate) != failedTries+1 {
		t.Fatalf("loaded %v", v.navigate)
	}
	n.hidden = true
	a.ticks(1)
	n.hidden = false
	a.ticks(1)
	if len(v.navigate) != failedTries+2 {
		t.Fatalf("loaded %v once the window was back in sight", v.navigate)
	}

	// One that is up has other scripts to lose, and stays.
	for name, up := range map[string]func(){
		"said something": func() { a.pageSays(pageNote{Host: "127.0.0.1:9", Title: "Murmur"}) },
		"typed in":       func() { a.pageTyped("127.0.0.1:9") },
	} {
		a, v, _ = sleepy()
		a.watch(page, startAfter)
		a.pageFailed("")
		up()
		v.run()
		a.ticks(5 * startAfter)
		if len(v.navigate) != 0 {
			t.Errorf("%s: loaded %v", name, v.navigate)
		}
	}
}

// The page the window opens with is loaded again too if it says nothing (#1671), but it has longer:
// a cold start takes several times as long as a wake.
func TestTheFirstPageIsLoadedAgainOnlyOnceItIsLate(t *testing.T) {
	const page = "http://127.0.0.1:9/#token=tok"
	a, v, n := sleepy()
	a.watch(page, startAfter)
	a.ticks(startAfter - 1)
	if len(v.navigate) != 0 {
		t.Fatalf("loaded %v too soon", v.navigate)
	}
	a.ticks(5 * startAfter)
	if want := again(page, 1); len(v.navigate) != 1 || v.lastPage() != want {
		t.Fatalf("loaded %v, want %s once", v.navigate, want)
	}
	n.hidden = true // minimized and restored: it can be tried once more
	a.ticks(1)
	n.hidden = false
	a.ticks(1)
	if want := again(page, 2); len(v.navigate) != 2 || v.lastPage() != want {
		t.Fatalf("loaded %v, want %s next", v.navigate, want)
	}

	// A slow start that comes up, before the first load again or after it, is left alone from then on.
	for _, late := range []int{startAfter - 1, startAfter + 1} {
		a, v, _ = sleepy()
		a.watch(page, startAfter)
		a.ticks(late)
		sent := len(v.navigate)
		a.pageSays(pageNote{Host: "127.0.0.1:9", Title: "Murmur"})
		v.run()
		a.ticks(5 * startAfter)
		if len(v.navigate) != sent {
			t.Errorf("a page that came up after %d checks was loaded again: %v", late, v.navigate[sent:])
		}
	}

	// One moved before it said anything, as when its daemon came back on another port, keeps its time.
	a, v, _ = sleepy()
	a.watch(page, startAfter)
	a.ticks(startAfter - 1)
	moved := "http://127.0.0.1:10/#token=new"
	a.goTo(moved, true)
	v.run()
	a.ticks(startAfter - 1)
	if v.lastPage() != moved {
		t.Fatalf("loaded %v too soon after it moved", v.navigate)
	}
	a.ticks(1)
	if want := again(moved, 1); v.lastPage() != want {
		t.Fatalf("loaded %v, want %s last", v.navigate, want)
	}
}

// A page loaded again because its call hung says something as it goes, when that call is cut off.
// That isn't the new page being up, which is still watched (#1671).
func TestAPageBeingLeftDoesNotSpeakForTheNext(t *testing.T) {
	const page, was, is = "http://127.0.0.1:9/#token=tok", "127.0.0.1:9", "127.0.0.1:9?again=1"
	late := func() (*app, *sleepyView, *sleepyNative) {
		a, v, n := sleepy()
		a.watch(page, startAfter)
		a.ticks(startAfter)
		a.pageSays(pageNote{Host: "127.0.0.1:9", At: was, Title: "Murmur"})
		a.pageTyped(was)
		a.pageFailed(was)
		v.run()
		return a, v, n
	}
	a, v, n := late()
	a.ticks(5 * startAfter)
	if len(v.navigate) != 1 {
		t.Fatalf("loaded %v", v.navigate)
	}
	n.hidden = true
	a.ticks(1)
	n.hidden = false
	a.ticks(1)
	if want := again(page, 2); v.lastPage() != want {
		t.Fatalf("loaded %v, want %s once back in sight", v.navigate, want)
	}

	a, v, _ = late()
	a.pageFailed(is)
	v.run()
	a.ticks(failedAfter)
	if want := again(page, 2); v.lastPage() != want {
		t.Fatalf("loaded %v, want %s after its script failed too", v.navigate, want)
	}

	for name, at := range map[string]string{"the new page": is, "an older daemon's, which doesn't say where it is": ""} {
		a, v, n = late()
		a.pageSays(pageNote{Host: "127.0.0.1:9", At: at, Title: "Murmur"})
		v.run()
		n.hidden = true
		a.ticks(1)
		n.hidden = false
		a.ticks(5 * startAfter)
		if len(v.navigate) != 1 {
			t.Errorf("%s spoke, and was loaded again: %v", name, v.navigate)
		}
	}
}

func TestAgainIsANewAddressForTheSamePage(t *testing.T) {
	for page, want := range map[string]string{
		"http://127.0.0.1:5/#token=t&kept=%7B%7D&told=a,b": "http://127.0.0.1:5/?again=3#token=t&kept=%7B%7D&told=a,b",
		"http://127.0.0.1:5/?again=2#token=t":              "http://127.0.0.1:5/?again=3#token=t",
		"http://127.0.0.1:5/":                              "http://127.0.0.1:5/?again=3#",
	} {
		if got := again(page, 3); got != want {
			t.Errorf("again(%s) = %s, want %s", page, got, want)
		}
	}
}
