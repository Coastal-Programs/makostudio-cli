package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Coastal-Programs/makostudio-cli/internal/cli/commands"
)

// failure is what a script sees when a command fails.
type failed struct {
	Error, Code string
	Retryable   *bool
}

func (h *harness) exit(args ...string) (int, failed) {
	h.t.Helper()
	_, errOut, err := h.run("", args...)
	var f failed
	if err != nil {
		_, body, _ := strings.Cut(errOut, "{\n") // notes and questions come first
		if jsonErr := json.Unmarshal([]byte("{"+body), &f); jsonErr != nil {
			h.t.Fatalf("mako %v: %v: %s", args, jsonErr, errOut)
		}
	}
	return commands.ExitCode(err), f
}

func TestExitCodes(t *testing.T) {
	image := []string{"image", "--prompt", "x", "--yes"}
	answer := func(status int, body string) func(*studio) {
		return func(s *studio) { s.routes["POST /api/cli/quote"] = reply(status, body) }
	}
	job := func(state string) func(*studio) { return func(s *studio) { s.states = []string{state} } }
	wait := []string{"jobs", "wait", jobID}
	for _, c := range []struct {
		name  string
		setup func(*studio)
		args  []string
		exit  int
		code  string
	}{
		{"worked", nil, image, 0, ""},
		{"unknown command", nil, []string{"imagine"}, 3, "USAGE"},
		{"unknown flag", nil, []string{"image", "--size", "1"}, 3, "USAGE"},
		{"missing argument", nil, []string{"jobs", "get"}, 3, "USAGE"},
		{"missing required flag", nil, []string{"characters", "create"}, 3, "USAGE"},
		{"bad format", nil, []string{"models", "-o", "yaml"}, 3, "USAGE"},
		{"bad setting", nil, []string{"image", "--yes"}, 3, "USAGE"},
		{"missing file", nil, append(image, "--image", "nope.png"), 3, "USAGE"},
		{"bad ID", nil, []string{"jobs", "get", "x"}, 3, "USAGE"},
		{"refused setting", answer(400, `{"error":"Too long"}`), image, 3, "USAGE"},
		{"revoked login", func(s *studio) { delete(s.tokens, tokenA) }, image, 4, "TOKEN_INVALID"},
		{"not logged in", func(s *studio) { s.t.Setenv("MAKO_TOKEN", "") }, image, 4, "LOGIN_REQUIRED"},
		{"not a token", func(s *studio) { s.t.Setenv("MAKO_TOKEN", "x") }, image, 4, "LOGIN_REQUIRED"},
		{"read only login", func(s *studio) { s.me = map[string]any{"token": map[string]any{"scopes": []string{"read"}}} }, image, 4, "TOKEN_SCOPE"},
		{"no such job", nil, []string{"jobs", "get", goneID}, 5, "NOT_FOUND"},
		{"no such run", nil, []string{"jobs", "resume", goneID}, 5, "NOT_FOUND"},
		{"conflict", answer(409, `{"error":"Changed"}`), image, 6, "CONFLICT"},
		{"rate limit", answer(429, `{"error":"Slow down","code":"RATE_LIMITED","retryable":false}`), image, 7, "RATE_LIMITED"},
		{"server problem", answer(500, ``), image, 8, "UNAVAILABLE"},
		{"doctor", func(s *studio) { s.me = map[string]any{"connections": map[string]any{}} }, []string{"doctor"}, 9, "CHECKS_FAILED"},
		{"no yes", nil, image[:3], 10, "CONFIRMATION_REQUIRED"},
		{"declined", func(s *studio) { s.tty = true }, image[:3], 10, "DECLINED"},
		{"no rights flag", nil, []string{"video", "swap", "video:" + videoID, "--model", "e", "--yes"}, 10, "RIGHTS_REQUIRED"},
		{"billing", func(s *studio) { s.me = map[string]any{"access": map[string]any{"canCreate": false}} }, image, 11, "BILLING_REQUIRED"},
		{"no fal key", func(s *studio) { s.me = map[string]any{"connections": map[string]any{}} }, image, 11, "NO_API_KEY"},
		{"storage full", answer(507, `{"error":"Full","code":"STORAGE_LIMIT"}`), image, 11, "STORAGE_LIMIT"},
		{"storage full when sending", func(s *studio) {
			s.send = func(w http.ResponseWriter, _ int) bool {
				reply(507, `{"error":"Full","code":"STORAGE_LIMIT"}`)(w, nil)
				return false
			}
		}, image, 11, "STORAGE_LIMIT"},
		{"fal is out of credit", job(`"status":"failed","error":{"error":"Top up","code":"INSUFFICIENT_CREDITS"}`), wait, 11, "INSUFFICIENT_CREDITS"},
		{"job failed", job(`"status":"failed","error":{"error":"Blocked","code":"CONTENT_POLICY"}`), wait, 12, "CONTENT_POLICY"},
		{"job failed without a reason", job(`"status":"failed"`), wait, 12, "JOB_FAILED"},
		{"job lost", job(`"status":"unknown"`), wait, 13, "OUTCOME_UNKNOWN"},
		{"lost answer", func(s *studio) {
			s.send = func(w http.ResponseWriter, _ int) bool {
				reply(502, `{"error":"Busy","retryable":true}`)(w, nil)
				return false
			}
		}, image, 13, "OUTCOME_UNKNOWN"},
		{"unreadable answer", func(s *studio) {
			s.send = func(w http.ResponseWriter, _ int) bool { _, _ = io.WriteString(w, "<html>"); return false }
		}, image, 13, "OUTCOME_UNKNOWN"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newStudio(t)
			if c.setup != nil {
				c.setup(s)
			}
			exit, f := s.exit(c.args...)
			if exit != c.exit || f.Code != c.code {
				t.Errorf("exit %d, %+v, want %d %s", exit, f, c.exit, c.code)
			}
			if exit == commands.ExitUnknown && (f.Retryable == nil || *f.Retryable) {
				t.Error("said it is fine to try again")
			}
			if left := s.savedRuns(); exit == commands.ExitAccount && len(left) != 0 {
				t.Errorf("runs left: %v", left)
			}
		})
	}
	if got := commands.ExitCode(context.Canceled); got != 130 {
		t.Errorf("Ctrl-C exits with %d", got)
	}
}

