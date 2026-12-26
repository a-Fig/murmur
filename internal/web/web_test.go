package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
)

const testToken = "s3cret-token"

type fakeSource struct {
	mu        sync.Mutex
	state     State
	settings  Settings
	sets      int
	cursor    string
	actCursor string
	unmuted   [][2]string
	tagged    []string // each SetTags: addr +added -removed
	watched   []bool   // what Watched said of each State call
	inApp     []bool   // what InApp said of each State call
	restarts  int
	sends     []string // each Send: to: text
	read      []string // the IDs given to MarkRead
	left      []string // the groups given to LeaveGroup
	policies  []RepoPolicyChange
}

func (f *fakeSource) SetRepoPolicy(_ context.Context, change RepoPolicyChange) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.policies = append(f.policies, change)
	return nil
}

func (f *fakeSource) State(ctx context.Context) (State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.watched = append(f.watched, Watched(ctx))
	f.inApp = append(f.inApp, InApp(ctx))
	return f.state, nil
}

func (f *fakeSource) Messages(ctx context.Context, cursor string) ([]Message, string, []string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cursor = cursor
	return []Message{{ID: "m1", From: "quiet-otter", To: "*", ToKind: ToAll, Subject: "hi"}}, "c1", f.state.Account.Groups, nil
}

func (f *fakeSource) Unread(ctx context.Context) ([]UnreadMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.watched = append(f.watched, Watched(ctx))
	f.inApp = append(f.inApp, InApp(ctx))
	return []UnreadMessage{{ID: "m1", From: "quiet-otter", Subject: "the demo"}}, nil
}

func (f *fakeSource) Activity(ctx context.Context, cursor string) ([]Activity, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actCursor = cursor
	return []Activity{{ID: "a1", Kind: ActStatus, Who: "quiet-otter", Doing: "reading"}}, "a-c1", nil
}

func (f *fakeSource) Settings(ctx context.Context) (Settings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.settings, nil
}

func (f *fakeSource) SetSettings(ctx context.Context, s Settings) (Settings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sets++
	s.DefaultMinutes = 3
	f.settings = s
	return s, nil
}

func (f *fakeSource) Unmute(ctx context.Context, by, muted string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unmuted = append(f.unmuted, [2]string{by, muted})
	return nil
}

func (f *fakeSource) SetTags(ctx context.Context, addr string, add, remove []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tagged = append(f.tagged, addr+" +"+strings.Join(add, ",")+" -"+strings.Join(remove, ","))
	return nil
}

func (f *fakeSource) Restart(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.state.Version.Ready {
		return ErrNoUpdate
	}
	f.restarts++
	return nil
}

func (f *fakeSource) SetAccount(ctx context.Context, name string, nick *string) (Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if name == "taken" {
		return Account{}, errors.New("taken is taken")
	}
	if nick != nil && *nick == "taken-nick" {
		return Account{}, errors.New("taken-nick is taken")
	}
	kept := f.state.Account.Nick
	if nick != nil {
		kept = *nick
	}
	f.state.Account = Account{Name: name, Addr: "tyler-laptop-3f2a/human", Nick: kept}
	return f.state.Account, nil
}

func (f *fakeSource) SetColor(ctx context.Context, color int) (Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if color == 3 {
		return Account{}, errors.New("maya has that colour")
	}
	f.state.Account.Color = color
	return f.state.Account, nil
}

func (f *fakeSource) SetNick(ctx context.Context, nick string) (Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if nick == "x" {
		return Account{}, errors.New(`"x" can't be a nickname`)
	}
	f.state.Account.Nick = nick
	return f.state.Account, nil
}

// noFile makes an error ErrNoFile without adding to what it says.
type noFile struct{}

func (noFile) Error() string        { return "" }
func (noFile) Is(target error) bool { return target == ErrNoFile }

func (f *fakeSource) File(ctx context.Context, id string, index int) (string, []byte, error) {
	if id == "later" {
		return "", nil, errors.New("that file couldn't be fetched just now")
	}
	if id != "abc123" || index != 1 {
		return "", nil, fmt.Errorf("that file isn't here%w", noFile{})
	}
	return "shot one.png", []byte("<script>alert(1)</script>"), nil
}

func (f *fakeSource) Send(ctx context.Context, to, text string, files []Upload) (Sent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sends = append(f.sends, to+": "+text)
	for _, u := range files {
		f.sends = append(f.sends, fmt.Sprintf("file %s: %s", u.Name, u.Data))
	}
	if strings.Contains(text, "secret") {
		return Sent{}, errors.New("not sent: it looks like a secret")
	}
	return Sent{ID: "abc123", Note: "a note"}, nil
}

func (f *fakeSource) LeaveGroup(ctx context.Context, group string) (Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.left = append(f.left, group)
	return Account{Name: "ada", Left: f.left}, nil
}

func (f *fakeSource) MarkRead(ctx context.Context, ids []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.read = append(f.read, ids...)
	return nil
}

