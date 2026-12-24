//go:build windows || darwin || (linux && desktop)

package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
	"github.com/a-Fig/murmur/internal/web"
)

// Nearly all of the app's memory is its web view's, whatever page it shows. So once nobody has been
// able to see the window for a while, the page is asked whether it can be let go, and if it holds
// nothing that would be lost, the web view goes. The app then asks the daemon for unread messages
// itself, and makes the web view again when the window can be seen, with the page where it was.
// docs/design/desktop.md has the reasons and the figures.

const (
	sleepAfter  = 60 // the checks in a row (frontEvery) that find the window out of sight before the page is asked, and asked again
	askEvery    = 15 // the checks between asking the daemon for unread messages: as often as a hidden page does
	retryAfter  = 5  // the checks before trying again to make a web view that couldn't be made
	drawnWithin = 3  // the checks after which a new page shows even if it hasn't said it is drawn
	plainAfter  = 3  // the checks a window in sight shows its picture for: one that takes no clicks any longer would look broken
	downFor     = 15 // the checks to wait for a daemon that is down before the page is opened without it: follow starts it again in 10
	reloadAfter = 10 // the checks a page made again has to say anything before it is loaded again: they say so within 2 (#1669)
	startAfter  = 30 // and the page the window opens with, whose engine and files may be cold (#1671)
	failedAfter = 2  // and one whose script couldn't be loaded, which says so: it never comes up by itself (#1671)
	failedTries = 5  // the times in a row that is tried: what broke it, a network changing, may still be going on
	maxKept     = 64 << 10
)

// sleeper is a window that can be without its web view: hostWindow, on Windows. On the UI thread.
type sleeper interface {
	sleep()
	wake() error
	uncover() // shows a web view made by wake, which hides until then under a picture of the last one
	plain()   // the picture goes
	pack()    // the picture takes less memory
	retheme() // the picture and colour go if the theme is no longer the page's, as it can change elsewhere
	onSight(func())
	setColour(c [3]byte, theme string) // the page's ground and theme, as it is let go
	onActivate(func())
}

// rest is what the app keeps for the page while there is none.
type rest struct {
	host, token string
	kept        string          // where the page was, as it wrote it for itself
	known       map[string]bool // the unread messages the person has been told of; nil, not yet asked
	checks      int
	wanted      int  // the checks in a row that found the window in sight, with no page yet
	asking      bool // the daemon has been asked for the unread messages and hasn't answered
}

// restNote is the page's answer to being asked whether it can be let go (sleep.js), which it gives
// only when it can.
type restNote struct {
	Host   string   `json:"host"`
	Token  string   `json:"token"`
	Kept   string   `json:"kept"`
	Unread []string `json:"unread"`
	Colour [3]int   `json:"colour"` // the page's ground: red, green and blue
	Theme  string   `json:"theme"`
}

// minded sees to whether the window has its page, once each check, and says whether it is without
// one. On the UI thread.
func (a *app) minded() bool {
	if a.sleeper == nil {
		return false
	}
	unseen := a.native.(interface{ unseen() bool }).unseen()
	if a.rest != nil {
		if !unseen {
			a.wake()
			return true
		}
		a.rest.wanted = 0
		a.sleeper.retheme()
		if a.rest.checks++; a.rest.checks%askEvery == 0 {
			a.checkUnread()
		}
		return true
	}
	if a.awake++; a.awake == drawnWithin {
		a.sleeper.uncover()
	}
	if a.silent != "" {
		a.stillSilent(unseen)
	}
	if !unseen {
		a.unseen, a.asked = 0, false
		return false
	}
	if a.unseen++; a.unseen%sleepAfter == 0 {
		a.asked = true
		a.w.Eval("window.murmurSleep && window.murmurSleep()")
	}
	return false
}

// pageSleeps lets the page go, once it has said it can be. Any page in the window can call it, so it
// counts only as an answer, and only for a page on this machine. Any goroutine.
func (a *app) pageSleeps(n restNote) {
	a.w.Dispatch(func() {
		a.heard()
		if !a.asked || a.rest != nil || !onLoopback(n.Host) || len(n.Kept) > maxKept {
			return
		}
		a.asked = false
		if !a.native.(interface{ unseen() bool }).unseen() {
			return
		}
		a.rest = &rest{host: n.Host, token: n.Token, kept: n.Kept, known: map[string]bool{}}
		for _, id := range n.Unread {
			a.rest.known[id] = true
		}
		a.sleeper.setColour([3]byte{byte(n.Colour[0]), byte(n.Colour[1]), byte(n.Colour[2])}, n.Theme)
		a.sleeper.sleep()
	})
}

