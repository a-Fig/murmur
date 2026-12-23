// Package web is the page where a human sees every session working in the repo, the messages
// between them, and this device's settings. The daemon serves it on loopback; the page reaches
// the daemon only through Source.
//
// Any website the user visits can send requests to localhost, so every API request must carry
// the page's token, and every request must name the server by its loopback address, which
// defeats DNS rebinding. No CORS headers are sent, so no other origin can read a response.
package web

import (
	"bytes"
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/a-Fig/murmur/internal/brand"
)

//go:embed static
var static embed.FS

// index is parsed when the page is first asked for, so that a process that serves none, as most of
// mur's are, doesn't hold it (#1580).
var index = sync.OnceValue(func() *template.Template {
	return template.Must(template.ParseFS(static, "static/index.html"))
})

const (
	maxRequest    = 64 << 10
	sourceTimeout = 10 * time.Second
	// sendTimeout is longer: a send returns when its push to the remote has landed.
	sendTimeout = time.Minute
	// maxUpload bounds a send with files: what a message's files may come to (bus.MaxFilesTotal),
	// and room for the form around them. fileTimeout is how long a file may take to come: the
	// daemon may have to fetch it first.
	maxUpload   = 21 << 20
	fileTimeout = 2 * time.Minute
	// MaxSubject is how much of a person's first line the subject takes: what fits on one line of
	// a message in the app's default window (#876). The bus takes up to 120, which older senders
	// still write. The agents' tools refuse a subject over it (mcpserver).
	MaxSubject   = 72
	maxNameLen   = 64
	maxOverrides = 1000
	maxCursor    = 256
)

// contentPolicy lets the page load only its own assets and talk only to its own server.
const contentPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; " +
	"img-src 'self' data: blob:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// Server serves the page and its API.
type Server struct {
	src   Source
	token string
	prs   *prCache
	gh    *ghCache
	mux   *http.ServeMux
	repos Repos   // nil: no picker
	keys  keyring // one-time keys that open the page from another clone's (#348)

	prefMu          sync.Mutex
	preferences     Preferences
	savePreferences func(Preferences) error
	themePath       string

	updates Updates // nil: the page shows no update setting

	allRepos        string // the record of settings for all repos (allrepos.go); "": none
	allReposChanged func() error
}

// New returns the page's handler. token is the page's own, not the one that opens the daemon to
// sessions (#42); repoDir is the clone, where gh runs to look up pull requests. The handler must
// be served on 127.0.0.1.
func New(src Source, token, repoDir string) *Server {
	return NewWithGitHub(src, token, GH(repoDir), GHEvents(repoDir))
}

// NewWithPRs is New with another way to look up pull requests, such as a test's, and no listing
// of GitHub's events.
func NewWithPRs(src Source, token string, prs LookupPRs) *Server {
	return NewWithGitHub(src, token, prs, nil)
}

// NewWithGitHub is New with other ways to ask GitHub, such as the dev server's fixtures. A nil
// events lists none.
func NewWithGitHub(src Source, token string, prs LookupPRs, events LookupGitHub) *Server {
	s := &Server{src: src, token: token, prs: newPRCache(prs), gh: newGHCache(events), mux: http.NewServeMux()}
	assets, err := fs.Sub(static, "static")
	if err != nil {
		panic(err)
	}
	files := http.FileServerFS(assets)
	s.mux.HandleFunc("GET /{$}", s.serveIndex)
	s.mux.Handle("GET /assets/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r) // no directory listings
			return
		}
		if strings.HasSuffix(r.URL.Path, ".js") {
			// Set the module MIME type directly instead of relying on the host's registry: on
			// Windows, HKCR\.js can map to text/plain, and with nosniff the browser refuses every
			// module (#1073).
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		}
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	}))
	s.mux.HandleFunc("GET /api/state", s.getState)
	s.mux.HandleFunc("GET /api/messages", s.getMessages)
	s.mux.HandleFunc("GET /api/unread", s.getUnread)
	s.mux.HandleFunc("GET /api/activity", s.getActivity)
	s.mux.HandleFunc("GET /api/settings", s.getSettings)
	s.mux.HandleFunc("PUT /api/settings", s.putSettings)
	s.mux.HandleFunc("GET /api/settings/all", s.getAllRepos)
	s.mux.HandleFunc("PUT /api/settings/all", s.putAllRepos)
	s.mux.HandleFunc("PATCH /api/repo-policy", s.patchRepoPolicy)
	s.mux.HandleFunc("GET /api/preferences", s.getPreferences)
	s.mux.HandleFunc("POST /api/preferences", s.updatePreferences)
	s.mux.HandleFunc("PATCH /api/preferences", s.updatePreferences)
	s.mux.HandleFunc("POST /api/unmute", s.postUnmute)
	s.mux.HandleFunc("POST /api/tags", s.postTags)
	s.mux.HandleFunc("POST /api/restart", s.postRestart)
	s.mux.HandleFunc("GET /api/updates", s.getUpdates)
	s.mux.HandleFunc("PUT /api/updates", s.putUpdates)
	s.mux.HandleFunc("POST /api/updates/back", s.postBackToStable)
	s.mux.HandleFunc("POST /api/updates/install", s.postInstallUpdate)
	s.mux.HandleFunc("PUT /api/account", s.putAccount)
	s.mux.HandleFunc("PUT /api/nick", s.putNick)
	s.mux.HandleFunc("PUT /api/color", s.putColor)
	s.mux.HandleFunc("POST /api/send", s.postSend)
	s.mux.HandleFunc("GET /api/file", s.getFile)
	s.mux.HandleFunc("POST /api/read", s.postRead)
	s.mux.HandleFunc("POST /api/groups/leave", s.postLeaveGroup)
	s.mux.HandleFunc("GET /api/repos", s.getRepos)
	s.mux.HandleFunc("POST /api/repos/open", s.postOpenRepo)
	s.mux.HandleFunc("GET /api/health", s.getHealth)
	return s
}