// seen returns what the source has been handed, under its lock: the server wrote it on another
// goroutine.
func (f *fakeSource) seen() (sets int, cursor string, unmuted [][2]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sets, f.cursor, append([][2]string(nil), f.unmuted...)
}

func newFake() *fakeSource {
	return &fakeSource{
		state: State{Device: "tyler-laptop-3f2a", Devices: []Device{{
			ID: "tyler-laptop-3f2a", Self: true, Reachable: true,
			Sessions: []Session{
				{Name: "quiet-otter", Agent: "claude-code", Branch: "web-page"},
				{Name: "brave-heron", Agent: "codex", Branch: "-x"},
			},
		}}},
		settings: Settings{Wake: Wake{When: WakeWithin}, Busy: BusySubject, DefaultMinutes: 3},
	}
}

type harness struct {
	t    *testing.T
	srv  *httptest.Server
	port string
}

func start(t *testing.T, src Source, lookup LookupPRs) *harness {
	t.Helper()
	srv := httptest.NewServer(NewWithGitHub(src, testToken, lookup, nil))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	return &harness{t: t, srv: srv, port: u.Port()}
}

// do sends a request with the given Host header and token ("" for none).
func (h *harness) do(method, path, host, token, body string) *http.Response {
	h.t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, h.srv.URL+path, r)
	if err != nil {
		h.t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := h.srv.Client().Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func (h *harness) ok(method, path, body string) *http.Response {
	h.t.Helper()
	resp := h.do(method, path, "127.0.0.1:"+h.port, testToken, body)
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(resp.Body)
		h.t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, b)
	}
	return resp
}