func TestBadPathsAreUsageMistakes(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	write(t, file, "x")
	image := []string{"image", "--prompt", "x", "--yes"}
	for _, c := range []struct {
		name, token, config string
		args                []string
		contacted           bool // the login and price are checked before the run is saved
	}{
		{"settings path", "", "relative.json", []string{"models"}, false},
		{"settings path when saving the run", tokenA, "relative.json", image, true},
		{"image folder", tokenA, "", append(image[:4:4], "--out", file), false},
		{"wait folder", tokenA, "", []string{"jobs", "wait", jobID, "--out", file}, false},
		{"download folder", tokenA, "", []string{"assets", "download", "image:" + imageID, "--out", file}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newStudio(t)
			t.Setenv("MAKO_TOKEN", c.token)
			if c.config != "" {
				t.Setenv("MAKO_CONFIG", c.config)
			}
			var logins atomic.Int32
			s.routes["GET /api/cli/me"] = func(w http.ResponseWriter, r *http.Request) {
				logins.Add(1)
				reply(200, `{"apiVersion":1,"workspace":{"id":"w1"},"token":{"scopes":["create"]},"access":{"canCreate":true},"connections":{"fal":true}}`)(w, r)
			}
			if exit, f := s.exit(c.args...); exit != 3 || f.Code != "USAGE" {
				t.Errorf("exit %d, %+v", exit, f)
			}
			if len(s.keys) != 0 || (logins.Load() > 0) != c.contacted {
				t.Errorf("%d jobs sent, %d login checks", len(s.keys), logins.Load())
			}
		})
	}
}

// The download can be retried, but the command would make and charge for it again.
func TestFailedSaveIsNotRetryable(t *testing.T) {
	busy := reply(503, `{"error":"Busy","retryable":true}`)
	check := func(t *testing.T, exit int, f failed) {
		t.Helper()
		if exit != 1 || f.Code != commands.CodeSave || f.Retryable == nil || *f.Retryable {
			t.Errorf("exit %d, %+v", exit, f)
		}
	}
	t.Run("image", func(t *testing.T) {
		s := newStudio(t)
		s.routes["GET /api/media/images/"+imageID] = busy
		exit, f := s.exit("image", "--prompt", "x", "--yes", "--out", t.TempDir())
		check(t, exit, f)
	})
	t.Run("workflow", func(t *testing.T) {
		s := newFlowServer(t)
		s.routes["GET /api/media/images/"+imageID] = busy
		exit, f := s.exit("workflows", "run", flowID, "--all", "--yes", "--out", t.TempDir())
		check(t, exit, f)
	})
}