func onLoopback(host string) bool {
	name, _, err := net.SplitHostPort(host)
	return err == nil && (name == "127.0.0.1" || name == "localhost")
}

// inSight wakes the window ahead of the next check, when something says it may be in sight. On the
// UI thread.
func (a *app) inSight() {
	if a.rest != nil && a.rest.wanted == 0 && !a.native.(interface{ unseen() bool }).unseen() {
		a.wake()
	}
}

// pageDrawn shows the page made in place of the last one, now that it is on the screen. Any goroutine.
func (a *app) pageDrawn() { a.w.Dispatch(a.sleeper.uncover) }

// wake opens the page again once its daemon answers. A page opened on one that is down would be the
// browser's own error, with where the page was lost. On the UI thread.
func (a *app) wake() {
	if a.rest.wanted == 0 {
		a.sleeper.retheme() // raised from under others, the window isn't painted, so isn't checked
	}
	if a.rest.wanted++; a.rest.wanted == plainAfter+1 { // the first is as it comes into sight
		a.sleeper.plain()
	}
	if a.waking {
		return
	}
	if a.retry > 0 {
		a.retry--
		return
	}
	if a.rest.wanted > downFor {
		a.openPage()
	} else if !a.rest.asking {
		a.checkUnread()
	}
}

// openPage makes the web view again and sends it to the page. Making it handles the window's
// messages meanwhile, checks among them. On the UI thread.
func (a *app) openPage() {
	if a.waking {
		return
	}
	a.waking = true
	err := a.sleeper.wake()
	a.waking = false
	if err != nil {
		log.Printf("the web view, made again: %v", err)
		a.retry = retryAfter
		return
	}
	page := a.rest.page()
	a.rest, a.behind, a.unseen, a.awake, a.asked = nil, 0, 0, 0, false
	a.w.Navigate(page)
	a.watch(page, reloadAfter)
}

// A page can end up drawing nothing and never answering, so it never sleeps again and shows nothing
// until the app is closed: seen once in some 3,000 wakes (#1669) and twice as the app opened
// (#1671). One way there is the machine's network addresses changing, even once, while the page's files
// load: the engine drops requests still waiting, loopback's too, and a page that loses a file of its
// script never runs it. The window's own script hears that (pageFailed), and the page is loaded again at
// once, a few times. Whether that is what happened in those three isn't known, so a page that only
// says nothing is loaded again too, once, when it has had as many checks as it is allowed, and once
// more each time the window comes into sight after that, so it is never stuck for good. A page that
// has said anything is never loaded again, and nor is one typed in, which the window's own script
// says even if the page's never ran: a page whose call hangs still draws where it was, composer and
// all. Being drawn doesn't count, for the same reason. A page whose daemon goes down after it loaded
// says so, as its calls fail, and follow opens one that can't be loaded at all every FollowEvery. One
// that is refused stays silent, and is loaded again once, which loses nothing.

// watch has page, just navigated to, loaded again if it says nothing for allowed checks. On the UI
// thread.
func (a *app) watch(page string, allowed int) {
	a.silent, a.allowed, a.quiet, a.tried, a.failed, a.fails = page, allowed, 0, false, false, 0
	a.moved(page)
}

// moved is the window having gone to page. The one it left may still speak: a call of its that hung
// fails as it goes, and it says so, which would pass for the new page being up. On the UI thread.
func (a *app) moved(page string) {
	a.left, a.at = a.at, whereIs(page)
	if a.left == a.at {
		a.left = "" // they can't be told apart, and a page in use must never be loaded again
	}
}

// whereIs is page's address as the page itself gives it: location.host + location.search.
func whereIs(page string) string {
	u, err := url.Parse(page)
	if err != nil {
		return ""
	}
	if u.RawQuery == "" {
		return u.Host
	}
	return u.Host + "?" + u.RawQuery
}

// pageSays takes a pageNote from the page, which says it is alive. Any goroutine.
func (a *app) pageSays(n pageNote) {
	a.w.Dispatch(func() { a.heardAt(n.At) })
	a.fromPage(n)
}

// pageTyped is someone having typed in the page, which then is never loaded again. Any goroutine.
func (a *app) pageTyped(at string) { a.w.Dispatch(func() { a.heardAt(at) }) }

// pageFailed is the page's script having failed to load. Any goroutine.
func (a *app) pageFailed(at string) {
	a.w.Dispatch(func() { a.failed = a.failed || !a.isLeft(at) })
}

// isLeft reports whether at is the page the window was last sent away from. An older daemon's page
// doesn't say where it is, and counts as the one shown. On the UI thread.
func (a *app) isLeft(at string) bool { return at != "" && at == a.left }

func (a *app) heardAt(at string) {
	if !a.isLeft(at) {
		a.heard()
	}
}