func decode[T any](t *testing.T, resp *http.Response) T {
	t.Helper()
	var v T
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func noPRs(context.Context) (map[string]PR, error) { return nil, nil }

func noCORS(t *testing.T, resp *http.Response) {
	t.Helper()
	for k := range resp.Header {
		if strings.HasPrefix(strings.ToLower(k), "access-control-") {
			t.Errorf("%s %s sent %s", resp.Request.Method, resp.Request.URL.Path, k)
		}
	}
}

// Every call under /api/ needs the page's token, writes too and before the body is looked at:
// each route gets a body that would work, and none of them reaches the source or the update
// setting. The same calls with the token, from a page on another site's name for loopback, are
// refused too. The table is every /api/ route web.go registers, so a new one can't be left out.
func TestTokenRequired(t *testing.T) {
	f, u := newFake(), &fakeUpdates{}
	server := NewWithGitHub(f, testToken, noPRs, nil)
	server.WithUpdates(u)
	srv := httptest.NewServer(server)
	t.Cleanup(srv.Close)
	addr, _ := url.Parse(srv.URL)
	h := &harness{t: t, srv: srv, port: addr.Port()}
	host := "127.0.0.1:" + h.port
	routes := []struct{ method, path, body string }{
		{"GET", "/api/state", ""},
		{"GET", "/api/messages", ""},
		{"GET", "/api/unread", ""},
		{"GET", "/api/activity", ""},
		{"GET", "/api/settings", ""},
		{"PUT", "/api/settings", `{"wake":{"when":"never"}}`},
		{"GET", "/api/settings/all", ""},
		{"PUT", "/api/settings/all", `{"receiveFiles":true}`},
		{"PATCH", "/api/repo-policy", `{"autoRotate":true}`},
		{"GET", "/api/preferences", ""},
		{"POST", "/api/preferences", `{"onlyMine":true}`},
		{"PATCH", "/api/preferences", `{"onlyMine":true}`},
		{"POST", "/api/unmute", `{"by":"a-b","muted":"c-d"}`},
		{"POST", "/api/tags", `{"addr":"laptop/a","add":["x"],"remove":[]}`},
		{"POST", "/api/restart", ""},
		{"GET", "/api/updates", ""},
		{"PUT", "/api/updates", `{"choice":"off"}`},
		{"POST", "/api/updates/back", ""},
		{"POST", "/api/updates/install", `{"version":"0.4.0"}`},
		{"PUT", "/api/account", `{"name":"ada"}`},
		{"PUT", "/api/nick", `{"nick":"ada"}`},
		{"PUT", "/api/color", `{"color":2}`},
		{"POST", "/api/send", `{"to":"*","text":"hi"}`},
		{"GET", "/api/file", ""},
		{"POST", "/api/read", `{"ids":["m1"]}`},
		{"POST", "/api/groups/leave", `{"group":"group:ui"}`},
		{"GET", "/api/repos", ""},
		{"POST", "/api/repos/open", `{"id":"b2"}`},
		{"GET", "/api/health", ""},
	}
	src, err := os.ReadFile("web.go")
	if err != nil {
		t.Fatal(err)
	}
	registered := regexp.MustCompile(`s\.mux\.HandleFunc\("([A-Z]+) (/api/[^"]*)"`).FindAllStringSubmatch(string(src), -1)
	if len(registered) == 0 {
		t.Fatal("found no /api/ routes in web.go")
	}
	for _, r := range registered {
		listed := false
		for _, c := range routes {
			listed = listed || (c.method == r[1] && c.path == r[2])
		}
		if !listed {
			t.Errorf("%s %s is registered but not in the table", r[1], r[2])
		}
	}
	for _, c := range routes {
		for _, token := range []string{"", "wrong", testToken + "x", strings.ToUpper(testToken)} {
			if resp := h.do(c.method, c.path, host, token, c.body); resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("%s %s with token %q: %d, want 401", c.method, c.path, token, resp.StatusCode)
			} else if b, _ := io.ReadAll(resp.Body); string(b) != `{"error":"missing or wrong token"}`+"\n" {
				t.Errorf("%s %s with token %q answered %s", c.method, c.path, token, b)
			}
		}
		if resp := h.do(c.method, c.path, "evil.example:"+h.port, testToken, c.body); resp.StatusCode != http.StatusMisdirectedRequest {
			t.Errorf("%s %s with another Host: %d, want 421", c.method, c.path, resp.StatusCode)
		}
	}
	f.mu.Lock()
	if len(f.sends)+len(f.read)+len(f.left)+len(f.unmuted)+len(f.tagged)+len(f.policies) != 0 || f.sets != 0 || f.restarts != 0 || f.state.Account.Name != "" {
		t.Errorf("a refused call reached the source: %+v", f)
	}
	f.mu.Unlock()
	if len(u.sets) != 0 || u.backs != 0 || len(u.installs) != 0 {
		t.Errorf("a refused call reached the update setting: sets %v, backs %d, installs %v", u.sets, u.backs, u.installs)
	}
	for _, path := range []string{"/api/state", "/api/messages", "/api/settings"} {
		h.ok("GET", path, "")
	}
	// The token goes in the header only: not as a query parameter, not without "Bearer".
	if resp := h.do("GET", "/api/state?token="+testToken, host, "", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("token in query: %d, want 401", resp.StatusCode)
	}
	req, _ := http.NewRequest("GET", h.srv.URL+"/api/state", nil)
	req.Header.Set("Authorization", testToken)
	if resp, _ := h.srv.Client().Do(req); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("token without Bearer: %d, want 401", resp.StatusCode)
		resp.Body.Close()
	}
	// An empty token configured is no token: nothing gets in.
	empty := httptest.NewServer(NewWithGitHub(newFake(), "", noPRs, nil))
	defer empty.Close()
	req, _ = http.NewRequest("GET", empty.URL+"/api/state", nil)
	req.Header.Set("Authorization", "Bearer ")
	if resp, _ := empty.Client().Do(req); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("server with empty token: %d, want 401", resp.StatusCode)
		resp.Body.Close()
	}

	// The page itself loads without the token, so it can read it from the fragment.
	for _, path := range []string{"/", "/assets/app.js", "/assets/style.css",
		"/assets/icons.js", "/assets/favicon.svg", "/assets/fonts/inter-latin-wght-normal.woff2",
		"/assets/fonts/rubik-latin-wght-normal.woff2", "/assets/THIRD_PARTY_NOTICES"} {
		if resp := h.do("GET", path, host, "", ""); resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s without token: %d, want 200", path, resp.StatusCode)
		}
	}
	// The page is native modules (#1015), and the browser fetches each one without the token, with a
	// script's content type: a module served as anything else is refused.
	modules, err := fs.Glob(static, "static/assets/*.js")
	if err != nil || len(modules) < 2 {
		t.Fatalf("page modules: %v, %v", modules, err)
	}
	for _, m := range modules {
		path := strings.TrimPrefix(m, "static")
		resp := h.do("GET", path, host, "", "")
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s without token: %d, want 200", path, resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); ct != "text/javascript; charset=utf-8" {
			t.Errorf("GET %s: content type %q, want %q", path, ct, "text/javascript; charset=utf-8")
		}
	}
	if resp := h.do("GET", "/assets/missing.js", host, "", ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET /assets/missing.js: %d, want 404", resp.StatusCode)
	}
	if resp := h.do("GET", "/assets/", host, "", ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET /assets/: %d, want 404 (no listing)", resp.StatusCode)
	}
}

func TestNoCORS(t *testing.T) {
	h := start(t, newFake(), noPRs)
	host := "127.0.0.1:" + h.port
	for _, c := range []struct{ method, path, token string }{
		{"GET", "/", ""}, {"GET", "/api/state", testToken}, {"GET", "/api/state", ""},
		{"OPTIONS", "/api/state", ""}, {"OPTIONS", "/api/settings", testToken},
	} {
		req, _ := http.NewRequest(c.method, h.srv.URL+c.path, nil)
		req.Host = host
		req.Header.Set("Origin", "https://evil.example")
		req.Header.Set("Access-Control-Request-Method", "PUT")
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		resp, err := h.srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		noCORS(t, resp)
		resp.Body.Close()
	}
}