func TestExitWhenNobodyAnswers(t *testing.T) {
	h := newHarness(t)
	t.Setenv("MAKO_TOKEN", tokenA)
	t.Setenv("MAKO_API_URL", "https://127.0.0.1:1")
	if exit, f := h.exit("auth", "login"); exit != 8 || f.Code != "UNAVAILABLE" {
		t.Errorf("exit %d, %+v", exit, f)
	}
}

func TestExitAfterRefusedLogin(t *testing.T) {
	h := newHarness(t)
	h.browserLogin(`{"error":"access_denied"}`)
	if exit, f := h.exit("auth", "login"); exit != 4 || f.Code != "LOGIN_REQUIRED" {
		t.Errorf("exit %d, %+v", exit, f)
	}
}

func TestResumeWithoutAnAnswerIsStillUnknown(t *testing.T) {
	busy := func(w http.ResponseWriter) { reply(502, `{"error":"Busy","retryable":true}`)(w, nil) }
	drop := func(w http.ResponseWriter) {
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, "{")
		_ = http.NewResponseController(w).Flush()
		panic(http.ErrAbortHandler)
	}
	for _, c := range []struct {
		name   string
		answer func(http.ResponseWriter)
		login  bool // the login check gets the answer, before the run is sent
	}{
		{"server problem", busy, false},
		{"dropped connection", drop, false},
		{"server problem at the login check", busy, true},
		{"dropped connection at the login check", drop, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newStudio(t)
			s.send = func(w http.ResponseWriter, _ int) bool { w.WriteHeader(500); return false }
			if exit, f := s.exit("image", "--prompt", "x", "--yes"); exit != 13 {
				t.Fatalf("exit %d, %+v", exit, f)
			}
			key := s.keys[0]
			if c.login {
				s.routes["GET /api/cli/me"] = func(w http.ResponseWriter, _ *http.Request) { c.answer(w) }
			} else {
				s.send = func(w http.ResponseWriter, _ int) bool { c.answer(w); return false }
			}
			_, errOut, err := s.run("", "jobs", "resume", key)
			if exit := commands.ExitCode(err); exit != 13 || !strings.Contains(errOut, `"code": "OUTCOME_UNKNOWN"`) || !strings.Contains(errOut, `"retryable": false`) {
				t.Errorf("exit %d, stderr %s", exit, errOut)
			}
			if !strings.Contains(errOut, "mako jobs resume "+key) || len(s.savedRuns()) != 1 {
				t.Errorf("stderr %s, runs %v", errOut, s.savedRuns())
			}
			for _, k := range s.keys {
				if k != key {
					t.Errorf("sent under another key: %v", s.keys)
				}
			}
		})
	}
}

