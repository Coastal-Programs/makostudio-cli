package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Coastal-Programs/makostudio-cli/internal/cli/commands"
	"github.com/Coastal-Programs/makostudio-cli/internal/common/config"
)

const (
	deviceSecret = "device-secret"
	pending      = `{"error":"authorization_pending"}`
	hiccup       = "" // a 502
)

func approved(token string) string {
	return `{"access_token":"` + token + `","token_type":"bearer","expires_in":7776000,"scope":"read write create"}`
}

// browserLogin fakes the login routes, giving one answer per poll and repeating the last.
func (h *harness) browserLogin(answers ...string) {
	if h.routes == nil {
		h.routes = map[string]http.HandlerFunc{}
	}
	h.routes["POST /api/cli/login/device"] = func(w http.ResponseWriter, r *http.Request) {
		if name := r.PostFormValue("device_name"); name == "" || len(name) > 60 || strings.HasSuffix(name, ".local") {
			h.t.Errorf("device name %q", name)
		}
		_, _ = io.WriteString(w, `{"device_code":"`+deviceSecret+`","user_code":"BCDF-GHJK","expires_in":600,"interval":2}`)
	}
	h.routes["POST /api/cli/login/token"] = func(w http.ResponseWriter, r *http.Request) {
		if got := r.PostFormValue("device_code"); got != deviceSecret {
			h.t.Errorf("device code %q", got)
		}
		answer := answers[0]
		if len(answers) > 1 {
			answers = answers[1:]
		}
		switch {
		case answer == hiccup:
			w.WriteHeader(502)
		case strings.Contains(answer, `"error"`):
			w.WriteHeader(400)
		}
		_, _ = io.WriteString(w, answer)
	}
}

// login logs in through the browser and is given token.
func (h *harness) login(token string) {
	h.t.Helper()
	h.browserLogin(approved(token))
	h.mustRun("", "auth", "login")
}

func TestBrowserLogin(t *testing.T) {
	for name, openErr := range map[string]error{"browser opens": nil, "no browser": errors.New("none")} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.browserLogin(pending, hiccup, approved(tokenA))
			var opened string
			h.browser = func(url string) error { opened = url; return openErr }
			out, errOut, err := h.run("", "auth", "login")
			if err != nil || !strings.Contains(out, `"workspace":"Acme"`) {
				t.Fatalf("out %s, err %v", out, err)
			}
			if want := h.url + "/connect/BCDF-GHJK"; opened != want || !strings.Contains(errOut, want) {
				t.Errorf("opened %q, stderr %s", opened, errOut)
			}
			if !strings.Contains(errOut, "approve it: BCDF-GHJK") {
				t.Errorf("stderr %s", errOut)
			}
			if got := h.status(); got != "Acme" {
				t.Errorf("logged in to %q", got)
			}
		})
	}
}

func TestBrowserLoginFailures(t *testing.T) {
	for answer, want := range map[string]string{
		`{"error":"access_denied"}`:                                        "cancelled in the browser",
		`{"error":"expired_token"}`:                                        "Run it again",
		`{"error":"invalid_request","error_description":"No device code"}`: "No device code",
		approved("hunter2"):                                                "isn't a Mako access token",
		approved(tokenB):                                                   "This token doesn't work", // revoked below
		`{}`:                                                               "isn't what this version",
	} {
		h := newHarness(t)
		delete(h.tokens, tokenB)
		h.browserLogin(answer)
		if _, _, err := h.run("", "auth", "login"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", answer, err)
		}
		if _, err := os.Stat(h.config); !os.IsNotExist(err) {
			t.Errorf("%s: saved something: %v", answer, err)
		}
	}
}

func TestBrowserLoginNeedsServerSupport(t *testing.T) {
	h := newHarness(t)
	h.routes = map[string]http.HandlerFunc{"POST /api/cli/login/device": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(404) }}
	h.browser = func(string) error { t.Error("opened a browser"); return nil }
	if _, _, err := h.run("", "auth", "login"); err == nil || !strings.Contains(err.Error(), "doesn't support logging in") {
		t.Errorf("err %v", err)
	}
}

