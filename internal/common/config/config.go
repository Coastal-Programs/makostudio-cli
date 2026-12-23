// Package config stores the CLI's settings and, separately, its access tokens.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrNotLoggedIn means no login is saved here.
var ErrNotLoggedIn = errors.New("not logged in. Run: mako auth login")

// ErrBadPath means MAKO_CONFIG can't be used.
var ErrBadPath = errors.New("MAKO_CONFIG must be a full path ending in .json")

// Workspace is a saved login. Its token is in the SecretStore, never here.
type Workspace struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	TokenName string `json:"tokenName,omitempty"`
}

// Key identifies the login across servers and names its secret.
func (w Workspace) Key() string { return w.URL + "|" + w.ID }

// Config is the settings file.
type Config struct {
	// Current is the Key of the workspace used when --workspace is not given.
	Current    string      `json:"current,omitempty"`
	Workspaces []Workspace `json:"workspaces"`

	path string
}

// DefaultPath returns MAKO_CONFIG when set, else ~/.config/mako/config.json.
func DefaultPath() (string, error) {
	if p := os.Getenv("MAKO_CONFIG"); p != "" {
		if !filepath.IsAbs(p) || filepath.Ext(p) != ".json" {
			return "", ErrBadPath
		}
		return filepath.Clean(p), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("finding the home folder: %w", err)
	}
	return filepath.Join(home, ".config", "mako", "config.json"), nil
}

// Load reads path. A missing file gives an empty Config.
func Load(path string) (*Config, error) {
	c := &Config{path: path}
	data, err := os.ReadFile(path) //nolint:gosec // G304: path is the user's own setting
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading settings: %w", err)
	}
	if err := json.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("reading settings in %s: %w", path, err)
	}
	return c, nil
}

// Save replaces the file in one step, readable by the user only.
func (c *Config) Save() error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding settings: %w", err)
	}
	return writePrivate(c.path, append(data, '\n'))
}

func writePrivate(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating the settings folder: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".config-*.tmp") // created with mode 0600
	if err != nil {
		return fmt.Errorf("saving settings: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
			err = fmt.Errorf("saving settings: %w", err)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Put adds w, or replaces the login with the same Key, and makes it current.
func (c *Config) Put(w Workspace) {
	c.Current = w.Key()
	for i := range c.Workspaces {
		if c.Workspaces[i].Key() == w.Key() {
			c.Workspaces[i] = w
			return
		}
	}
	c.Workspaces = append(c.Workspaces, w)
}

// Remove forgets the login with key. It never picks a new current workspace,
// so a later paid command can't land in one the user didn't choose.
func (c *Config) Remove(key string) {
	kept := c.Workspaces[:0]
	for _, w := range c.Workspaces {
		if w.Key() != key {
			kept = append(kept, w)
		}
	}
	c.Workspaces = kept
	if c.Current == key {
		c.Current = ""
	}
}

// Find returns the login matching query (Key, ID, or name in any case), or the
// current one when query is empty.
func (c *Config) Find(query string) (Workspace, error) {
	if len(c.Workspaces) == 0 {
		return Workspace{}, ErrNotLoggedIn
	}
	query = strings.TrimSpace(query)
	var matches []Workspace
	for _, w := range c.Workspaces {
		if query == "" && w.Key() == c.Current ||
			query != "" && (w.Key() == query || w.ID == query || strings.EqualFold(w.Name, query)) {
			matches = append(matches, w)
		}
	}
	switch {
	case len(matches) == 1:
		return matches[0], nil
	case len(matches) > 1:
		// Quoted because the "|" in a key is a pipe to the shell.
		keys := make([]string, len(matches))
		for i, w := range matches {
			keys[i] = "'" + w.Key() + "'"
		}
		return Workspace{}, fmt.Errorf("more than one saved workspace matches %q. Use the full ID, with the quotes: %s", query, strings.Join(keys, " or "))
	case query == "":
		return Workspace{}, fmt.Errorf("no workspace chosen. Run: mako auth use <name>. Saved: %s", describe(c.Workspaces))
	default:
		return Workspace{}, fmt.Errorf("no saved workspace matches %q. Saved: %s", query, describe(c.Workspaces))
	}
}

func describe(ws []Workspace) string {
	parts := make([]string, len(ws))
	for i, w := range ws {
		parts[i] = fmt.Sprintf("%s (%s, %s)", w.Name, w.ID, w.URL)
	}
	return strings.Join(parts, "; ")
}
