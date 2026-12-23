package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Coastal-Programs/makostudio-cli/internal/cli/commands"
	"github.com/Coastal-Programs/makostudio-cli/internal/common/config"
)

var (
	tokenA = "mako_" + strings.Repeat("a", 43)
	tokenB = "mako_" + strings.Repeat("b", 43)
	tokenC = "mako_" + strings.Repeat("c", 43)
)

// harness is a fake Mako Studio plus a private settings file and keychain.
type harness struct {
	t       *testing.T
	url     string
	config  string
	home    string
	secrets config.SecretStore
	tokens  map[string]string // token to workspace name; delete one to revoke it
	me      map[string]any    // overrides for /api/cli/me
	revoke  int               // status for DELETE /api/cli/me
	routes  map[string]http.HandlerFunc
	tty     bool // someone is there to answer questions
	browser func(url string) error
}

func newHarness(t *testing.T) *harness {
	h := &harness{
		t: t, config: filepath.Join(t.TempDir(), "config.json"), secrets: &config.MemorySecrets{},
		tokens: map[string]string{tokenA: "Acme", tokenB: "Beta"}, revoke: 200,
	}
	srv := httptest.NewServer(http.HandlerFunc(h.serve))
	t.Cleanup(srv.Close)
	h.url = srv.URL
	h.home = t.TempDir()
	t.Setenv("HOME", h.home) // the real one may have the skill installed
	t.Setenv("USERPROFILE", h.home)
	t.Setenv("MAKO_CONFIG", h.config)
	t.Setenv("MAKO_TOKEN", "")
	t.Setenv("MAKO_API_URL", "")
	t.Setenv("CODEX_SANDBOX_NETWORK_DISABLED", "") // so the tests also pass when Codex runs them
	return h
}