// Close stops the pull request lookups the page has started (each runs gh in the clone) and waits
// for them to end. Call it once the HTTP server has stopped serving: a request after Close gets
// the PR state known so far, and starts no lookup.
func (s *Server) Close() {
	s.prs.close()
	s.gh.close()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !hostOK(r) {
		http.Error(w, "unexpected Host", http.StatusMisdirectedRequest)
		return
	}
	h := w.Header()
	h.Set("Content-Security-Policy", contentPolicy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	if strings.HasPrefix(r.URL.Path, "/api/") {
		h.Set("Cache-Control", "no-store")
		if r.URL.Path == keyPath {
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "POST a key")
				return
			}
			s.postKey(w, r) // the one call without the token, which it gives
			return
		}
		if !s.authorized(r) {
			writeError(w, http.StatusUnauthorized, "missing or wrong token")
			return
		}
		if r.Header.Get(hiddenHeader) != "" {
			r = r.WithContext(context.WithValue(r.Context(), hiddenKey{}, true))
		}
		if r.Header.Get(appHeader) != "" {
			r = r.WithContext(context.WithValue(r.Context(), appKey{}, true))
		}
	}
	s.mux.ServeHTTP(w, r)
}

// keyPath is where a page opened from another clone's trades its one-time key for the token.
const keyPath = "/api/key"

// hiddenHeader marks a call from a page nobody can see: a background tab, a minimized window, a
// locked screen. Such a page goes on polling, slowly, so that it is current when it is looked at
// again, and a tab forgotten for days would otherwise look like someone watching.
const hiddenHeader = "X-Page-Hidden"

type hiddenKey struct{}

// appHeader marks a call from the page in the desktop app's window (`mur app`, #23), seen or not.
// Someone who keeps the app open is waiting for messages, as someone who closes a tab isn't.
const appHeader = "X-Page-App"

type appKey struct{}

// InApp says whether the call ctx belongs to came from the desktop app's page. A daemon lets it
// keep it running, though not count as someone watching: a minimized app is no one looking.
func InApp(ctx context.Context) bool {
	in, _ := ctx.Value(appKey{}).(bool)
	return in
}

// Watched says whether the call ctx belongs to came from a page someone can see. The Source's
// methods get that ctx, so a daemon can let only a watched page keep it running.
func Watched(ctx context.Context) bool {
	hidden, _ := ctx.Value(hiddenKey{}).(bool)
	return !hidden
}

// MarkApp makes r a call by the desktop app itself, on behalf of its page while that is let go: one
// nobody is looking at, which keeps the daemon running.
func MarkApp(r *http.Request, token string) {
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set(hiddenHeader, "1")
	r.Header.Set(appHeader, "1")
}

// refreshesGitHub says whether a call may start a gh listing: one from a page someone can see, or
// from the desktop app's, whose person is waiting for it even with its window hidden. A tab nobody
// can see still polls, to be current when it is looked at, and gets what is cached (#1378).
func refreshesGitHub(ctx context.Context) bool {
	return Watched(ctx) || InApp(ctx)
}

