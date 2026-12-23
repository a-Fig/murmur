package bus

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/a-Fig/murmur/internal/brand"
)

const (
	// listingLimit is how long the server has to answer a listing before git is asked instead. An
	// answer takes 60 to 350 ms. It is short because git still has to list in the time the caller
	// has left: the daemon's first sync has 10 s for everything.
	listingLimit = 2 * time.Second
	// settingsFor is how long the remote's address and git's settings are gone by before they are
	// read again. A change to the clone's own config is seen at the next listing.
	settingsFor = 10 * time.Minute
	// afterFailure is how long git lists the refs after the server answered with anything but a
	// listing, and afterRefusal after it wanted a login, as for a private repo.
	afterFailure = 5 * time.Minute
	afterRefusal = time.Hour
)

// lister asks a remote for its bus refs over one HTTPS connection it keeps, in place of a `git
// ls-remote` each time. A daemon asks every few seconds, and on Windows each ls-remote is 4
// processes, 120 ms of processor time and 430 ms, where asking here takes 60 ms and about 1 ms of
// processor time (2026-12-22, docs/design/transport.md).
//
// It sends what git sends first, without a login, so it can list a public repo only. It never
// asks for a credential or holds one. Everything else is left to git: any other remote, any
// setting that changes how git would reach this one (settings), and any answer but a whole
// listing.
type lister struct {
	repo   *Repo
	client *http.Client
	log    func(format string, args ...any)
	limit  time.Duration // listingLimit, but for tests

	mu      sync.Mutex
	url     string    // where to ask, "" for git
	config  time.Time // when the clone's config had last been written, as url was worked out
	until   time.Time // when url is worked out again
	pauseTo time.Time // git lists until then
}

// KeepConnection has ListRemote ask the server itself over a connection that stays open, where it
// can (lister). log is told when the server's answer was no listing and git takes over. Call it
// before the Repo is used, and Close when done with it.
func (r *Repo) KeepConnection(log func(format string, args ...any)) {
	r.lister = &lister{repo: r, log: log, limit: listingLimit, client: &http.Client{
		Transport: &http.Transport{
			// HTTP/1.1, where a request that runs out of time closes its connection. One HTTP/2
			// connection is kept for the next request, dead or not.
			Protocols:       http1(),
			MaxConnsPerHost: 2,
			// GitHub closes an idle connection first, after 15 to 30 s (2026-12-22). A daemon that
			// asks every 15 s keeps its connection; a quiet one, at 30 s, connects each time.
			IdleConnTimeout: time.Minute,
			// A request that gives up leaves its connection being made, and one that never is would
			// count against MaxConnsPerHost for good.
			TLSHandshakeTimeout: listingLimit,
		},
		// git keeps to the address it was sent to, for requests after its first.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func http1() *http.Protocols {
	p := new(http.Protocols)
	p.SetHTTP1(true)
	return p
}

var errLogin = errors.New("the server wants a login")

// list returns what `git ls-remote <remote> refs/murmur/*` would print, as refs and their SHAs. ok
// is false where git has to be asked.
func (l *lister) list(ctx context.Context) (refs map[string]string, ok bool) {
	address := l.address(ctx)
	if address == "" {
		return nil, false
	}
	refs, err := l.ask(ctx, address)
	if err == nil {
		return refs, true
	}
	if ctx.Err() == nil {
		wait := afterFailure
		if errors.Is(err, errLogin) {
			wait = afterRefusal
		}
		l.mu.Lock()
		l.pauseTo = time.Now().Add(wait)
		l.mu.Unlock()
		l.log("git lists the remote's refs for the next %s: %v", wait, err)
	}
	return nil, false
}

// address is where to ask for the refs, or "" while git should.
func (l *lister) address(ctx context.Context) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var written time.Time
	if fi, err := os.Stat(filepath.Join(l.repo.Git.Dir, "config")); err == nil {
		written = fi.ModTime()
	}
	now := time.Now()
	if changed := !written.Equal(l.config); changed || now.After(l.until) {
		address := l.settings(ctx)
		if ctx.Err() != nil {
			return ""
		}
		if address != l.url {
			l.pauseTo = time.Time{} // it was another server that failed
		}
		l.url, l.config, l.until = address, written, now.Add(settingsFor)
	}
	if now.Before(l.pauseTo) {
		return ""
	}
	return l.url
}

// settings works out where git would ask, and returns "" unless git would do it as ask does: over
// HTTPS, straight to the server, with the system's certificates and no headers or login of the
// person's own.
func (l *lister) settings(ctx context.Context) string {
	for _, kv := range os.Environ() {
		name, value, _ := strings.Cut(strings.ToUpper(kv), "=")
		if value != "" && (strings.HasPrefix(name, "GIT_SSL_") || strings.HasPrefix(name, "GIT_HTTP_") || strings.HasPrefix(name, "GIT_PROXY_") ||
			slices.Contains([]string{"HTTPS_PROXY", "ALL_PROXY", "GIT_ALLOW_PROTOCOL", "GIT_PROTOCOL_FROM_USER", "SSL_CERT_FILE", "SSL_CERT_DIR", "SSLKEYLOGFILE"}, name)) {
			return ""
		}
	}
	out, err := l.repo.Git.Run(ctx, "", "ls-remote", "--get-url", l.repo.Remote) // applies url.<base>.insteadOf
	if err != nil {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(out))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	out, err = l.repo.Git.Run(ctx, "", "config", "--show-scope", "--null", "--get-regexp", `^(http|protocol|remote)\.`)
	var exit *exec.ExitError
	if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1) { // 1 is that there are none
		return ""
	}
	fields := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		key, _, _ := strings.Cut(fields[i+1], "\n")
		if !l.sameWithout(fields[i], key) {
			return ""
		}
	}
	return strings.TrimRight(u.String(), "/") + "/git-upload-pack"
}

