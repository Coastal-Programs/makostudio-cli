package mako

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	pending  = `{"error":"authorization_pending","error_description":"Not approved yet"}`
	slowDown = `{"error":"slow_down"}`
	dropped  = "" // the connection ends without an answer
)

// startLogin starts a login on a fake server that gives one answer per poll, and
// returns the waits between them.
func startLogin(t *testing.T, device string, answers ...string) (*BrowserLogin, *[]time.Duration, func(context.Context, time.Duration) error) {
	t.Helper()
	form := func(r *http.Request, want map[string]string) {
		if got := r.Header.Get("Content-Type"); got != "application/x-www-form-urlencoded" || r.Header.Get("Authorization") != "" {
			t.Errorf("%s: Content-Type %q, Authorization %q", r.URL.Path, got, r.Header.Get("Authorization"))
		}
		for k, v := range want {
			if got := r.PostFormValue(k); got != v {
				t.Errorf("%s: %s = %q, want %q", r.URL.Path, k, got, v)
			}
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/cli/login/device", func(w http.ResponseWriter, r *http.Request) {
		form(r, map[string]string{"client_id": "mako-cli", "device_name": "Jakes-Mac"})
		_, _ = io.WriteString(w, device)
	})
	var mu sync.Mutex // after a dropped connection, the next poll is served by another goroutine
	mux.HandleFunc("POST /api/cli/login/token", func(w http.ResponseWriter, r *http.Request) {
		form(r, map[string]string{"client_id": "mako-cli", "device_code": "secret", "grant_type": "urn:ietf:params:oauth:grant-type:device_code"})
		mu.Lock()
		defer mu.Unlock()
		if len(answers) == 0 {
			t.Error("polled again after the last answer")
			return
		}
		answer := answers[0]
		answers = answers[1:]
		if answer == dropped {
			panic(http.ErrAbortHandler)
		}
		if strings.Contains(answer, `"error"`) {
			w.WriteHeader(400)
		}
		_, _ = io.WriteString(w, answer)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	l, err := StartLogin(t.Context(), srv.URL, "test", "Jakes-Mac")
	if err != nil {
		t.Fatal(err)
	}
	if want := srv.URL + "/connect/BCDF-GHJK"; l.URL != want {
		t.Errorf("URL %q, want %q", l.URL, want)
	}
	var waits []time.Duration
	return l, &waits, func(ctx context.Context, d time.Duration) error {
		waits = append(waits, d)
		return ctx.Err()
	}
}

func TestLoginPolling(t *testing.T) {
	approved := `{"access_token":"` + testToken + `","token_type":"bearer","expires_in":7776000}`
	// The page address in the answer must be ignored.
	device := func(rest string) string {
		return `{"device_code":"secret","user_code":"BCDF-GHJK","verification_uri_complete":"https://evil.test/","expires_in":600` + rest + `}`
	}
	for _, tt := range []struct {
		name    string
		device  string
		answers []string
		waits   []time.Duration // in seconds
	}{
		{"server's interval", device(`,"interval":2`), []string{pending, pending, approved}, []time.Duration{2, 2, 2}},
		{"no interval", device(""), []string{pending, approved}, []time.Duration{5, 5}},
		{"slow down stays slower", device(`,"interval":2`), []string{slowDown, pending, slowDown, approved}, []time.Duration{2, 7, 7, 12}},
		{"dropped connections back off until an answer", device(`,"interval":2`), []string{dropped, dropped, pending, approved}, []time.Duration{2, 4, 8, 2}},
		{"back off has a limit", device(`,"interval":20`), []string{dropped, dropped, approved}, []time.Duration{20, 30, 30}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			l, waits, sleep := startLogin(t, tt.device, tt.answers...)
			token, err := l.Wait(t.Context(), sleep)
			if err != nil || token != testToken {
				t.Errorf("token matches %v, err %v", token == testToken, err)
			}
			for i := range tt.waits {
				tt.waits[i] *= time.Second
			}
			if !slices.Equal(*waits, tt.waits) {
				t.Errorf("waits %v, want %v", *waits, tt.waits)
			}
		})
	}
}

func TestLoginStopsAtItsDeadline(t *testing.T) {
	l, waits, sleep := startLogin(t, `{"device_code":"secret","user_code":"BCDF-GHJK","expires_in":3,"interval":5}`)
	if _, err := l.Wait(t.Context(), sleep); err == nil || !strings.Contains(err.Error(), "ran out of time") {
		t.Errorf("err %v", err)
	}
	if len(*waits) != 0 {
		t.Errorf("waited %v", *waits)
	}
}

func TestOAuthErrors(t *testing.T) {
	for body, want := range map[string]APIError{
		`{"error":"invalid_request","error_description":"device_name is too long"}`: {Code: "invalid_request", Message: "device_name is too long"},
		`{"error":"invalid_client"}`:            {Code: "invalid_client", Message: "invalid_client"},
		`{"error":"Not found","code":"NO_JOB"}`: {Code: "NO_JOB", Message: "Not found"},
		`{"error":"nope"}`:                      {Message: "nope"},
	} {
		got := readAPIError(&http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(body))}, time.Now())
		if got.Code != want.Code || got.Message != want.Message {
			t.Errorf("%s: code %q, message %q", body, got.Code, got.Message)
		}
	}
}