// hostOK accepts only a Host naming the loopback address and port the request arrived on. A
// page on another site that rebinds its own name to 127.0.0.1 still sends its own name here.
func hostOK(r *http.Request) bool {
	addr, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return false
	}
	_, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return false
	}
	host := strings.ToLower(r.Host)
	return host == "127.0.0.1:"+port || host == "localhost:"+port
}

func (s *Server) authorized(r *http.Request) bool {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && s.token != "" && subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) == 1
}

func (s *Server) serveIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	p := s.currentPreferences()
	var page bytes.Buffer
	if err := index().Execute(&page, struct {
		Name, Command, Theme string
		SavedTheme           bool
	}{brand.Product, brand.Command, p.theme(), p.Theme != ""}); err != nil {
		http.Error(w, "couldn't render the page", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(page.Bytes())
}

// stateResponse is State with each branch's open pull request, by branch name. Branches with
// none, or not looked up yet, are left out.
type stateResponse struct {
	State
	PRs map[string]PR `json:"prs"`
}

func (s *Server) getState(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), sourceTimeout)
	defer cancel()
	st, err := s.src.State(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if st.Devices == nil {
		st.Devices = []Device{}
	}
	if st.Mutes == nil {
		st.Mutes = []Mute{}
	}
	var branches []string
	for i, d := range st.Devices {
		if d.Sessions == nil {
			st.Devices[i].Sessions = []Session{}
		}
		for _, ss := range d.Sessions {
			branches = append(branches, ss.Branch)
		}
	}
	writeJSON(w, stateResponse{State: st, PRs: s.prs.answer(branches, refreshesGitHub(r.Context()))})
}

type messagesResponse struct {
	Messages []Message `json:"messages"`
	Cursor   string    `json:"cursor"`
	Groups   []string  `json:"groups,omitempty"`
}

func (s *Server) getMessages(w http.ResponseWriter, r *http.Request) {
	cursor := r.URL.Query().Get("cursor")
	if len(cursor) > maxCursor {
		writeError(w, http.StatusBadRequest, "cursor too long")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sourceTimeout)
	defer cancel()
	msgs, next, groups, err := s.src.Messages(ctx, cursor)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if msgs == nil {
		msgs = []Message{}
	}
	writeJSON(w, messagesResponse{Messages: msgs, Cursor: next, Groups: groups})
}

type unreadResponse struct {
	Unread []UnreadMessage `json:"unread"`
}

// getUnread is for the desktop app while its page is let go (docs/design/desktop.md): it says what
// is unread, at a fraction of what the page's own calls send.
func (s *Server) getUnread(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), sourceTimeout)
	defer cancel()
	list, err := s.src.Unread(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, unreadResponse{Unread: list})
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), sourceTimeout)
	defer cancel()
	set, err := s.src.Settings(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, set)
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var set Settings
	if err := readJSON(w, r, &set); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := CheckSettings(set); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sourceTimeout)
	defer cancel()
	saved, err := s.src.SetSettings(ctx, set)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, saved)
}