// heard is the page having said something, or someone having typed in it. On the UI thread.
func (a *app) heard() { a.silent = "" }

// stillSilent counts a check that finds the page still silent, and loads it again if its script failed
// to load, or once it has been silent too long. On the UI thread.
func (a *app) stillSilent(unseen bool) {
	if !unseen && a.unseen > 0 {
		a.tried, a.fails = false, 0 // it has come into sight: a page still silent can be tried again
	}
	a.quiet++
	switch {
	case a.failed && a.fails < failedTries && a.quiet >= failedAfter:
		a.fails++
		log.Print("the page couldn't load its script: loading it again")
	case !a.tried && a.quiet >= a.allowed:
		a.tried = true
		log.Printf("the page said nothing in %d checks: loading it again", a.allowed)
	default:
		return
	}
	a.failed, a.quiet = false, 0
	a.again++
	page := again(a.silent, a.again)
	a.w.Navigate(page)
	a.moved(page)
}

// again is page with a query of its own: a navigation to where the window already is, but for what
// follows the #, would only move within the page. The daemon serves the page whatever the query.
func again(page string, n int) string {
	head, frag, _ := strings.Cut(page, "#")
	head, _, _ = strings.Cut(head, "?")
	return head + "?again=" + strconv.Itoa(n) + "#" + frag
}

// page is the address that opens the page where it was, and says which unread messages the person has
// been told of. The page tells them of any others: they came while it was being opened (#1660).
func (r *rest) page() string {
	page := "http://" + r.host + "/#token=" + url.QueryEscape(r.token) + "&kept=" + url.QueryEscape(r.kept)
	if r.known != nil {
		page += "&told=" + strings.Join(slices.Sorted(maps.Keys(r.known)), ",")
	}
	return page
}

// goTo has the window open page when it wakes. The clone's own page, back on another port, opens
// where it was; another clone's starts afresh, and what is unread there already isn't news.
func (r *rest) goTo(page string, sameClone bool) {
	u, err := url.Parse(page)
	if err != nil {
		return
	}
	token, _, _ := strings.Cut(strings.TrimPrefix(u.Fragment, "token="), "&")
	r.host, r.token = u.Host, token
	if !sameClone {
		r.kept, r.known = "", nil
	}
}

// checkUnread asks the daemon for the unread messages, and tells the person of new ones. On the UI
// thread, which doesn't wait for the answer.
func (a *app) checkUnread() {
	r, host, token := a.rest, a.rest.host, a.rest.token
	r.asking = true
	go func() {
		list, err := askUnread(host, token)
		a.w.Dispatch(func() { a.gotUnread(r, host, list, err) })
	}()
}

func (a *app) gotUnread(r *rest, host string, list []web.UnreadMessage, err error) {
	r.asking = false
	if a.rest != r || r.host != host {
		return // the page is back, and tells of them itself, or it has moved
	}
	if errors.Is(err, errRefused) {
		a.openPage() // the page says what is wrong
		return
	}
	if err != nil {
		return // the daemon is down: follow starts it again
	}
	var notes []note
	known := map[string]bool{}
	for _, m := range list {
		known[m.ID] = true
		if r.known != nil && !r.known[m.ID] {
			notes = append(notes, note{Title: m.From, Body: m.Subject})
		}
	}
	r.known = known
	if len(notes) > 3 { // as the page sums them up (appNotes)
		notes = []note{{Title: brand.Product, Body: strconv.Itoa(len(notes)) + " new messages"}}
	}
	if r.wanted > 0 { // the count is the page's to give
		a.notify(notes, false)
		a.openPage()
		return
	}
	title := brand.Product
	if len(list) > 0 {
		title = fmt.Sprintf("(%d) %s", len(list), title)
	}
	a.mu.Lock()
	dark := a.dark == nil || *a.dark
	a.mu.Unlock()
	a.fromPage(pageNote{Title: title, Unread: len(list), Notes: notes, Dark: dark})
}

// errRefused is a daemon that is there and won't answer: the token isn't its own any more, or it is
// a version that has no such call.
var errRefused = errors.New("refused")

var unreadClient = &http.Client{
	Timeout:       10 * time.Second,
	Transport:     &http.Transport{DisableKeepAlives: true}, // no proxy: it is this machine's
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func askUnread(host, token string) ([]web.UnreadMessage, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+host+"/api/unread", nil)
	if err != nil {
		return nil, err
	}
	web.MarkApp(req, token)
	res, err := unreadClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusNotFound:
		return nil, errRefused
	default:
		return nil, errors.New(res.Status)
	}
	var got struct {
		Unread []web.UnreadMessage `json:"unread"`
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(&got)
	return got.Unread, err
}