func TestRefusedOrStoppedResumeKeepsTheRun(t *testing.T) {
	s := newStudio(t)
	t.Setenv("MAKO_TOKEN", tokenA)
	s.send = func(w http.ResponseWriter, _ int) bool { w.WriteHeader(500); return false }
	if exit, f := s.exit("image", "--prompt", "x", "--yes"); exit != 13 {
		t.Fatalf("exit %d, %+v", exit, f)
	}
	for _, c := range []struct {
		status, exit int
		code         string
	}{{401, 4, "TOKEN_INVALID"}, {402, 11, "BILLING_REQUIRED"}, {429, 7, "RATE_LIMITED"}, {507, 11, "STORAGE_LIMIT"}} {
		s.send = func(w http.ResponseWriter, _ int) bool {
			reply(c.status, `{"error":"No","code":"`+c.code+`","retryable":false}`)(w, nil)
			return false
		}
		if exit, f := s.exit("jobs", "resume", s.keys[0]); exit != c.exit || f.Code != c.code || len(s.savedRuns()) != 1 {
			t.Errorf("%d: exit %d, %+v, runs %v", c.status, exit, f, s.savedRuns())
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.send = func(http.ResponseWriter, int) bool { cancel(); return false }
	var out, errOut bytes.Buffer
	a := &commands.App{Version: "test", DefaultURL: s.url, Secrets: s.secrets, Out: &out, Err: &errOut}
	err := Execute(ctx, a, []string{"jobs", "resume", s.keys[0]})
	if exit := commands.ExitCode(err); exit != 130 || len(s.savedRuns()) != 1 {
		t.Errorf("Ctrl-C: exit %d, stderr %s, runs %v", exit, errOut.String(), s.savedRuns())
	}

	s.routes["GET /api/cli/me"] = reply(500, ``)
	if exit, _ := s.exit("jobs", "resume", goneID); exit != 8 {
		t.Errorf("a run that isn't saved exits with %d", exit)
	}
}

// These have no Idempotency-Key, so an unclear answer must never look safe to retry.
func TestUnclearAnswerWithoutARunIsUnknown(t *testing.T) {
	const link = "https://shop.test/hat"
	improve := []string{"prompts", "improve", "a cat", "--model", "k4", "--yes"}
	load := []string{"products", "import", link, "--confirm-product-rights", "--workflow", "--yes"}
	busy := reply(502, `{"error":"Try again","retryable":true}`)
	drop := func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }
	page := reply(200, `<html>`)
	for _, c := range []struct {
		name   string
		args   []string
		answer http.HandlerFunc
		exit   int
		code   string
	}{
		{"improve, server problem", improve, busy, 13, "OUTCOME_UNKNOWN"},
		{"improve, dropped connection", improve, drop, 13, "OUTCOME_UNKNOWN"},
		{"improve, unreadable answer", improve, page, 13, "OUTCOME_UNKNOWN"},
		{"improve, no prompt in the answer", improve, reply(200, `{}`), 13, "OUTCOME_UNKNOWN"},
		{"improve, refused setting", improve, reply(400, `{"error":"Too long","code":"INVALID_REQUEST"}`), 3, "INVALID_REQUEST"},
		{"improve, no key", improve, reply(401, `{"error":"Add a key","code":"NO_API_KEY"}`), 11, "NO_API_KEY"},
		{"import, server problem", load, busy, 13, "OUTCOME_UNKNOWN"},
		{"import, dropped connection", load, drop, 13, "OUTCOME_UNKNOWN"},
		{"import, unreadable answer", load, page, 13, "OUTCOME_UNKNOWN"},
		{"import, refused photos", load, reply(422, `{"error":"No photos","code":"NO_USABLE_PHOTOS"}`), 3, "NO_USABLE_PHOTOS"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newStudio(t)
			s.on("POST /api/product-links/preview", 200, `{"sourceUrl":"`+link+`","name":"Hat","photos":[{"url":"https://cdn.test/0.jpg"}]}`)
			var sent atomic.Int32
			answer := func(w http.ResponseWriter, r *http.Request) { sent.Add(1); c.answer(w, r) }
			s.routes["POST /api/copilot/improve"] = answer
			s.routes["POST /api/product-links/import"] = answer
			exit, f := s.exit(c.args...)
			if exit != c.exit || f.Code != c.code || sent.Load() != 1 {
				t.Errorf("exit %d, %+v, sent %d times, want %d %s", exit, f, sent.Load(), c.exit, c.code)
			}
			if exit == commands.ExitUnknown && (f.Retryable == nil || *f.Retryable) {
				t.Error("said it is fine to try again")
			}
		})
	}

	s := newStudio(t)
	t.Setenv("MAKO_TOKEN", tokenA)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var sent atomic.Int32
	s.routes["POST /api/copilot/improve"] = func(http.ResponseWriter, *http.Request) { sent.Add(1); cancel() }
	var out, errOut bytes.Buffer
	a := &commands.App{Version: "test", DefaultURL: s.url, Secrets: s.secrets, Out: &out, Err: &errOut}
	if exit := commands.ExitCode(Execute(ctx, a, improve)); exit != 130 || sent.Load() != 1 {
		t.Errorf("Ctrl-C: exit %d, sent %d times, stderr %s", exit, sent.Load(), errOut.String())
	}
}