func (h *harness) serve(w http.ResponseWriter, r *http.Request) {
	if route, ok := h.routes[r.Method+" "+r.URL.Path]; ok && strings.HasPrefix(r.URL.Path, "/api/cli/login") {
		if r.Header.Get("Authorization") != "" {
			h.t.Error("a login call carried a token")
		}
		route(w, r)
		return
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	name, ok := h.tokens[token]
	if !ok {
		w.WriteHeader(401)
		_, _ = io.WriteString(w, `{"error":"This token doesn't work","code":"TOKEN_INVALID"}`)
		return
	}
	if route, ok := h.routes[r.Method+" "+r.URL.Path]; ok {
		route(w, r)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /api/cli/me":
		me := map[string]any{
			"apiVersion":  1,
			"user":        map[string]any{"id": "u1", "email": "jo@example.test", "name": "Jo"},
			"workspace":   map[string]any{"id": "id-" + name, "name": name},
			"role":        "owner",
			"token":       map[string]any{"id": "t1", "name": "laptop", "scopes": []string{"read", "write", "create"}, "expiresAt": time.Now().AddDate(0, 0, 60)},
			"access":      map[string]any{"canCreate": true, "status": "paid", "message": "Mako Studio is unlocked."},
			"connections": map[string]any{"fal": true, "anthropic": true, "chatgpt": false},
		}
		for k, v := range h.me {
			me[k] = v
		}
		_ = json.NewEncoder(w).Encode(me)
	case "DELETE /api/cli/me":
		if h.revoke == 200 {
			delete(h.tokens, token)
		}
		w.WriteHeader(h.revoke)
		_, _ = io.WriteString(w, `{}`)
	case "GET /api/cli/jobs":
		_, _ = io.WriteString(w, `{"data":[],"nextCursor":null,"hasMore":false}`)
	case "GET /api/cli/models":
		_, _ = io.WriteString(w, `{"models":[{"kind":"image","id":"i1","name":"One","price":null},{"kind":"video","id":"v1","name":"Two","somethingNew":7}]}`)
	default:
		w.WriteHeader(404)
	}
}

func (h *harness) run(stdin string, args ...string) (stdout, stderr string, err error) {
	h.t.Helper()
	var out, errOut bytes.Buffer
	a := &commands.App{Version: "test", DefaultURL: h.url, Secrets: h.secrets, In: strings.NewReader(stdin), Out: &out, Err: &errOut, Poll: time.Millisecond, Interactive: h.tty,
		Sleep: func(ctx context.Context, _ time.Duration) error { return ctx.Err() }}
	if h.browser != nil {
		a.OpenBrowser = func(_ context.Context, url string) error { return h.browser(url) }
	}
	err = Execute(h.t.Context(), a, args)
	for _, token := range []string{tokenA, tokenB, tokenC, deviceSecret} {
		if strings.Contains(out.String()+errOut.String(), token) {
			h.t.Errorf("mako %v printed a token", args)
		}
	}
	return out.String(), errOut.String(), err
}

func (h *harness) mustRun(stdin string, args ...string) string {
	h.t.Helper()
	out, errOut, err := h.run(stdin, args...)
	if err != nil {
		h.t.Fatalf("mako %v: %v\n%s", args, err, errOut)
	}
	return out
}

func (h *harness) status() string {
	h.t.Helper()
	var s struct{ Workspace string }
	if err := json.Unmarshal([]byte(h.mustRun("", "auth", "status")), &s); err != nil {
		h.t.Fatal(err)
	}
	return s.Workspace
}

func TestLoginSwitchLogout(t *testing.T) {
	h := newHarness(t)
	h.login(tokenA)
	h.login(tokenB)
	if got := h.status(); got != "Beta" {
		t.Errorf("after login: %q", got)
	}
	if out := h.mustRun("", "auth", "status", "-w", "acme"); !strings.Contains(out, `"workspace":"Acme"`) {
		t.Errorf("--workspace ignored: %s", out)
	}
	h.mustRun("", "auth", "use", "acme")
	if got := h.status(); got != "Acme" {
		t.Errorf("after use: %q", got)
	}
	saved, err := os.ReadFile(h.config)
	if err != nil || strings.Contains(string(saved), "mako_") {
		t.Errorf("settings file: %v\n%s", err, saved)
	}

	if out := h.mustRun("", "auth", "logout"); !strings.Contains(out, `"revoked":true`) {
		t.Errorf("logout: %s", out)
	}
	if _, ok := h.tokens[tokenA]; ok {
		t.Error("the token wasn't revoked on the server")
	}
	if _, _, err := h.run("", "auth", "status"); err == nil || !strings.Contains(err.Error(), "mako auth use") {
		t.Errorf("logout must not move to another workspace: %v", err)
	}
}

func TestLoginAndUseRefuseWorkspaceFlag(t *testing.T) {
	h := newHarness(t)
	h.browserLogin(approved(tokenB))
	h.browser = func(string) error { t.Error("opened a browser"); return nil }
	if _, _, err := h.run("", "auth", "login", "-w", "Acme"); err == nil || !strings.Contains(err.Error(), "--workspace") {
		t.Errorf("login: %v", err)
	}
	h.browser = nil
	if _, err := os.Stat(h.config); !os.IsNotExist(err) {
		t.Errorf("a refused login saved something: %v", err)
	}
	if _, err := h.secrets.Get(h.url + "|id-Beta"); err == nil {
		t.Error("a refused login saved the token")
	}

	h.login(tokenB)
	h.login(tokenA)
	if _, _, err := h.run("", "auth", "use", "beta", "-w", "Acme"); err == nil || !strings.Contains(err.Error(), "mako auth use") {
		t.Errorf("use: %v", err)
	}
	if got := h.status(); got != "Acme" {
		t.Errorf("a refused use switched to %q", got)
	}
}

func TestLoginRefusesTokenInCommand(t *testing.T) {
	h := newHarness(t)
	if _, _, err := h.run("", "auth", "login", tokenA); err == nil {
		t.Error("accepted") // run also checks that nothing printed the token
	}
	if _, _, err := h.run("", tokenA); err == nil {
		t.Error("accepted as a command")
	}
}

func TestGroupRefusesUnknownCommands(t *testing.T) {
	h := newHarness(t)
	for _, arg := range []string{"lgoin", tokenA} { // run also checks that nothing printed the token
		out, errOut, err := h.run("", "auth", arg)
		if err == nil || out != "" {
			t.Errorf("out %q, err %v", out, err)
		}
		var f struct{ Error string }
		if err := json.Unmarshal([]byte(errOut), &f); err != nil || !strings.Contains(f.Error, "unknown command") {
			t.Errorf("stderr %q: %v", errOut, err)
		}
	}
	if out := h.mustRun("", "auth"); !strings.Contains(out, "logout") {
		t.Errorf("no help: %s", out)
	}
}

func TestLoginRefusesOtherAPIVersions(t *testing.T) {
	h := newHarness(t)
	for version, want := range map[int]string{0: "web address", 2: "Update"} {
		h.me = map[string]any{"apiVersion": version}
		h.tokens[tokenA] = "Acme" // the failed login before this revoked it
		h.browserLogin(approved(tokenA))
		if _, _, err := h.run("", "auth", "login"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("version %d: %v", version, err)
		}
	}
}

func TestLogoutForgetsTokenWhenRevokeFails(t *testing.T) {
	h := newHarness(t)
	h.login(tokenA)
	h.revoke = 500
	out, errOut, err := h.run("", "auth", "logout")
	if err != nil || !strings.Contains(out, `"revoked":false`) || !strings.Contains(errOut, "may still work") {
		t.Errorf("out %s, stderr %s, err %v", out, errOut, err)
	}
	if _, err := h.secrets.Get(h.url + "|id-Acme"); err == nil {
		t.Error("the token is still in the keychain")
	}
}

func TestLogoutWithQueuedJobs(t *testing.T) {
	const note = "Those sent with this login will fail"
	for _, tt := range []struct {
		name   string
		status int
		body   string
		revoke int
		notes  bool
	}{
		{"queued", 200, jobsPage("running", "queued"), 200, true},
		{"none queued", 200, jobsPage("running", "succeeded"), 200, false},
		{"listing fails", 500, `{}`, 200, false},
		{"revoke fails", 200, jobsPage("queued"), 500, false}, // the jobs can still run
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.login(tokenA)
			h.routes["GET /api/cli/jobs"] = reply(tt.status, tt.body)
			h.revoke = tt.revoke
			_, errOut, err := h.run("", "auth", "logout")
			if err != nil || strings.Contains(errOut, note) != tt.notes {
				t.Errorf("err %v, stderr %s", err, errOut)
			}
			if _, works := h.tokens[tokenA]; works != (tt.revoke != 200) {
				t.Errorf("login works: %v", works)
			}
			if _, err := h.secrets.Get(h.url + "|id-Acme"); err == nil {
				t.Error("the token is still in the keychain")
			}
		})
	}
}

