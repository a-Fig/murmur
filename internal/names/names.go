// Package names generates the two-word session names (`quiet-mimi`) that #20 makes each session's
// address: an adjective and the name of a ghost (#1447). Names from before #1447 are an adjective
// and a noun (`quiet-otter`). They stay valid, and more are made once every ghost's are used. It
// only generates and validates: whether a name is already taken in the repo is decided elsewhere,
// by compare-and-swap on a shared ref.
//
// The word lists are plain text under this directory, one word per line, embedded in the binary.
// SOURCES says where they came from. A name is valid only while its words are in the lists, so
// taking a word out would end every name made with it. Adding one changes Lists, which has each
// daemon read the registry again.
package names

import (
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
)

//go:embed adjectives.txt
var adjectiveText string

//go:embed nouns.txt
var nounText string

//go:embed ghosts.txt
var ghostText string

var (
	adjectives = parse(adjectiveText)
	nouns      = parse(nounText)
	ghosts     = parse(ghostText)

	adjectiveSet = set(adjectives)
	nounSet      = set(nouns)
	// seconds is every word a name can end in: the ghosts, then the nouns that aren't also ghosts.
	seconds   = withRest(ghosts, nouns)
	secondSet = set(seconds)

	lists = fingerprint(adjectives, seconds)
)

// parse splits a list file into words. It tolerates CRLF, because a checkout with autocrlf
// rewrites the file before it is embedded.
func parse(text string) []string {
	var words []string
	for _, line := range strings.Split(text, "\n") {
		if w := strings.TrimSpace(line); w != "" {
			words = append(words, w)
		}
	}
	return words
}

func set(words []string) map[string]struct{} {
	m := make(map[string]struct{}, len(words))
	for _, w := range words {
		m[w] = struct{}{}
	}
	return m
}

// withRest returns first, then the words of rest that aren't in it.
func withRest(first, rest []string) []string {
	out, in := append([]string(nil), first...), set(first)
	for _, w := range rest {
		if _, ok := in[w]; !ok {
			out = append(out, w)
		}
	}
	return out
}

func fingerprint(lists ...[]string) string {
	h := sha256.New()
	for _, words := range lists {
		fmt.Fprintf(h, "%q\n", words)
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// Lists identifies the words names are valid by. A daemon passes over a registry record whose name
// has a word it doesn't know, so one that has read the registry by other lists may have missed
// names, and reads it again.
func Lists() string { return lists }

// Count returns how many distinct names there are: those Valid takes, all of which Unused can give.
func Count() int { return len(adjectives) * len(seconds) }

// ghostCount is how many of them Generate makes, an adjective and a ghost. They come first (nth).
func ghostCount() int { return len(adjectives) * len(ghosts) }

// nth returns one of the Count names, counted from 0.
func nth(i int) string {
	return adjectives[i%len(adjectives)] + "-" + seconds[i/len(adjectives)]
}

// Generate returns a name of the form adjective-ghost, each word chosen uniformly using bytes read
// from r (crypto/rand.Reader in production). It returns r's error if r cannot supply them.
func Generate(r io.Reader) (string, error) {
	a, err := pick(r, len(adjectives))
	if err != nil {
		return "", fmt.Errorf("names: choosing adjective: %w", err)
	}
	g, err := pick(r, len(ghosts))
	if err != nil {
		return "", fmt.Errorf("names: choosing ghost: %w", err)
	}
	return adjectives[a] + "-" + ghosts[g], nil
}

// Unused returns a name used says is free: one drawn as Generate draws it, or, once tries draws have
// all missed, the first free ghost's name from a random place among them, going round. Once no
// ghost's name is free, it is an adjective and a noun, found the same way. Random draws miss more
// the more names are used, and one record on the bus can mark most of them used, so a nearly full
// set still gives a name, if more slowly. It returns "" if every name is used.
func Unused(r io.Reader, tries int, used func(string) bool) (string, error) {
	for range tries {
		name, err := Generate(r)
		if err != nil {
			return "", err
		}
		if !used(name) {
			return name, nil
		}
	}
	for _, part := range [][2]int{{0, ghostCount()}, {ghostCount(), Count()}} {
		from, n := part[0], part[1]-part[0]
		start, err := pick(r, n)
		if err != nil {
			return "", fmt.Errorf("names: choosing where to look: %w", err)
		}
		for i := range n {
			if name := nth(from + (start+i)%n); !used(name) {
				return name, nil
			}
		}
	}
	return "", nil
}

// Valid reports whether name is exactly an adjective, then a ghost or a noun, all from the lists,
// joined by a hyphen.
func Valid(name string) bool {
	adj, second, ok := strings.Cut(name, "-")
	if !ok {
		return false
	}
	if _, ok := adjectiveSet[adj]; !ok {
		return false
	}
	_, ok = secondSet[second]
	return ok
}

// EndsInNoun reports whether name is an adjective and a noun from the lists. Daemons from before
// #1447 know only those names.
func EndsInNoun(name string) bool {
	_, noun, _ := strings.Cut(name, "-")
	_, ok := nounSet[noun]
	return ok && Valid(name)
}

// pick returns a uniform integer in [0, n). It draws 32 bits at a time and discards draws from the
// uneven tail of the range, so no index is favoured the way `x % n` would favour the low ones.
func pick(r io.Reader, n int) (int, error) {
	const space uint64 = 1 << 32
	limit := space - space%uint64(n)
	var buf [4]byte
	for {
		if _, err := io.ReadFull(r, buf[:]); err != nil {
			return 0, err
		}
		if v := uint64(binary.BigEndian.Uint32(buf[:])); v < limit {
			return int(v % uint64(n)), nil
		}
	}
}