// Each of these saves something new, so a lost answer must not look safe to retry.
func TestLostAnswerAfterSavingIsUnknown(t *testing.T) {
	drop := func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }
	photo, flow := file(t, "a.png"), file(t, "flow.json")
	if err := os.WriteFile(flow, []byte(`{"name":"Ad","nodes":[{"id":"n","type":"prompt","position":{"x":0,"y":0},"data":{}}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	key := "file:" + storedURL
	character := []string{"characters", "create", "--name", "Sam", "--photo", key, "--confirm-face-rights"}
	product := []string{"products", "create", "--name", "Hat", "--photo", key}
	upload := []string{"assets", "upload", photo}
	addPhoto := []string{"products", "update", joID, "--add-photo", photo}
	voice := []string{"characters", "voice", "set", samID, file(t, "a.mp3"), "--confirm-voice-rights"}
	for _, c := range []struct {
		name, route string
		answer      http.HandlerFunc
		args        []string
		exit        int
		code        string
		message     string
	}{
		{"character", "POST /api/characters", drop, character, 13, "OUTCOME_UNKNOWN", ""},
		{"product", "POST /api/products", drop, product, 13, "OUTCOME_UNKNOWN", ""},
		{"prompt", "POST /api/prompts", drop, []string{"prompts", "create", "--title", "T", "--prompt", "p", "--image", key}, 13, "OUTCOME_UNKNOWN", ""},
		{"workflow", "POST /api/workflows", drop, []string{"workflows", "import", flow}, 13, "OUTCOME_UNKNOWN", ""},
		{"upload", "POST /api/upload", drop, upload, 13, "OUTCOME_UNKNOWN", photo},
		{"upload for a job", "POST /api/upload", drop, []string{"image", "--prompt", "x", "--image", photo, "--yes"}, 13, "OUTCOME_UNKNOWN", photo},
		{"last frame", "POST /api/videos/" + videoID + "/last-frame", drop, []string{"video", "last-frame", videoID}, 13, "OUTCOME_UNKNOWN", ""},
		{"photo added to a product", "PATCH /api/products/" + joID, drop, addPhoto, 13, "OUTCOME_UNKNOWN", ""},
		{"refused photo", "PATCH /api/products/" + joID, reply(400, `{"error":"Too many"}`), addPhoto, 3, "USAGE", ""},
		// Nothing was uploaded, and adding the same key twice is harmless.
		{"key added to a product", "PATCH /api/products/" + joID, drop, []string{"products", "update", joID, "--add-photo", key}, 8, "UNAVAILABLE", ""},
		{"voice sample", "PUT /api/characters/" + samID + "/voice", drop, voice, 13, "OUTCOME_UNKNOWN", ""},
		{"refused product", "POST /api/products", reply(400, `{"error":"Name is too long"}`), product, 3, "USAGE", ""},
		{"full storage", "POST /api/upload", reply(507, `{"error":"Full","code":"STORAGE_LIMIT"}`), upload, 11, "STORAGE_LIMIT", photo},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newStudio(t)
			s.routes["GET /api/products/"+joID] = reply(200, jo)
			s.routes["GET /api/characters/"+samID] = reply(200, sam)
			s.routes["POST /api/upload"] = reply(200, `{"urls":["/api/files/ws1/general/up1.png"],"failed":[]}`)
			var sent atomic.Int32
			s.routes[c.route] = func(w http.ResponseWriter, r *http.Request) { sent.Add(1); c.answer(w, r) }
			exit, f := s.exit(c.args...)
			if exit != c.exit || f.Code != c.code || sent.Load() != 1 || !strings.Contains(f.Error, c.message) {
				t.Errorf("exit %d, %+v, sent %d times, want %d %s", exit, f, sent.Load(), c.exit, c.code)
			}
			if exit == commands.ExitUnknown && (f.Retryable == nil || *f.Retryable) {
				t.Error("said it is fine to try again")
			}
		})
	}
}

func TestUnreadableUploadIsNotUnknown(t *testing.T) {
	photo := file(t, "a.png")
	if err := os.Chmod(photo, 0); err != nil {
		t.Fatal(err)
	}
	if f, err := os.Open(photo); err == nil {
		_ = f.Close()
		t.Skip("this user can read every file")
	}
	if exit, f := newStudio(t).exit("assets", "upload", photo); exit != 3 || f.Code != "USAGE" {
		t.Errorf("exit %d, %+v", exit, f)
	}
}
