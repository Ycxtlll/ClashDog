// Package store persists per-subscription runtime state and the last
// parsed profile, rooted at <config dir>/data.
package store

import (
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"gopkg.in/yaml.v3"

	"clashdog/internal/clashparse"
)

// SubState is the persisted runtime state of one subscription.
type SubState struct {
	LastRefresh time.Time        `yaml:"last_refresh,omitempty"`
	LastErr     string           `yaml:"last_err,omitempty"`
	NodeCount   int              `yaml:"node_count"`
	Quota       clashparse.Quota `yaml:"quota,omitempty"`
}

// Store persists state.yaml and profile caches.
type Store struct {
	dir string
}

// New returns a store rooted at <dir of configPath>/data.
func New(configPath string) *Store {
	return &Store{dir: filepath.Join(filepath.Dir(configPath), "data")}
}

func (s *Store) statePath() string { return filepath.Join(s.dir, "state.yaml") }

func (s *Store) profilePath(name string) string {
	return filepath.Join(s.dir, "profiles", slug(name)+".yaml")
}

// LoadState reads all subscription states; a missing/corrupt file is empty.
func (s *Store) LoadState() (map[string]SubState, error) {
	m := map[string]SubState{}
	data, err := os.ReadFile(s.statePath())
	if err != nil {
		if os.IsNotExist(err) {
			return m, nil
		}
		return nil, err
	}
	if err := yaml.Unmarshal(data, &m); err != nil {
		return m, nil // corrupt cache: treat as empty
	}
	return m, nil
}

// SaveState writes all subscription states.
func (s *Store) SaveState(m map[string]SubState) error {
	data, err := yaml.Marshal(m)
	if err != nil {
		return err
	}
	return writeAtomic(s.statePath(), data)
}

// SaveProfile caches a parsed profile for a subscription.
func (s *Store) SaveProfile(name string, p *clashparse.Profile) error {
	data, err := yaml.Marshal(p)
	if err != nil {
		return err
	}
	return writeAtomic(s.profilePath(name), data)
}

// LoadProfile loads a cached profile, if any.
func (s *Store) LoadProfile(name string) (*clashparse.Profile, bool) {
	data, err := os.ReadFile(s.profilePath(name))
	if err != nil {
		return nil, false
	}
	var p clashparse.Profile
	if err := yaml.Unmarshal(data, &p); err != nil {
		return nil, false
	}
	if len(p.Proxies) == 0 {
		return nil, false
	}
	return &p, true
}

func slug(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_' || r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	s := strings.Trim(b.String(), "._")
	if s == "" {
		s = "sub"
	}
	rs := []rune(s)
	if len(rs) > 80 {
		s = string(rs[:80])
	}
	return s
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