func TestBrowserLoginRefusesOddCodes(t *testing.T) {
	h := newHarness(t)
	h.browserLogin(pending)
	h.routes["POST /api/cli/login/device"] = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"device_code":"d","user_code":"../../evil","expires_in":600}`)
	}
	h.browser = func(url string) error { t.Errorf("opened %q", url); return nil }
	if _, _, err := h.run("", "auth", "login"); err == nil {
		t.Error("accepted")
	}
}

// jobsPage is a page of jobs with these states.
func jobsPage(states ...string) string {
	jobs := make([]string, len(states))
	for i, s := range states {
		jobs[i] = `{"id":"j","kind":"image","status":"` + s + `"}`
	}
	return `{"data":[` + strings.Join(jobs, ",") + `],"nextCursor":null,"hasMore":false}`
}

func TestLoginAgainDisconnectsTheOldLogin(t *testing.T) {
	const (
		mayWork   = "may still work"
		queued    = "jobs are still queued under the old login"
		unchecked = "couldn't check for queued jobs"
	)
	jobs := func(status int, body string) func(*harness) {
		return func(h *harness) {
			h.routes["GET /api/cli/jobs"] = func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer "+tokenA {
					h.t.Error("looked for jobs with the new login, which may be another person's")
				}
				reply(status, body)(w, r)
			}
		}
	}
	for _, tt := range []struct {
		name    string
		setup   func(*harness)
		revoked bool
		note    string // the only one of the notes above to be printed
	}{
		{"works", func(*harness) {}, true, ""},
		{"already revoked", func(h *harness) { delete(h.tokens, tokenA) }, true, ""},
		{"server fails", func(h *harness) { h.revoke = 500 }, false, mayWork},
		{"job queued", jobs(200, jobsPage("succeeded", "queued")), false, queued},
		{"no job queued", jobs(200, jobsPage("running", "succeeded", "failed", "unknown")), true, ""},
		{"listing fails", jobs(500, `{}`), false, unchecked},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.tokens[tokenC] = "Acme"
			h.login(tokenB) // another workspace, which must stay connected
			h.login(tokenA)
			tt.setup(h)
			h.browserLogin(approved(tokenC))
			_, errOut, err := h.run("", "auth", "login")
			if err != nil {
				t.Errorf("err %v, stderr %s", err, errOut)
			}
			for _, note := range []string{mayWork, queued, unchecked} {
				if strings.Contains(errOut, note) != (note == tt.note) {
					t.Errorf("want only note %q, stderr %s", tt.note, errOut)
				}
			}
			if _, works := h.tokens[tokenA]; works == tt.revoked {
				t.Errorf("old login works: %v", works)
			}
			if saved, err := h.secrets.Get(h.url + "|id-Acme"); err != nil || saved != tokenC {
				t.Errorf("the new login wasn't saved: %v", err)
			}
			if h.tokens[tokenB] == "" || h.tokens[tokenC] == "" {
				t.Error("revoked the wrong login")
			}
		})
	}
}

func TestInterruptedLoginStops(t *testing.T) {
	h := newHarness(t)
	h.browserLogin(pending)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var out, errOut bytes.Buffer
	a := &commands.App{Version: "test", DefaultURL: h.url, Secrets: h.secrets, Out: &out, Err: &errOut,
		Sleep: func(ctx context.Context, _ time.Duration) error { cancel(); return ctx.Err() }}
	if err := Execute(ctx, a, []string{"auth", "login"}); !errors.Is(err, context.Canceled) || !strings.Contains(errOut.String(), `"error": "stopped"`) {
		t.Errorf("err %v, stderr %s", err, errOut.String())
	}
	if _, err := os.Stat(h.config); !os.IsNotExist(err) {
		t.Errorf("saved after being stopped: %v", err)
	}
}

var errNoKeychain = errors.New("no keychain here")

// brokenSecrets is a machine with no usable keychain.
type brokenSecrets struct{ t *testing.T }

func (brokenSecrets) Get(string) (string, error) { return "", errNoKeychain }

func (b brokenSecrets) Set(string, string) error {
	b.t.Error("wrote to the keychain")
	return errNoKeychain
}

func (brokenSecrets) Delete(string) error { return errNoKeychain }

func TestLoginNeedsAKeychainFirst(t *testing.T) {
	h := newHarness(t)
	h.browserLogin(approved(tokenA))
	h.routes["POST /api/cli/login/device"] = func(w http.ResponseWriter, _ *http.Request) {
		t.Error("started a login")
		w.WriteHeader(500)
	}
	var out, errOut bytes.Buffer
	a := &commands.App{Version: "test", DefaultURL: h.url, Secrets: brokenSecrets{t}, Out: &out, Err: &errOut,
		OpenBrowser: func(context.Context, string) error { t.Error("opened a browser"); return nil },
		Sleep:       func(ctx context.Context, _ time.Duration) error { return ctx.Err() }}
	if err := Execute(t.Context(), a, []string{"auth", "login"}); !errors.Is(err, errNoKeychain) {
		t.Errorf("err %v", err)
	}
	if !strings.Contains(errOut.String(), errNoKeychain.Error()) || strings.Contains(errOut.String(), "MAKO_TOKEN") {
		t.Errorf("stderr %s", errOut.String())
	}
}

func TestFailedCheckRevokesTheNewToken(t *testing.T) {
	h := newHarness(t)
	h.me = map[string]any{"apiVersion": 2}
	h.browserLogin(approved(tokenA))
	if _, _, err := h.run("", "auth", "login"); err == nil || !strings.Contains(err.Error(), "Update") {
		t.Errorf("err %v", err)
	}
	if _, works := h.tokens[tokenA]; works {
		t.Error("the new token still works")
	}
}

func TestInterruptedCheckRevokesTheNewToken(t *testing.T) {
	h := newHarness(t)
	h.browserLogin(approved(tokenA))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	h.routes["GET /api/cli/me"] = func(_ http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	}
	var out, errOut bytes.Buffer
	a := &commands.App{Version: "test", DefaultURL: h.url, Secrets: h.secrets, Out: &out, Err: &errOut,
		Sleep: func(ctx context.Context, _ time.Duration) error { return ctx.Err() }}
	if err := Execute(ctx, a, []string{"auth", "login"}); !errors.Is(err, context.Canceled) {
		t.Errorf("err %v", err)
	}
	if _, works := h.tokens[tokenA]; works {
		t.Error("the new token still works")
	}
}

// fullSecrets can be read but refuses to save.
type fullSecrets struct{ config.SecretStore }

func (fullSecrets) Set(string, string) error { return errNoKeychain }

func TestUnsavedTokenIsRevoked(t *testing.T) {
	h := newHarness(t)
	h.secrets = fullSecrets{h.secrets}
	h.browserLogin(approved(tokenA))
	if _, _, err := h.run("", "auth", "login"); !errors.Is(err, errNoKeychain) {
		t.Errorf("err %v", err)
	}
	if _, works := h.tokens[tokenA]; works {
		t.Error("the new token still works")
	}
	if _, err := os.Stat(h.config); !os.IsNotExist(err) {
		t.Errorf("saved settings: %v", err)
	}
}

// lockSettings lets the settings file be read but not saved.
func (h *harness) lockSettings() {
	h.t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		h.t.Skip("folder permissions don't stop this user")
	}
	dir := filepath.Dir(h.config)
	h.t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // G302: a folder needs the execute bit
	if err := os.Chmod(dir, 0o500); err != nil {     //nolint:gosec // G302: as above
		h.t.Fatal(err)
	}
}

func TestLoginUndoneWhenSettingsCannotBeSaved(t *testing.T) {
	t.Run("first login", func(t *testing.T) {
		h := newHarness(t)
		h.lockSettings()
		h.browserLogin(approved(tokenA))
		if _, _, err := h.run("", "auth", "login"); !errors.Is(err, os.ErrPermission) {
			t.Errorf("err %v", err)
		}
		if _, err := h.secrets.Get(h.url + "|id-Acme"); !errors.Is(err, config.ErrSecretNotFound) {
			t.Errorf("the keychain still has the login: %v", err)
		}
		if _, works := h.tokens[tokenA]; works {
			t.Error("the new token still works")
		}
	})
	t.Run("repeat login", func(t *testing.T) {
		h := newHarness(t)
		h.tokens[tokenC] = "Acme"
		h.login(tokenA)
		h.lockSettings()
		h.browserLogin(approved(tokenC))
		if _, _, err := h.run("", "auth", "login"); !errors.Is(err, os.ErrPermission) {
			t.Errorf("err %v", err)
		}
		if saved, err := h.secrets.Get(h.url + "|id-Acme"); err != nil || saved != tokenA {
			t.Errorf("the old login wasn't put back: %v", err)
		}
		if _, works := h.tokens[tokenC]; works {
			t.Error("the new token still works")
		}
		if got := h.status(); got != "Acme" {
			t.Errorf("logged in to %q", got)
		}
	})
}

func TestCodexSandboxIsNotTakenForLoggedOut(t *testing.T) {
	h := newHarness(t)
	h.login(tokenA)
	saved := h.secrets
	h.secrets = &config.MemorySecrets{} // the sandbox answers "not found"
	t.Setenv("CODEX_SANDBOX_NETWORK_DISABLED", "1")
	for _, args := range [][]string{{"models"}, {"auth", "login"}, {"auth", "logout"}} {
		_, _, err := h.run("", args...)
		if err == nil || commands.ExitCode(err) != commands.ExitUnavailable || !strings.Contains(err.Error(), "sandbox") || strings.Contains(err.Error(), "auth login") {
			t.Errorf("mako %v: %v", args, err)
		}
	}
	h.secrets = saved
	t.Setenv("CODEX_SANDBOX_NETWORK_DISABLED", "")
	if got := h.status(); got != "Acme" {
		t.Errorf("the login was forgotten: %q", got)
	}
}