func TestHostCheck(t *testing.T) {
	h := start(t, newFake(), noPRs)
	for _, host := range []string{"127.0.0.1:" + h.port, "localhost:" + h.port, "LocalHost:" + h.port} {
		for _, path := range []string{"/", "/api/state"} {
			if resp := h.do("GET", path, host, testToken, ""); resp.StatusCode != http.StatusOK {
				t.Errorf("Host %q, GET %s: %d, want 200", host, path, resp.StatusCode)
			}
		}
	}
	other := "1"
	if h.port == "1" {
		other = "2"
	}
	for _, host := range []string{
		"evil.example:" + h.port, // a rebound name: the browser sends the attacker's host
		"evil.example",
		"127.0.0.1",
		"localhost",
		"127.0.0.1:" + other,
		"127.0.0.1:" + h.port + ".evil.example",
		"[::1]:" + h.port,
		"0.0.0.0:" + h.port,
	} {
		for _, path := range []string{"/", "/assets/app.js", "/api/state"} {
			resp := h.do("GET", path, host, testToken, "")
			if resp.StatusCode != http.StatusMisdirectedRequest {
				t.Errorf("Host %q, GET %s: %d, want 421", host, path, resp.StatusCode)
			}
			if b, _ := io.ReadAll(resp.Body); strings.Contains(string(b), "quiet-otter") {
				t.Errorf("Host %q, GET %s leaked state", host, path)
			}
		}
	}
	// Without a listener's address to compare against, nothing is accepted.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/", nil)
	NewWithGitHub(newFake(), testToken, noPRs, nil).ServeHTTP(rec, req)
	if rec.Code != http.StatusMisdirectedRequest {
		t.Errorf("request with no local address: %d, want 421", rec.Code)
	}
}

// A repo policy change names one setting (#1285 added automatic rotation to the two before it).
func TestARepoPolicyChangeNamesOneSetting(t *testing.T) {
	src := newFake()
	h := start(t, src, noPRs)
	h.ok("PATCH", "/api/repo-policy", `{"autoRotate":true}`)
	h.ok("PATCH", "/api/repo-policy", `{"autoRotate":false}`)
	h.ok("PATCH", "/api/repo-policy", `{"allowSubagents":false}`)
	h.ok("PATCH", "/api/repo-policy", `{"allowSubagents":true}`)
	for _, body := range []string{`{}`, `{"autoRotate":true,"allowFiles":true}`, `{"autoRotate":false,"encryptionMode":"team"}`, `{"allowSubagents":false,"allowFiles":true}`} {
		if resp := h.do("PATCH", "/api/repo-policy", "127.0.0.1:"+h.port, testToken, body); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("PATCH %s: %d, want 400", body, resp.StatusCode)
		}
	}
	src.mu.Lock()
	defer src.mu.Unlock()
	if len(src.policies) != 4 || src.policies[0].AutoRotate == nil || !*src.policies[0].AutoRotate ||
		src.policies[1].AutoRotate == nil || *src.policies[1].AutoRotate ||
		src.policies[2].AllowSubagents == nil || *src.policies[2].AllowSubagents ||
		src.policies[3].AllowSubagents == nil || !*src.policies[3].AllowSubagents {
		t.Fatalf("the source was asked for %+v", src.policies)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	src := newFake()
	h := start(t, src, noPRs)
	want := Settings{
		Wake: Wake{When: WakeWithin, Minutes: 7},
		SessionWake: map[string]Wake{
			"quiet-otter": {When: WakeNever},
			"brave-heron": {When: WakeAlways},
			"amber-finch": {When: WakeWithin},
		},
		Busy:        BusyWhole,
		SessionBusy: map[string]string{"quiet-otter": BusySubject, "brave-heron": BusyWhole},
	}
	body, _ := json.Marshal(want)
	saved := decode[Settings](t, h.ok("PUT", "/api/settings", string(body)))
	want.DefaultMinutes = 3 // reported by the source, whatever was sent
	if !reflect.DeepEqual(saved, want) {
		t.Errorf("PUT returned %+v, want %+v", saved, want)
	}
	got := decode[Settings](t, h.ok("GET", "/api/settings", ""))
	if !reflect.DeepEqual(got, want) {
		t.Errorf("GET returned %+v, want %+v", got, want)
	}

	sets, _, _ := src.seen()
	for _, bad := range []string{
		`{"wake":{"when":"sometimes"}}`,
		`{"wake":{"when":"always","minutes":5}}`,
		`{"wake":{"when":"within","minutes":-1}}`,
		`{"wake":{"when":"within","minutes":1441}}`,
		`{"wake":{"when":"never"},"sessionWake":{"quiet-otter":{"when":"maybe"}}}`,
		`{"wake":{"when":"never"},"sessionWake":{"":{"when":"never"}}}`,
		`{"wake":{"when":"never"},"extra":true}`,
		`{"wake":{"when":"never"},"busy":"everything"}`,
		`{"wake":{"when":"never"},"busy":5}`,
		`{"wake":{"when":"never"},"sessionBusy":{"quiet-otter":""}}`,
		`{"wake":{"when":"never"},"sessionBusy":{"quiet-otter":"maybe"}}`,
		`{"wake":{"when":"never"},"sessionBusy":{"":"whole"}}`,
		`{"wake":`,
		``,
	} {
		resp := h.do("PUT", "/api/settings", "127.0.0.1:"+h.port, testToken, bad)
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("PUT %s: %d, want 400", bad, resp.StatusCode)
		}
	}
	if after, _, _ := src.seen(); after != sets {
		t.Errorf("invalid settings reached the source")
	}
	if got := decode[Settings](t, h.ok("GET", "/api/settings", "")); !reflect.DeepEqual(got, want) {
		t.Errorf("after rejected PUTs, GET returned %+v, want %+v", got, want)
	}
}