func TestEnvironmentToken(t *testing.T) {
	h := newHarness(t)
	h.login(tokenA)
	t.Setenv("MAKO_TOKEN", tokenB)
	if got := h.status(); got != "Beta" {
		t.Errorf("MAKO_TOKEN not used: %q", got)
	}
	if _, _, err := h.run("", "auth", "status", "-w", "Acme"); err == nil {
		t.Error("--workspace with MAKO_TOKEN must be refused, not ignored")
	}
	h.mustRun("", "auth", "logout")
	if _, ok := h.tokens[tokenB]; !ok {
		t.Error("logout revoked MAKO_TOKEN")
	}
}

func TestBlankEnvironmentTokenIsNotMentioned(t *testing.T) {
	h := newHarness(t)
	t.Setenv("MAKO_TOKEN", " ")
	h.login(tokenA)
	h.browserLogin(approved(tokenA))
	for _, args := range [][]string{{"auth", "login"}, {"auth", "use", "acme"}, {"auth", "logout"}} {
		_, errOut, err := h.run("", args...)
		if err != nil || strings.Contains(errOut, "MAKO_TOKEN is") {
			t.Errorf("mako %v: stderr %q, err %v", args, errOut, err)
		}
	}
}

func TestBadAddressIsNotBlamedOnToken(t *testing.T) {
	h := newHarness(t)
	t.Setenv("MAKO_TOKEN", tokenA)
	t.Setenv("MAKO_API_URL", "my.makostudio.app")
	_, _, err := h.run("", "models")
	if err == nil || !strings.HasPrefix(err.Error(), "MAKO_API_URL: ") || strings.Contains(err.Error(), "MAKO_TOKEN") {
		t.Errorf("models: %v", err)
	}
	out, _, err := h.run("", "doctor")
	if err == nil {
		t.Error("doctor passed")
	}
	var checks []struct{ Check, Status, Message string }
	if err := json.Unmarshal([]byte(out), &checks); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if len(checks) != 1 || checks[0].Check != "login" || checks[0].Status != "fail" || !strings.HasPrefix(checks[0].Message, "MAKO_API_URL: ") {
		t.Errorf("doctor: %+v", checks)
	}
}

