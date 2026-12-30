// Package secrets keeps service tokens in secrets.dat, encrypted for the
// current Windows user with DPAPI, so a copied portable folder carries no usable
// tokens.
//
// A token from the environment wins over a saved one and is never saved. Values
// leave this package only to the code that sends them to their own service, and
// to the log's redactor; the API learns only whether a token is set.
package secrets

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"sync"

	"github.com/doatech/modelgrimoire/internal/fsx"
)

// Source says where a token came from.
type Source string

const (
	None  Source = ""
	Env   Source = "env"
	Saved Source = "saved"
	Login Source = "login" // a service's own sign-in, read where its tool keeps it
)

// file is the shape of secrets.dat.
type file struct {
	Version int    `json:"version"`
	Scheme  string `json:"scheme"` // "dpapi" on Windows; "plain" elsewhere, the file readable only by the user
	Data    []byte `json:"data"`   // the JSON object of name → token, encrypted under "dpapi"
}

// Store holds the tokens.
type Store struct {
	mu       sync.RWMutex
	path     string
	envNames map[string]string // name → environment variable
	saved    map[string]string
	logins   map[string]func() string
	seen     map[string]string // the sign-in token each read last found
	onChange func()
}

// Status of one token, safe to show.
type Status struct {
	Set    bool   `json:"set"`
	Source Source `json:"source,omitempty"`
	Env    string `json:"env,omitempty"` // the variable it comes from, when Source is Env
	// Last4 is the token's last four characters, so the person can tell
	// which key is set; "" for a token too short to show any of.
	Last4 string `json:"last4,omitempty"`
}

// OpenResult says how opening went.
type OpenResult struct {
	Unreadable bool // secrets.dat couldn't be decrypted (another user or PC); kept as .broken
}

// Open reads secrets.dat at path. envNames maps each token's name to the
// environment variable that overrides it ("huggingface": "HF_TOKEN"); its
// names are the tokens the store keeps (Names).
func Open(path string, envNames map[string]string) (*Store, OpenResult, error) {
	s := &Store{path: path, envNames: envNames, saved: map[string]string{}}
	var res OpenResult
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, res, nil
	}
	if err != nil {
		return nil, res, err
	}
	saved, err := decode(b)
	if err != nil {
		if rerr := fsx.SetAside(path); rerr != nil {
			return nil, res, fmt.Errorf("keeping unreadable secrets aside: %w", rerr)
		}
		res.Unreadable = true
		return s, res, nil
	}
	s.saved = saved
	return s, res, nil
}

func decode(b []byte) (map[string]string, error) {
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	if f.Version != 1 || f.Scheme != scheme {
		return nil, fmt.Errorf("secrets in scheme %q version %d can't be read here", f.Scheme, f.Version)
	}
	plain, err := unprotect(f.Data)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	if err := json.Unmarshal(plain, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Names are the tokens the store keeps, in alphabetical order: the services
// that take one.
func (s *Store) Names() []string {
	return slices.Sorted(maps.Keys(s.envNames))
}

// OnChange sets a function called after a token is saved or cleared (the app
// refreshes the log's redactor with it).
func (s *Store) OnChange(fn func()) {
	s.mu.Lock()
	s.onChange = fn
	s.mu.Unlock()
}

// SetLogin sets where a service's own sign-in keeps its token (HFLogin), the
// last place a token is looked for. It is read each time, so signing in or out
// there takes effect at once.
func (s *Store) SetLogin(name string, read func() string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.logins == nil {
		s.logins = map[string]func() string{}
	}
	s.logins[name] = read
}

// Get returns a token and where it came from: the environment, else the
// saved one, else the service's own sign-in.
func (s *Store) Get(name string) (string, Source) {
	if env, ok := s.envNames[name]; ok {
		if v := os.Getenv(env); v != "" {
			return v, Env
		}
	}
	s.mu.RLock()
	v, login := s.saved[name], s.logins[name]
	s.mu.RUnlock()
	if v != "" {
		return v, Saved
	}
	if login != nil {
		if v := login(); v != "" {
			s.loginSeen(name, v)
			return v, Login
		}
	}
	return "", None
}

// loginSeen notes the token a sign-in gave; a new one (signed in since) is
// told to onChange, so the log's redactor learns it before it is used.
func (s *Store) loginSeen(name, v string) {
	s.mu.Lock()
	if s.seen[name] == v {
		s.mu.Unlock()
		return
	}
	if s.seen == nil {
		s.seen = map[string]string{}
	}
	s.seen[name] = v
	fn := s.onChange
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// Status says whether a token is set, without its value.
func (s *Store) Status(name string) Status {
	v, src := s.Get(name)
	st := Status{Set: v != "", Source: src, Last4: lastFour(v)}
	if src == Env {
		st.Env = s.envNames[name]
	}
	return st
}

// lastFour is the end of a token of at least 12 characters: four of 12 or
// more leave at least 8 unknown, where four of a short one give much of it.
func lastFour(v string) string {
	r := []rune(v)
	if len(r) < 12 {
		return ""
	}
	return string(r[len(r)-4:])
}

// Set saves a token. An empty value clears it.
func (s *Store) Set(name, value string) error {
	s.mu.Lock()
	next := make(map[string]string, len(s.saved)+1)
	for k, v := range s.saved {
		next[k] = v
	}
	if value == "" {
		delete(next, name)
	} else {
		next[name] = value
	}
	if err := s.write(next); err != nil {
		s.mu.Unlock()
		return err
	}
	s.saved = next
	fn := s.onChange
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
	return nil
}

// Clear removes a saved token.
func (s *Store) Clear(name string) error { return s.Set(name, "") }

// Values returns every token known, saved or from the environment, for the
// log's redactor.
func (s *Store) Values() []string {
	var out []string
	for _, env := range s.envNames {
		if v := os.Getenv(env); v != "" {
			out = append(out, v)
		}
	}
	s.mu.RLock()
	for _, v := range s.saved {
		out = append(out, v)
	}
	logins := slices.Collect(maps.Values(s.logins))
	s.mu.RUnlock()
	for _, read := range logins {
		if v := read(); v != "" {
			out = append(out, v)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (s *Store) write(m map[string]string) error {
	plain, err := json.Marshal(m)
	if err != nil {
		return err
	}
	data, err := protect(plain)
	if err != nil {
		return err
	}
	b, err := json.Marshal(file{Version: 1, Scheme: scheme, Data: data})
	if err != nil {
		return err
	}
	return fsx.WritePrivateAtomic(s.path, b)
}