func TestMessagesAndUnmute(t *testing.T) {
	src := newFake()
	src.state.Account.Groups = []string{"group:wolf-pack"}
	h := start(t, src, noPRs)
	got := decode[messagesResponse](t, h.ok("GET", "/api/messages?cursor=abc", ""))
	_, cursor, _ := src.seen()
	if cursor != "abc" || got.Cursor != "c1" || len(got.Messages) != 1 || got.Messages[0].ToKind != ToAll || !reflect.DeepEqual(got.Groups, []string{"group:wolf-pack"}) {
		t.Errorf("messages: source saw cursor %q, page got %+v", cursor, got)
	}
	if resp := h.do("GET", "/api/messages?cursor="+strings.Repeat("x", 300), "127.0.0.1:"+h.port, testToken, ""); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("long cursor: %d, want 400", resp.StatusCode)
	}

	h.ok("POST", "/api/unmute", `{"by":"quiet-otter","muted":"dusty-lynx"}`)
	if _, _, unmuted := src.seen(); !reflect.DeepEqual(unmuted, [][2]string{{"quiet-otter", "dusty-lynx"}}) {
		t.Errorf("unmuted %v", unmuted)
	}
	for _, bad := range []string{`{"by":"quiet-otter"}`, `{"muted":"x"}`, `nope`} {
		if resp := h.do("POST", "/api/unmute", "127.0.0.1:"+h.port, testToken, bad); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("unmute %s: %d, want 400", bad, resp.StatusCode)
		}
	}
	if resp := h.do("GET", "/api/unmute", "127.0.0.1:"+h.port, testToken, ""); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET /api/unmute: %d, want 405", resp.StatusCode)
	}
}

func TestIndex(t *testing.T) {
	h := start(t, newFake(), noPRs)
	resp := h.ok("GET", "/", "")
	b, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(b), "<title>"+brand.Product+"</title>") {
		t.Errorf("index doesn't carry the brand name:\n%s", b)
	}
	if !strings.Contains(string(b), `data-theme="dim"`) {
		t.Errorf("index doesn't start in Dim:\n%s", b)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") {
		t.Errorf("CSP = %q", csp)
	}
	if rp := resp.Header.Get("Referrer-Policy"); rp != "no-referrer" {
		t.Errorf("Referrer-Policy = %q", rp)
	}
}