func (s *Server) patchRepoPolicy(w http.ResponseWriter, r *http.Request) {
	var change RepoPolicyChange
	if err := readJSON(w, r, &change); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	named := 0
	for _, set := range []bool{change.EncryptionMode != "", change.AllowFiles != nil, change.AutoRotate != nil, change.RequireSigned != nil, change.AllowSubagents != nil} {
		if set {
			named++
		}
	}
	if named != 1 {
		writeError(w, http.StatusBadRequest, "choose one repo setting to change")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sourceTimeout)
	defer cancel()
	if err := s.src.SetRepoPolicy(ctx, change); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// CheckSettings says whether settings are ones the page may set. The API makes this check before
// calling the source; a source that also reads settings from elsewhere, a file say, makes it too.
func CheckSettings(set Settings) error {
	if !set.Wake.valid() {
		return errors.New("wake: when must be always, within or never, and minutes 0 to 1440, given only with within")
	}
	if len(set.SessionWake) > maxOverrides {
		return errors.New("too many session overrides")
	}
	for name, w := range set.SessionWake {
		if name == "" || len(name) > maxNameLen {
			return errors.New("sessionWake: bad session name")
		}
		if !w.valid() {
			return errors.New("sessionWake " + name + ": when must be always, within or never, and minutes 0 to 1440, given only with within")
		}
	}
	switch set.Mode {
	case "", ModeOnline, ModeDND, ModeInvisible:
	default:
		return errors.New("mode: must be online, dnd or invisible")
	}
	if set.Busy != "" && !validBusy(set.Busy) {
		return errors.New("busy: must be subject or whole")
	}
	for _, name := range set.Set {
		if name != "wake" && name != "busy" {
			return errors.New("set: names wake or busy")
		}
	}
	if len(set.SessionBusy) > maxOverrides {
		return errors.New("too many session overrides")
	}
	for name, b := range set.SessionBusy {
		if name == "" || len(name) > maxNameLen {
			return errors.New("sessionBusy: bad session name")
		}
		if !validBusy(b) {
			return errors.New("sessionBusy " + name + ": must be subject or whole")
		}
	}
	return nil
}

type unmuteRequest struct {
	By    string `json:"by"`
	Muted string `json:"muted"`
}

func (s *Server) postUnmute(w http.ResponseWriter, r *http.Request) {
	var u unmuteRequest
	if err := readJSON(w, r, &u); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if u.By == "" || u.Muted == "" || len(u.By) > maxNameLen || len(u.Muted) > maxNameLen {
		writeError(w, http.StatusBadRequest, "by and muted must be session names")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sourceTimeout)
	defer cancel()
	if err := s.src.Unmute(ctx, u.By, u.Muted); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// postRestart restarts the daemon onto an installed update. The answer comes before the restart,
// which waits for any delivery in flight; the page then reconnects to the new daemon, which
// serves it at the same address and token.
func (s *Server) postRestart(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), sourceTimeout)
	defer cancel()
	err := s.src.Restart(ctx)
	if errors.Is(err, ErrNoUpdate) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type tagsRequest struct {
	Addr   string   `json:"addr"`
	Add    []string `json:"add,omitempty"`
	Remove []string `json:"remove,omitempty"`
}

func (s *Server) postTags(w http.ResponseWriter, r *http.Request) {
	var t tagsRequest
	if err := readJSON(w, r, &t); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if t.Addr == "" || len(t.Addr) > maxNameLen*2 || len(t.Add)+len(t.Remove) == 0 {
		writeError(w, http.StatusBadRequest, "addr must be a session's device/session, with tags to add or remove")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sourceTimeout)
	defer cancel()
	if err := s.src.SetTags(ctx, t.Addr, t.Add, t.Remove); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type accountRequest struct {
	Name string  `json:"name"`
	Nick *string `json:"nick,omitempty"`
}

func (s *Server) putAccount(w http.ResponseWriter, r *http.Request) {
	var a accountRequest
	if err := readJSON(w, r, &a); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var nick *string
	if a.Nick != nil {
		trimmed := strings.TrimSpace(*a.Nick)
		nick = &trimmed
	}
	ctx, cancel := context.WithTimeout(r.Context(), sendTimeout) // a name is claimed on the remote, as a message is sent there
	defer cancel()
	account, err := s.src.SetAccount(ctx, a.Name, nick)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, account)
}

type nickRequest struct {
	Nick string `json:"nick"`
}

// putNick sets this device's nickname, or with "" takes it off (#533).
func (s *Server) putNick(w http.ResponseWriter, r *http.Request) {
	var n nickRequest
	if err := readJSON(w, r, &n); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sendTimeout) // it waits for the first sync, as a name's claim does
	defer cancel()
	account, err := s.src.SetNick(ctx, strings.TrimSpace(n.Nick))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, account)
}

type colorRequest struct {
	Color int `json:"color"`
}

// putColor picks this device's colour, or with 0 lets it be chosen (#573).
func (s *Server) putColor(w http.ResponseWriter, r *http.Request) {
	var c colorRequest
	if err := readJSON(w, r, &c); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sendTimeout) // it waits for the first sync, as a nickname does
	defer cancel()
	account, err := s.src.SetColor(ctx, c.Color)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, account)
}

type sendRequest struct {
	To   string `json:"to"`
	Text string `json:"text"`
}

func (s *Server) postSend(w http.ResponseWriter, r *http.Request) {
	var m sendRequest
	var files []Upload
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		var err error
		if m, files, err = readUpload(w, r); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	} else if err := readJSON(w, r, &m); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if m.To == "" || len(m.To) > maxNameLen*2 || strings.TrimSpace(m.Text) == "" && len(files) == 0 {
		writeError(w, http.StatusBadRequest, "a message needs a recipient and some text")
		return
	}
	// Not cut short by the page going: a person who closes or reloads it while the push is on its
	// way has sent the message, and the page told them so (#613). Cut short, git's push was killed
	// and the message was lost without a word.
	timeout := sendTimeout
	if len(files) > 0 {
		timeout += fileTimeout // its files are pushed first, on a ref of their own
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), timeout)
	defer cancel()
	sent, err := s.src.Send(ctx, m.To, m.Text, files)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, sent)
}