func TestSavedTokenStaysWithItsServer(t *testing.T) {
	h := newHarness(t)
	h.login(tokenA)
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("the saved token was sent to another server")
	}))
	defer other.Close()
	t.Setenv("MAKO_API_URL", other.URL)
	if _, _, err := h.run("", "auth", "status"); err == nil {
		t.Error("want an error")
	}
}

func TestErrorsAreJSON(t *testing.T) {
	const (
		unsetEnv = ". Unset MAKO_TOKEN, then run: mako auth login"
		logIn    = ". Run: mako auth login"
	)
	for _, tt := range []struct {
		name  string
		env   string // MAKO_TOKEN
		saved bool   // log in with tokenB before it is revoked
		args  []string
		want  string
	}{
		{"MAKO_TOKEN", tokenB, false, []string{"models"}, unsetEnv},
		{"MAKO_TOKEN over a saved login", tokenB, true, []string{"auth", "status"}, unsetEnv},
		{"saved login", "", true, []string{"models"}, logIn},
		{"saved login, blank MAKO_TOKEN", " ", true, []string{"models"}, logIn},
		{"new login", "", false, []string{"auth", "login"}, logIn},
		{"new login with MAKO_TOKEN set", tokenA, false, []string{"auth", "login"}, logIn},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			if tt.saved {
				h.login(tokenB)
			}
			t.Setenv("MAKO_TOKEN", tt.env)
			delete(h.tokens, tokenB)
			h.browserLogin(approved(tokenB))
			out, errOut, err := h.run("", tt.args...)
			if err == nil || out != "" {
				t.Errorf("out %q, err %v", out, err)
			}
			var f struct {
				Error, Code string
				Status      int
			}
			_, failure, _ := strings.Cut("\n"+errOut, "\n{") // a login prints notes first
			if err := json.Unmarshal([]byte("{"+failure), &f); err != nil {
				t.Fatalf("%v: %s", err, errOut)
			}
			if f.Code != "TOKEN_INVALID" || f.Status != 401 || !strings.HasSuffix(f.Error, tt.want) {
				t.Errorf("got %+v, want it to end %q", f, tt.want)
			}
		})
	}
}

func TestMissingPermissionSaysToLogInAgain(t *testing.T) {
	h := newHarness(t)
	h.login(tokenA)
	h.routes["GET /api/assets"] = reply(403, `{"error":"This needs the write permission.","code":"TOKEN_SCOPE"}`)
	if _, errOut, err := h.run("", "assets", "list"); err == nil || !strings.Contains(errOut, "permission. Run: mako auth login") {
		t.Errorf("err %v, stderr %s", err, errOut)
	}
}