// sameWithout says whether git would ask the remote the same way without the setting key. Of the
// settings for HTTP, only those known to make no difference are.
func (l *lister) sameWithout(scope, key string) bool {
	if name, found := strings.CutPrefix(key, "remote."); found {
		setting, mine := strings.CutPrefix(name, l.repo.Remote+".")
		return !mine || slices.Contains([]string{"url", "pushurl", "fetch", "push", "mirror", "tagopt", "prune", "prunetags",
			"skipdefaultupdate", "skipfetchall", "promisor", "partialclonefilter", "followremotehead", "gh-resolved"}, setting)
	}
	switch key {
	case "http.sslbackend", "http.version", "http.postbuffer", "http.maxrequests", "http.minsessions",
		"http.lowspeedlimit", "http.lowspeedtime", "http.schannelusesslcainfo":
		return true
	case "http.sslcainfo":
		return scope == "system" // Git for Windows sets it to the usual authorities it comes with
	}
	return false
}

// ask sends git's ls-refs request (protocol v2) and reads the answer: a line for each ref, "<object
// ID> <ref>", and an empty one at the end.
func (l *lister) ask(ctx context.Context, address string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, l.limit)
	defer cancel()
	body := pktLine("command=ls-refs\n") + "0001" + pktLine("ref-prefix "+brand.RefRoot+"\n") + "0000"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	const service = "application/x-git-upload-pack-"
	req.Header.Set("Git-Protocol", "version=2")
	req.Header.Set("Content-Type", service+"request")
	req.Header.Set("Accept", service+"result")
	req.Header.Set("User-Agent", brand.Command)
	// Has a request sent just as the server closed the kept connection sent again on a new one. It
	// only reads, so twice does no harm. The nil keeps the header itself from being sent.
	req.Header["Idempotency-Key"] = nil
	resp, err := l.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden, resp.StatusCode == http.StatusNotFound:
		return nil, errLogin
	case resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != service+"result":
		return nil, fmt.Errorf("the server answered %q, %q", resp.Status, resp.Header.Get("Content-Type"))
	}
	refs := map[string]string{}
	in := bufio.NewReader(resp.Body)
	for {
		line, end, err := readPktLine(in)
		if err != nil {
			return nil, err
		}
		if end {
			break
		}
		sha, ref, found := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		if !found || len(sha) != 40 || strings.Trim(sha, "0123456789abcdef") != "" || !strings.HasPrefix(ref, "refs/") {
			return nil, errors.New("not a listing of refs")
		}
		addListed(refs, sha, ref)
	}
	// To the end of the body, or the connection can't be used again.
	if n, err := io.Copy(io.Discard, io.LimitReader(in, 1)); err != nil || n != 0 {
		return nil, errors.New("more after the listing's end")
	}
	return refs, nil
}

// pktLine frames a line as git's protocol does: its length, those 4 digits included, in hex.
func pktLine(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }

// readPktLine reads one line; end is the empty one that ends an answer.
func readPktLine(in io.Reader) (line string, end bool, err error) {
	var size [4]byte
	if _, err := io.ReadFull(in, size[:]); err != nil {
		return "", false, fmt.Errorf("the listing stopped short: %w", err)
	}
	n, err := strconv.ParseUint(string(size[:]), 16, 16)
	if err != nil || n > 0 && n < 5 {
		return "", false, errors.New("not a listing of refs")
	}
	if n == 0 {
		return "", true, nil
	}
	b := make([]byte, n-4)
	if _, err := io.ReadFull(in, b); err != nil {
		return "", false, fmt.Errorf("the listing stopped short: %w", err)
	}
	return string(b), false, nil
}