// readUpload reads a send with files (#570): a form with a "to", a "text" and a "file" part for
// each file. JSON can't carry a file without making it a third larger, and a browser builds this
// form itself.
func readUpload(w http.ResponseWriter, r *http.Request) (m sendRequest, files []Upload, err error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	form, err := r.MultipartReader()
	if err != nil {
		return m, nil, errors.New("bad form: " + err.Error())
	}
	for {
		part, err := form.NextPart()
		if err == io.EOF {
			return m, files, nil
		}
		if err != nil {
			return m, nil, tooLarge(err)
		}
		limit := int64(maxRequest)
		if part.FormName() == "file" {
			limit = maxUpload
		}
		b, err := io.ReadAll(io.LimitReader(part, limit+1))
		if err != nil {
			return m, nil, tooLarge(err)
		}
		if int64(len(b)) > limit {
			return m, nil, errors.New("not sent: the " + part.FormName() + " is too large")
		}
		switch part.FormName() {
		case "to":
			m.To = string(b)
		case "text":
			m.Text = string(b)
		case "file":
			files = append(files, Upload{Name: part.FileName(), Data: b})
		default:
			return m, nil, errors.New("bad form: a part called " + part.FormName())
		}
	}
}

// tooLarge says a send with files was over what one may be, in the words the daemon would use, if
// that is what err is.
func tooLarge(err error) error {
	var max *http.MaxBytesError
	if errors.As(err, &max) {
		return errors.New("not sent: a message's files can come to at most 20 MB together")
	}
	return errors.New("bad form: " + err.Error())
}

// getFile gives one file of a message. It is never shown by the browser as what it claims to be:
// it goes as bytes to save, and the page decides what to do with them (an image it shows through
// an <img>, which runs nothing).
func (s *Server) getFile(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	index, err := strconv.Atoi(r.URL.Query().Get("i"))
	if id == "" || len(id) > maxNameLen || err != nil || index < 0 {
		writeError(w, http.StatusBadRequest, "a file is asked for by its message's id and its place, i")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), fileTimeout)
	defer cancel()
	name, data, err := s.src.File(ctx, id, index)
	if err != nil {
		// 404 for a file that can't be had, which the page then stops asking for; 503 for one it
		// can ask for again.
		code := http.StatusServiceUnavailable
		if errors.Is(err, ErrNoFile) {
			code = http.StatusNotFound
		}
		writeError(w, code, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Write(data)
}

type readRequest struct {
	IDs []string `json:"ids"`
}

func (s *Server) postRead(w http.ResponseWriter, r *http.Request) {
	var req readRequest
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sourceTimeout)
	defer cancel()
	if err := s.src.MarkRead(ctx, req.IDs); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type leaveRequest struct {
	Group string `json:"group"`
}

// postLeaveGroup takes the person out of a group chat (#1267).
func (s *Server) postLeaveGroup(w http.ResponseWriter, r *http.Request) {
	var req leaveRequest
	if err := readJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), sourceTimeout)
	defer cancel()
	account, err := s.src.LeaveGroup(ctx, req.Group)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, account)
}

// SplitText makes a person's message into what the bus carries: a subject of one line and a body.
// A person writes one piece of text, and an agent reads a subject and then a body. A first line
// that fits is the subject and the rest is the body. A first line that doesn't is cut at a word for
// the subject, and the body has the whole text, so that nothing is read twice but the opening words
// and nothing is lost.
func SplitText(text string) (subject, body string) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	first, rest, _ := strings.Cut(text, "\n")
	first = strings.TrimSpace(first)
	if subject = cutSubject(first); subject != first {
		return subject, text
	}
	return first, strings.TrimSpace(rest)
}

// cutSubject is a line cut to MaxSubject runes at a word, with "…" at the end,
// or the line itself if it fits. A last space in the first half is no place to cut: the cut then
// keeps more of the text, mid-word.
func cutSubject(line string) string {
	runes := []rune(line)
	if len(runes) <= MaxSubject {
		return line
	}
	cut := string(runes[:MaxSubject-1])
	if i := strings.LastIndexByte(cut, ' '); i >= 0 && utf8.RuneCountInString(cut[:i]) > MaxSubject/2 {
		cut = cut[:i]
	}
	return strings.TrimSpace(cut) + "…"
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequest))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errors.New("bad JSON: " + err.Error())
	}
	return nil
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(struct {
		Error string `json:"error"`
	}{msg})
}