func TestDoctorSaysHowToReplaceToken(t *testing.T) {
	for _, tt := range []struct{ name, env, want string }{
		{"MAKO_TOKEN", tokenB, ". Unset MAKO_TOKEN, then run: mako auth login"},
		{"saved login", "", ". Run: mako auth login"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.login(tokenB)
			t.Setenv("MAKO_TOKEN", tt.env)
			delete(h.tokens, tokenB)
			out, _, err := h.run("", "doctor")
			if err == nil {
				t.Error("doctor passed")
			}
			var checks []struct{ Check, Message string }
			if err := json.Unmarshal([]byte(out), &checks); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			last := checks[len(checks)-1]
			if last.Check != "token" || !strings.HasSuffix(last.Message, tt.want) {
				t.Errorf("got %+v, want it to end %q", last, tt.want)
			}
		})
	}
}

func TestDoctor(t *testing.T) {
	for _, tt := range []struct {
		name  string
		setup func(*harness)
		want  map[string]string
		fails bool
	}{
		{"healthy", func(*harness) {}, map[string]string{"login": "ok", "connection": "ok", "token": "ok", "permissions": "ok", "billing": "ok", "fal": "ok", "chatgpt": "warn"}, false},
		{"revoked token", func(h *harness) { delete(h.tokens, tokenA) }, map[string]string{"connection": "ok", "token": "fail"}, true},
		{"trial over", func(h *harness) {
			h.me = map[string]any{"access": map[string]any{"canCreate": false, "message": "Your free trial has ended."}}
		}, map[string]string{"billing": "fail"}, true},
		{"no fal key", func(h *harness) { h.me = map[string]any{"connections": map[string]any{}} }, map[string]string{"fal": "fail", "anthropic": "warn"}, true},
		{"token nearly expired, read only", func(h *harness) {
			h.me = map[string]any{"token": map[string]any{"scopes": []string{"read"}, "expiresAt": time.Now().Add(time.Hour)}}
		}, map[string]string{"token": "warn", "permissions": "warn"}, false},
		{"not set up", func(*harness) { _ = os.Unsetenv("MAKO_TOKEN") }, map[string]string{"login": "fail"}, true},
		{"server down", func(h *harness) { _ = os.Setenv("MAKO_API_URL", "https://127.0.0.1:1") }, map[string]string{"connection": "fail"}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			t.Setenv("MAKO_TOKEN", tokenA)
			tt.setup(h)
			out, _, err := h.run("", "doctor")
			if (err != nil) != tt.fails {
				t.Errorf("err = %v", err)
			}
			var checks []struct{ Check, Status string }
			if err := json.Unmarshal([]byte(out), &checks); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			got := map[string]string{}
			for _, c := range checks {
				got[c.Check] = c.Status
			}
			for name, status := range tt.want {
				if got[name] != status {
					t.Errorf("%s = %q, want %q", name, got[name], status)
				}
			}
		})
	}
}

func TestModels(t *testing.T) {
	h := newHarness(t)
	t.Setenv("MAKO_TOKEN", tokenA)
	if out := h.mustRun("", "models", "--kind", "video"); strings.TrimSpace(out) != `[{"kind":"video","id":"v1","name":"Two","somethingNew":7}]` {
		t.Errorf("got %s", out)
	}
	if _, _, err := h.run("", "models", "--kind", "smell"); err == nil || !strings.Contains(err.Error(), "image, video") {
		t.Errorf("err = %v", err)
	}
	if out := h.mustRun("", "models", "-o", "table"); !strings.HasPrefix(out, "KIND") {
		t.Errorf("table: %s", out)
	}
	if _, _, err := h.run("", "models", "-o", "yaml"); err == nil {
		t.Error("unknown format accepted")
	}
}

