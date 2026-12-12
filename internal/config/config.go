// Package config loads and saves the ClashDog configuration file.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	// DefaultUA is the User-Agent used when a subscription does not set one.
	// Clash-style UAs make airport panels return the Clash YAML flavour.
	DefaultUA = "ClashforWindows/0.20.39"

	// DefaultInterval is the fallback refresh interval.
	DefaultInterval = 6 * time.Hour

	dirName  = "ClashDog"
	fileName = "config.yaml"
)

// Subscription is one airport / clash subscription.
type Subscription struct {
	Name     string            `yaml:"name"`
	URL      string            `yaml:"url"`
	UA       string            `yaml:"ua,omitempty"`
	Interval string            `yaml:"interval,omitempty"`
	Headers  map[string]string `yaml:"headers,omitempty"`
	Enabled  *bool             `yaml:"enabled,omitempty"`
}

// UserAgent returns the configured UA or DefaultUA.
func (s Subscription) UserAgent() string {
	if strings.TrimSpace(s.UA) == "" {
		return DefaultUA
	}
	return strings.TrimSpace(s.UA)
}

// IsEnabled reports whether the subscription is enabled (nil means enabled).
func (s Subscription) IsEnabled() bool { return s.Enabled == nil || *s.Enabled }

// IntervalDur resolves the per-subscription interval, falling back to def.
func (s Subscription) IntervalDur(def time.Duration) time.Duration {
	d, err := ParseDuration(s.Interval)
	if err != nil || d <= 0 {
		return def
	}
	return d
}

// Refresh holds global refresh defaults.
type Refresh struct {
	Interval string `yaml:"interval,omitempty"`
	OnStart  bool   `yaml:"on_start"`
}

// Proxyd configures the mixed-port proxy server (empty listen = disabled).
type Proxyd struct {
	Listen string `yaml:"listen,omitempty"`
	Egress string `yaml:"egress,omitempty"`
	Mode   string `yaml:"mode,omitempty"` // direct | rule | global (空 = global)
}

// Config is the whole config.yaml document.
type Config struct {
	Proxy   string         `yaml:"proxy,omitempty"`
	Refresh Refresh        `yaml:"refresh,omitempty"`
	Proxyd  Proxyd         `yaml:"proxyd,omitempty"`
	Subs    []Subscription `yaml:"subs,omitempty"`
}

// ParseDuration parses time.ParseDuration plus a "d" (day) suffix,
// e.g. "12h", "30m", "7d".
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errors.New("empty duration")
	}
	if strings.HasSuffix(s, "d") {
		f, err := strconv.ParseFloat(strings.TrimSuffix(s, "d"), 64)
		if err != nil {
			return 0, err
		}
		return time.Duration(f * float64(24*time.Hour)), nil
	}
	return time.ParseDuration(s)
}

// DefaultPath returns %APPDATA%/ClashDog/config.yaml (or the XDG equivalent).
func DefaultPath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return "", herr
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, dirName, fileName), nil
}

// Load reads the config; a missing file yields defaults.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c := &Config{}
			c.Normalize()
			return c, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var c Config
	if err := yaml.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	c.Normalize()
	return &c, nil
}

// Save writes the config atomically.
func Save(path string, c *Config) error {
	c.Normalize()
	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Normalize trims values and applies defaults.
func (c *Config) Normalize() {
	c.Proxy = strings.TrimSpace(c.Proxy)
	c.Proxyd.Listen = strings.TrimSpace(c.Proxyd.Listen)
	c.Proxyd.Egress = strings.TrimSpace(c.Proxyd.Egress)
	c.Proxyd.Mode = strings.ToLower(strings.TrimSpace(c.Proxyd.Mode))
	switch c.Proxyd.Mode {
	case "direct", "rule", "global":
	default:
		c.Proxyd.Mode = "global"
	}
	if strings.TrimSpace(c.Refresh.Interval) == "" {
		c.Refresh.Interval = DefaultInterval.String()
	}
	for i := range c.Subs {
		c.Subs[i].Name = strings.TrimSpace(c.Subs[i].Name)
		c.Subs[i].URL = strings.TrimSpace(c.Subs[i].URL)
		c.Subs[i].Interval = strings.TrimSpace(c.Subs[i].Interval)
	}
}

// DefaultInterval resolves the global default refresh interval.
func (c *Config) DefaultInterval() time.Duration {
	d, err := ParseDuration(c.Refresh.Interval)
	if err != nil || d <= 0 {
		return DefaultInterval
	}
	return d
}

// IntervalFor returns the effective refresh interval for sub.
func (c *Config) IntervalFor(sub Subscription) time.Duration {
	return sub.IntervalDur(c.DefaultInterval())
}

// FindSub returns the index and pointer of sub by name (-1, nil if absent).
func (c *Config) FindSub(name string) (int, *Subscription) {
	for i := range c.Subs {
		if c.Subs[i].Name == name {
			return i, &c.Subs[i]
		}
	}
	return -1, nil
}

// AddOrUpdate replaces a subscription with the same name or appends it.
func (c *Config) AddOrUpdate(sub Subscription) int {
	if i, _ := c.FindSub(sub.Name); i >= 0 {
		c.Subs[i] = sub
		return i
	}
	c.Subs = append(c.Subs, sub)
	return len(c.Subs) - 1
}

// Remove deletes a subscription by name.
func (c *Config) Remove(name string) {
	if i, _ := c.FindSub(name); i >= 0 {
		c.Subs = append(c.Subs[:i], c.Subs[i+1:]...)
	}
}