// pollPRs fetches state until cond holds for its PRs, or fails after a few seconds.
func pollPRs(t *testing.T, h *harness, cond func(map[string]PR) bool) map[string]PR {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		st := decode[stateResponse](t, h.ok("GET", "/api/state", ""))
		if cond(st.PRs) {
			return st.PRs
		}
		if time.Now().After(deadline) {
			t.Fatalf("PRs never settled; last %+v", st.PRs)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// One listing answers for every branch, however many sessions there are, and later polls are
// answered from it: the page costs GitHub the same whatever the bus says (#43).
func TestPRLookup(t *testing.T) {
	var asked atomic.Int32
	lookup := func(ctx context.Context) (map[string]PR, error) {
		asked.Add(1)
		return map[string]PR{
			"web-page":  {Number: 36, Draft: true, URL: "https://github.com/a-Fig/murmur/pull/36"},
			"elsewhere": {Number: 37, URL: "https://github.com/a-Fig/murmur/pull/37"}, // no session is on it
		}, nil
	}
	src := newFake()
	for i := range 500 {
		src.state.Devices[0].Sessions = append(src.state.Devices[0].Sessions, Session{Name: fmt.Sprint("s", i), Branch: fmt.Sprint("branch-", i)})
	}
	h := start(t, src, lookup)
	prs := pollPRs(t, h, func(p map[string]PR) bool { return len(p) > 0 })
	if want := (PR{Number: 36, Draft: true, URL: "https://github.com/a-Fig/murmur/pull/36"}); prs["web-page"] != want || len(prs) != 1 {
		t.Errorf("prs = %+v", prs)
	}
	for range 5 {
		h.ok("GET", "/api/state", "")
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("GitHub was asked %d times for 502 sessions over several polls, want once", n)
	}
}

// With no session on a branch there is no PR to show, and GitHub is asked nothing.
func TestPRLookupNoBranches(t *testing.T) {
	var asked atomic.Int32
	src := newFake()
	for i := range src.state.Devices[0].Sessions {
		src.state.Devices[0].Sessions[i].Branch = ""
	}
	h := start(t, src, func(ctx context.Context) (map[string]PR, error) {
		asked.Add(1)
		return nil, nil
	})
	for range 3 {
		h.ok("GET", "/api/state", "")
	}
	time.Sleep(100 * time.Millisecond)
	if n := asked.Load(); n != 0 {
		t.Errorf("GitHub was asked %d times with no branch to show", n)
	}
}

// With no gh on PATH, the real lookup fails, and the page still gets its state.
func TestGHMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	prs, err := GH(t.TempDir())(context.Background())
	if err == nil || prs != nil {
		t.Fatalf("GH with no gh on PATH = %v, %v; want an error", prs, err)
	}
	h := start(t, newFake(), GH(t.TempDir()))
	st := decode[stateResponse](t, h.ok("GET", "/api/state", ""))
	if len(st.Devices) != 1 {
		t.Errorf("state = %+v", st)
	}
	time.Sleep(100 * time.Millisecond)
	if st := decode[stateResponse](t, h.ok("GET", "/api/state", "")); len(st.PRs) != 0 {
		t.Errorf("PRs with no gh: %+v", st.PRs)
	}
}

func TestPRURLMustBeHTTPS(t *testing.T) {
	lookup := func(ctx context.Context) (map[string]PR, error) {
		return map[string]PR{"web-page": {Number: 1, URL: "javascript:alert(1)"}}, nil
	}
	h := start(t, newFake(), lookup)
	prs := pollPRs(t, h, func(p map[string]PR) bool { return len(p) > 0 })
	if prs["web-page"].URL != "" {
		t.Errorf("non-https PR URL passed through: %q", prs["web-page"].URL)
	}
}

// A page in a tab nobody can see says so, and the source hears it: a daemon lets only a page
// someone can see keep it running.
func TestHiddenPageIsNotWatched(t *testing.T) {
	src := newFake()
	h := start(t, src, noPRs)
	h.ok("GET", "/api/state", "")
	req, _ := http.NewRequest("GET", h.srv.URL+"/api/state", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("X-Page-Hidden", "1")
	resp, err := h.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("hidden page's call: %d", resp.StatusCode)
	}
	src.mu.Lock()
	defer src.mu.Unlock()
	if !reflect.DeepEqual(src.watched, []bool{true, false}) {
		t.Errorf("watched = %v, want [true false]: a visible page's call, then a hidden one's", src.watched)
	}
}

// The desktop app's page says so, hidden or not, and isn't watched while hidden (#23).
func TestAppPageSaysSo(t *testing.T) {
	src := newFake()
	h := start(t, src, noPRs)
	for _, hidden := range []bool{false, true} {
		req, _ := http.NewRequest("GET", h.srv.URL+"/api/state", nil)
		req.Header.Set("Authorization", "Bearer "+testToken)
		req.Header.Set("X-Page-App", "1")
		if hidden {
			req.Header.Set("X-Page-Hidden", "1")
		}
		resp, err := h.srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	src.mu.Lock()
	defer src.mu.Unlock()
	if !reflect.DeepEqual(src.inApp, []bool{true, true}) || !reflect.DeepEqual(src.watched, []bool{true, false}) {
		t.Errorf("inApp = %v, watched = %v; want [true true] and [true false]", src.inApp, src.watched)
	}
}

// The desktop app asks for the unread messages itself while its page is let go: a call from the app,
// with nobody looking.
func TestUnreadForTheAppWithNoPage(t *testing.T) {
	src := newFake()
	h := start(t, src, noPRs)
	req, _ := http.NewRequest("GET", h.srv.URL+"/api/unread", nil)
	MarkApp(req, testToken)
	resp, err := h.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if got := strings.TrimSpace(string(body)); got != `{"unread":[{"id":"m1","from":"quiet-otter","subject":"the demo"}]}` {
		t.Errorf("unread: %d %s", resp.StatusCode, got)
	}
	src.mu.Lock()
	defer src.mu.Unlock()
	if !reflect.DeepEqual(src.inApp, []bool{true}) || !reflect.DeepEqual(src.watched, []bool{false}) {
		t.Errorf("inApp = %v, watched = %v; want [true] and [false]", src.inApp, src.watched)
	}
}

// The page learns the daemon's version and any newer release from the state, and asks for the
// restart onto an installed one (#240).
func TestVersionAndRestart(t *testing.T) {
	src := newFake()
	src.state.Version = Version{Running: "0.3.0", Latest: "0.3.1", Off: true, CanInstall: true}
	h := start(t, src, noPRs)
	got := decode[stateResponse](t, h.ok("GET", "/api/state", ""))
	if got.Version != src.state.Version {
		t.Errorf("version %+v, want %+v", got.Version, src.state.Version)
	}

	host := "127.0.0.1:" + h.port
	if resp := h.do("POST", "/api/restart", host, testToken, ""); resp.StatusCode != http.StatusConflict {
		t.Errorf("restart with nothing installed: %d, want 409", resp.StatusCode)
	}
	src.mu.Lock()
	src.state.Version.Ready = true
	src.mu.Unlock()
	h.ok("POST", "/api/restart", "")
	src.mu.Lock()
	defer src.mu.Unlock()
	if src.restarts != 1 {
		t.Errorf("restarts %d, want 1", src.restarts)
	}
	if resp := h.do("GET", "/api/restart", host, testToken, ""); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET /api/restart: %d, want 405", resp.StatusCode)
	}
}

func TestSplitText(t *testing.T) {
	long := strings.Repeat("word ", 40) // 200 runes
	for _, c := range []struct{ in, subject, body string }{
		{"one line", "one line", ""},
		{"  trimmed  \n", "trimmed", ""},
		{"first\nsecond\n\nthird", "first", "second\n\nthird"},
		{"first\r\nsecond", "first", "second"},
		// Cut where the last word before MaxSubject ends: "word " repeats, so 3 runes back.
		{long, strings.Repeat("word ", 13) + "word…", strings.TrimSpace(long)},
		{long + "\nmore", strings.Repeat("word ", 13) + "word…", long + "\nmore"},
		// The last space is 8 runes in: no place to cut, so the cut stays mid-word.
		{"abcdefgh " + strings.Repeat("é", 100), "abcdefgh " + strings.Repeat("é", 62) + "…", "abcdefgh " + strings.Repeat("é", 100)},
		// Multi-byte text: the last space is 20 runes in but 40 bytes in, and a byte count would
		// call it past half and cut there.
		{strings.Repeat("é", 20) + " " + strings.Repeat("é", 100), strings.Repeat("é", 20) + " " + strings.Repeat("é", 50) + "…", strings.Repeat("é", 20) + " " + strings.Repeat("é", 100)},
		{strings.Repeat("é", 200), strings.Repeat("é", MaxSubject-1) + "…", strings.Repeat("é", 200)},
	} {
		subject, body := SplitText(c.in)
		if subject != c.subject || body != c.body {
			t.Errorf("SplitText(%q) = %q, %q; want %q, %q", c.in, subject, body, c.subject, c.body)
		}
		if n := len([]rune(subject)); n > MaxSubject {
			t.Errorf("SplitText(%q): a subject of %d runes", c.in, n)
		}
	}
}

// The account's calls go through to the source, and what it refuses comes back in its own words,
// for the page to show.
func TestAccountAndSendCalls(t *testing.T) {
	f := newFake()
	h := start(t, f, noPRs)
	send := func(body string) (int, string) {
		t.Helper()
		resp := h.do("POST", "/api/send", "127.0.0.1:"+h.port, testToken, body)
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	f.mu.Lock()
	f.state.Account = Account{
		Suggested: "ada",
		Offers:    []AccountOffer{{Name: "tyler", Nick: "tyler-laptop", Repo: "a-Fig/murmur"}},
	}
	f.mu.Unlock()
	resp := h.do("GET", "/api/state", "127.0.0.1:"+h.port, testToken, "")
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var st State
	if resp.StatusCode != http.StatusOK || json.Unmarshal(b, &st) != nil || len(st.Account.Offers) != 1 || st.Account.Offers[0].Nick != "tyler-laptop" {
		t.Fatalf("offers in /api/state: %d %s", resp.StatusCode, b)
	}

	resp = h.do("PUT", "/api/account", "127.0.0.1:"+h.port, testToken, `{"name":"taken"}`)
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(b), "taken is taken") {
		t.Errorf("a refused name: %d %s", resp.StatusCode, b)
	}
	resp = h.do("PUT", "/api/account", "127.0.0.1:"+h.port, testToken, `{"name":"ada","nick":"taken-nick"}`)
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(b), "taken-nick is taken") {
		t.Errorf("a refused nick: %d %s", resp.StatusCode, b)
	}
	resp = h.do("PUT", "/api/account", "127.0.0.1:"+h.port, testToken, `{"name":"ada","nick":" ada-mbp "}`)
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	var a1 Account
	if resp.StatusCode != http.StatusOK || json.Unmarshal(b, &a1) != nil || a1.Name != "ada" || a1.Nick != "ada-mbp" {
		t.Errorf("a name and nick: %d %s", resp.StatusCode, b)
	}
	resp = h.do("PUT", "/api/account", "127.0.0.1:"+h.port, testToken, `{"name":"ada"}`)
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	var a2 Account
	if resp.StatusCode != http.StatusOK || json.Unmarshal(b, &a2) != nil || a2.Name != "ada" || a2.Nick != "ada-mbp" {
		t.Errorf("omitting nick should preserve existing nick: %d %s", resp.StatusCode, b)
	}
	resp = h.do("PUT", "/api/account", "127.0.0.1:"+h.port, testToken, `{"name":"ada","nick":""}`)
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	var a3 Account
	if resp.StatusCode != http.StatusOK || json.Unmarshal(b, &a3) != nil || a3.Name != "ada" || a3.Nick != "" {
		t.Errorf("empty nick should clear existing nick: %d %s", resp.StatusCode, b)
	}

	code, body := send(`{"to":"quiet-otter","text":"hello there"}`)
	var sent Sent
	if code != http.StatusOK || json.Unmarshal([]byte(body), &sent) != nil || sent.ID != "abc123" || sent.Note != "a note" {
		t.Errorf("a send: %d %s", code, body)
	}
	if code, body := send(`{"to":"quiet-otter","text":"my secret"}`); code != http.StatusBadRequest || !strings.Contains(body, "looks like a secret") {
		t.Errorf("a refused send: %d %s", code, body)
	}
	for _, bad := range []string{`{"to":"","text":"x"}`, `{"to":"x","text":"  "}`, `{"to":"x"}`, `{"to":"x","text":"y","extra":1}`, `not json`} {
		if code, _ := send(bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want a refusal", bad, code)
		}
	}
	f.mu.Lock()
	sends := append([]string(nil), f.sends...)
	f.mu.Unlock()
	if !reflect.DeepEqual(sends, []string{"quiet-otter: hello there", "quiet-otter: my secret"}) {
		t.Errorf("the source was sent: %q", sends)
	}

	resp = h.do("POST", "/api/read", "127.0.0.1:"+h.port, testToken, `{"ids":["m1","m2"]}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("marking read: %d", resp.StatusCode)
	}
	f.mu.Lock()
	read := append([]string(nil), f.read...)
	f.mu.Unlock()
	if !reflect.DeepEqual(read, []string{"m1", "m2"}) {
		t.Errorf("marked read: %q", read)
	}

	resp = h.do("POST", "/api/groups/leave", "127.0.0.1:"+h.port, testToken, `{"group":"group:ui"}`)
	var acct Account
	json.NewDecoder(resp.Body).Decode(&acct)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !reflect.DeepEqual(acct.Left, []string{"group:ui"}) {
		t.Errorf("leaving a group: %d, account left %q", resp.StatusCode, acct.Left)
	}
}

// The page sets and clears this device's nickname (#533); a refused one says why.
func TestNickCall(t *testing.T) {
	f := newFake()
	h := start(t, f, noPRs)
	put := func(body string) (int, Account, string) {
		t.Helper()
		resp := h.do("PUT", "/api/nick", "127.0.0.1:"+h.port, testToken, body)
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var a Account
		json.Unmarshal(b, &a)
		return resp.StatusCode, a, string(b)
	}
	if code, a, b := put(`{"nick":" tyler "}`); code != http.StatusOK || a.Nick != "tyler" {
		t.Errorf("setting it: %d %s", code, b)
	}
	if code, _, b := put(`{"nick":"x"}`); code != http.StatusBadRequest || !strings.Contains(b, "can't be a nickname") {
		t.Errorf("a refused one: %d %s", code, b)
	}
	if code, a, b := put(`{"nick":""}`); code != http.StatusOK || a.Nick != "" {
		t.Errorf("clearing it: %d %s", code, b)
	}
}

// The page picks this device's colour (#573); a refused one says why.
func TestColorCall(t *testing.T) {
	f := newFake()
	h := start(t, f, noPRs)
	put := func(body string) (int, Account, string) {
		t.Helper()
		resp := h.do("PUT", "/api/color", "127.0.0.1:"+h.port, testToken, body)
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var a Account
		json.Unmarshal(b, &a)
		return resp.StatusCode, a, string(b)
	}
	if code, a, b := put(`{"color":5}`); code != http.StatusOK || a.Color != 5 {
		t.Errorf("picking one: %d %s", code, b)
	}
	if code, _, b := put(`{"color":3}`); code != http.StatusBadRequest || !strings.Contains(b, "has that colour") {
		t.Errorf("a taken one: %d %s", code, b)
	}
	if code, a, b := put(`{"color":0}`); code != http.StatusOK || a.Color != 0 {
		t.Errorf("going back to auto: %d %s", code, b)
	}
}

// A person's message is never refused for a long first line (#876): the page sends it whole, and
// the subject is made of its opening words (SplitText).
func TestAPersonsLongFirstLineIsSent(t *testing.T) {
	f := newFake()
	h := start(t, f, noPRs)
	long := strings.Repeat("word ", 40) + "end"
	b, _ := json.Marshal(map[string]string{"to": "quiet-otter", "text": long})
	resp := h.do("POST", "/api/send", "127.0.0.1:"+h.port, testToken, string(b))
	resp.Body.Close()
	f.mu.Lock()
	defer f.mu.Unlock()
	if resp.StatusCode != http.StatusOK || !reflect.DeepEqual(f.sends, []string{"quiet-otter: " + long}) {
		t.Errorf("a long first line: %d, sent %q", resp.StatusCode, f.sends)
	}
	for _, c := range []struct{ in, subject string }{
		{strings.Repeat("y", MaxSubject), strings.Repeat("y", MaxSubject)},
		{strings.Repeat("y", MaxSubject+1), strings.Repeat("y", MaxSubject-1) + "…"},
	} {
		if subject, _ := SplitText(c.in); subject != c.subject {
			t.Errorf("SplitText of %d characters: %q", len(c.in), subject)
		}
	}
}