func TestModelsRefusesNewerAPIVersion(t *testing.T) {
	h := newHarness(t)
	t.Setenv("MAKO_TOKEN", tokenA)
	h.me = map[string]any{"apiVersion": 2}
	out, _, err := h.run("", "models")
	if err == nil || !strings.Contains(err.Error(), "Update") || out != "" {
		t.Errorf("out %q, err %v", out, err)
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

func TestInterruptedReadStops(t *testing.T) {
	h := newHarness(t)
	t.Setenv("MAKO_TOKEN", tokenA)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pw.Close() })
	// Cancel once the read has started, then block on the silent pipe.
	in := readerFunc(func(p []byte) (int, error) { cancel(); return pr.Read(p) })
	var out, errOut bytes.Buffer
	a := &commands.App{Version: "test", DefaultURL: h.url, Secrets: h.secrets, In: in, Out: &out, Err: &errOut}
	done := make(chan error, 1)
	go func() { done <- Execute(ctx, a, []string{"quotes", "create", "-"}) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || !strings.Contains(errOut.String(), `"error": "stopped"`) {
			t.Errorf("err %v, stderr %s", err, errOut.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("mako kept waiting for a silent pipe after being stopped")
	}
}

func TestOneModel(t *testing.T) {
	h := assetHarness(t)
	h.routes["GET /api/cli/models"] = reply(200, `{"models":[{"kind":"swap","id":"kling","name":"A"},{"kind":"talking-character","id":"kling","name":"B"},{"kind":"video","id":"v1","name":"Two"}]}`)
	if out := h.mustRun("", "models", "v1"); strings.TrimSpace(out) != `{"kind":"video","id":"v1","name":"Two"}` {
		t.Errorf("got %s", out)
	}
	if out := h.mustRun("", "models", "kling", "--kind", "swap"); !strings.Contains(out, `"name":"A"`) {
		t.Errorf("got %s", out)
	}
	if exit, f := h.exit("models", "kling"); exit != commands.ExitUsage || !strings.Contains(f.Error, "swap or talking-character") {
		t.Errorf("exit %d, %+v", exit, f)
	}
	if exit, _ := h.exit("models", "nope"); exit != commands.ExitNotFound {
		t.Errorf("exit %d", exit)
	}
}

func TestVersionFlag(t *testing.T) {
	if out := newHarness(t).mustRun("", "--version"); out != "mako test\n" {
		t.Errorf("got %q", out)
	}
}

func TestCommandsListsEverything(t *testing.T) {
	var got struct {
		GlobalFlags []struct{ Name, Default string }
		Commands    []struct {
			Command, Usage, Description string
			Flags                       []struct {
				Name, Short, Default string
				Required             bool
			}
		}
	}
	if err := json.Unmarshal([]byte(newHarness(t).mustRun("", "commands")), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.GlobalFlags) != 2 || got.GlobalFlags[0].Default != "json" {
		t.Errorf("global flags %+v", got.GlobalFlags)
	}
	seen := map[string]bool{}
	for _, c := range got.Commands {
		seen[c.Command] = true
		for _, f := range c.Flags {
			switch c.Command + " " + f.Name {
			case "mako talk --image":
				seen["required"] = f.Required
			case "mako image --yes":
				seen["short"] = f.Short == "-y"
			case "mako image --help", "mako image --output":
				t.Errorf("%s lists %s", c.Command, f.Name)
			}
		}
	}
	for _, want := range []string{"mako image", "mako video", "mako video edit join", "mako jobs wait", "mako characters voice set", "required", "short"} {
		if !seen[want] {
			t.Errorf("no %s", want)
		}
	}
	for _, group := range []string{"mako jobs", "mako video edit", "mako completion", "mako help"} {
		if seen[group] {
			t.Errorf("lists %s", group)
		}
	}
}
