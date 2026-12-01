package daemon

import (
	"encoding/json"

	"github.com/a-Fig/murmur/internal/names"
)

// Where state.json keeps ghosts' names (#1447): in fields of their own, apart from the names that a
// daemon from before #1447 can read. Such a daemon can't read a ghost's name in the registry. Were
// one among the names it has saved as used, every read of the registry would seem to have lost it.
// It would rewrite the registry without the names it can't read, updated daemons would put them
// back, and so on without end (Opus's review of #1447). A clone that goes back to such a version
// drops these fields instead, and reads the registry again when it comes forward (NamesLists). What
// the registry doesn't hold is lost to it then, and the names it had set aside are never used.

// plainState is state without its methods, so that encoding it doesn't come back to them.
type plainState state

// ghostNames is the part of state that is about ghosts' names, as Used, Reserved, NamePool and
// NameBinds hold them.
type ghostNames struct {
	Used     map[string]string `json:"ghostUsedNames,omitempty"`
	Reserved map[string]string `json:"ghostReservedNames,omitempty"`
	Pool     []string          `json:"ghostNamePool,omitempty"`
	Binds    map[string]string `json:"ghostNameBinds,omitempty"`
}

// MarshalJSON writes the names that end in a noun where they always were, and the rest apart.
func (s state) MarshalJSON() ([]byte, error) {
	var g ghostNames
	s.Used, g.Used = splitNames(s.Used)
	s.Reserved, g.Reserved = splitNames(s.Reserved)
	s.NameBinds, g.Binds = splitNames(s.NameBinds)
	pool := s.NamePool
	s.NamePool = nil
	for _, name := range pool {
		if names.EndsInNoun(name) {
			s.NamePool = append(s.NamePool, name)
		} else {
			g.Pool = append(g.Pool, name)
		}
	}
	return json.Marshal(struct {
		plainState
		ghostNames
	}{plainState: plainState(s), ghostNames: g})
}

// UnmarshalJSON puts them back together. The pool's names that end in a noun come first. Those are
// the older ones, unless the ghosts' names have run out.
func (s *state) UnmarshalJSON(b []byte) error {
	var g ghostNames
	if err := json.Unmarshal(b, (*plainState)(s)); err != nil {
		return err
	}
	if err := json.Unmarshal(b, &g); err != nil {
		return err
	}
	joinNames(&s.Used, g.Used)
	joinNames(&s.Reserved, g.Reserved)
	joinNames(&s.NameBinds, g.Binds)
	s.NamePool = append(s.NamePool, g.Pool...)
	return nil
}

// splitNames parts the names that end in a noun from the rest. It leaves m as it was.
func splitNames(m map[string]string) (nouns, ghosts map[string]string) {
	for name, v := range m {
		to := &ghosts
		if names.EndsInNoun(name) {
			to = &nouns
		}
		if *to == nil {
			*to = map[string]string{}
		}
		(*to)[name] = v
	}
	return nouns, ghosts
}

func joinNames(to *map[string]string, from map[string]string) {
	if *to == nil && len(from) > 0 {
		*to = map[string]string{}
	}
	for name, v := range from {
		(*to)[name] = v
	}
}
