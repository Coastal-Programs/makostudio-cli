package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

var (
	acme  = Workspace{ID: "w1", Name: "Acme", URL: "https://a.test"}
	local = Workspace{ID: "w1", Name: "Acme", URL: "http://localhost:3000"}
	beta  = Workspace{ID: "w2", Name: "Beta", URL: "https://a.test"}
)

func TestSaveAndLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mako", "config.json")
	c, err := Load(path)
	if err != nil {
		t.Fatalf("missing file: %v", err)
	}
	c.Put(acme)
	c.Put(beta)
	if err = c.Save(); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Workspaces) != 2 || got.Current != beta.Key() {
		t.Errorf("got %+v", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", info.Mode().Perm())
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".config-*")); len(left) != 0 {
		t.Errorf("temp files left: %v", left)
	}
}

func TestLoadRefusesBrokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Error("want an error, not an empty config that would overwrite the file")
	}
}

func TestPutKeepsSameWorkspaceOnTwoServersApart(t *testing.T) {
	var c Config
	c.Put(acme)
	c.Put(local)
	renamed := acme
	renamed.Name = "Acme Two"
	c.Put(renamed)
	if len(c.Workspaces) != 2 || c.Workspaces[0].Name != "Acme Two" || c.Current != acme.Key() {
		t.Errorf("got %+v", c)
	}
}

func TestFind(t *testing.T) {
	var c Config
	if _, err := c.Find(""); err == nil || !strings.Contains(err.Error(), "mako auth login") {
		t.Errorf("empty config: %v", err)
	}
	c.Put(acme)
	c.Put(beta)
	for query, want := range map[string]string{"": "w2", "acme": "w1", "w1": "w1", "BETA": "w2"} {
		if got, err := c.Find(query); err != nil || got.ID != want {
			t.Errorf("Find(%q) = %v, %v", query, got.ID, err)
		}
	}
	if _, err := c.Find("nope"); err == nil {
		t.Error("unknown name: want an error")
	}
	c.Put(local)
	for _, query := range []string{"acme", "w1"} {
		_, err := c.Find(query)
		if err == nil || !strings.Contains(err.Error(), "more than one") ||
			!strings.Contains(err.Error(), acme.Key()) || !strings.Contains(err.Error(), local.Key()) {
			t.Errorf("ambiguous %q: %v", query, err)
		}
	}
	for _, want := range []Workspace{acme, local} {
		if got, err := c.Find(want.Key()); err != nil || got.URL != want.URL {
			t.Errorf("Find(%q) = %q, %v", want.Key(), got.URL, err)
		}
	}
}

func TestRemoveNeverPicksAnotherWorkspace(t *testing.T) {
	var c Config
	c.Put(beta)
	c.Put(acme)
	c.Remove(acme.Key())
	if len(c.Workspaces) != 1 || c.Current != "" {
		t.Fatalf("got %+v", c)
	}
	if _, err := c.Find(""); err == nil || !strings.Contains(err.Error(), "mako auth use") {
		t.Errorf("err = %v", err)
	}
}

func TestDefaultPath(t *testing.T) {
	for _, bad := range []string{"relative.json", "/tmp/mako.txt"} {
		t.Setenv("MAKO_CONFIG", bad)
		if _, err := DefaultPath(); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	t.Setenv("MAKO_CONFIG", "/tmp/mako.json")
	if p, err := DefaultPath(); err != nil || p != "/tmp/mako.json" {
		t.Errorf("got %q, %v", p, err)
	}
}

func TestKeychainErrors(t *testing.T) {
	cause := errors.New("no keychain here")
	keyring.MockInitWithError(cause)
	t.Cleanup(keyring.MockInit)
	_, getErr := Keychain{}.Get("k")
	for name, err := range map[string]error{"get": getErr, "set": Keychain{}.Set("k", "v")} {
		if !errors.Is(err, cause) || !strings.Contains(err.Error(), "needs a working system keychain") || strings.Contains(err.Error(), "MAKO_TOKEN") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSecretStores(t *testing.T) {
	keyring.MockInit() // in-memory; the real keychain is never touched
	for name, s := range map[string]SecretStore{"keychain": Keychain{}, "memory": &MemorySecrets{}} {
		if _, err := s.Get("k"); !errors.Is(err, ErrSecretNotFound) {
			t.Errorf("%s: missing key: %v", name, err)
		}
		if err := s.Set("k", "v"); err != nil {
			t.Errorf("%s: set: %v", name, err)
		}
		if v, err := s.Get("k"); err != nil || v != "v" {
			t.Errorf("%s: got %q, %v", name, v, err)
		}
		for range 2 { // deleting twice is fine
			if err := s.Delete("k"); err != nil {
				t.Errorf("%s: delete: %v", name, err)
			}
		}
	}
}
