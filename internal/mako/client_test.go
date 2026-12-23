package mako

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var testToken = "mako_" + strings.Repeat("a", 43)

func newTestClient(t *testing.T, h http.HandlerFunc) (*Client, *[]time.Duration) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, testToken, "test")
	if err != nil {
		t.Fatal(err)
	}
	var waits []time.Duration
	c.sleep = func(ctx context.Context, d time.Duration) error {
		waits = append(waits, d)
		return ctx.Err()
	}
	return c, &waits
}

func TestParseURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://My.Mako.test/": "https://my.mako.test",
		"http://localhost:3000": "http://localhost:3000",
		"http://127.0.0.1:3000": "http://127.0.0.1:3000",
		"http://[::1]:3000":     "http://[::1]:3000",
	} {
		if u, err := ParseURL(in); err != nil || u.String() != want {
			t.Errorf("ParseURL(%q) = %v, %v", in, u, err)
		}
	}
	for _, bad := range []string{
		"", "my.mako.test", "http://my.mako.test", "http://localhost.evil.test", "ftp://localhost",
		"https://user:pw@my.mako.test", "https://my.mako.test/api", "https://my.mako.test?x=1", "https://:443",
	} {
		if u, err := ParseURL(bad); err == nil {
			t.Errorf("ParseURL(%q) accepted as %v", bad, u)
		}
	}
}

func TestCheckTokenNeverRepeatsTheValue(t *testing.T) {
	if err := checkToken(testToken); err != nil {
		t.Errorf("valid token refused: %v", err)
	}
	for _, bad := range []string{"", "hunter2secret", testToken + "a", testToken[:20], testToken + "\n"} {
		err := checkToken(bad)
		if err == nil {
			t.Errorf("%q accepted", bad)
		} else if bad != "" && strings.Contains(err.Error(), bad) {
			t.Errorf("error repeats the value: %v", err)
		}
	}
}

func TestDoSendsTokenAndDecodes(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != `{"a":1}` || r.URL.RawQuery != "q=x+y" {
			t.Errorf("body %q, query %q", body, r.URL.RawQuery)
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	var out struct{ OK bool }
	err := c.Do(t.Context(), Request{Method: "POST", Path: "/api/x", Query: map[string][]string{"q": {"x y"}}, Body: map[string]int{"a": 1}}, &out)
	if err != nil || !out.OK {
		t.Errorf("out %+v, err %v", out, err)
	}
}

func TestRetries(t *testing.T) {
	fail := func(status int, body string, h ...string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			for i := 0; i+1 < len(h); i += 2 {
				w.Header().Set(h[i], h[i+1])
			}
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}
	}
	drop := func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }
	get := Request{Method: "GET", Path: "/api/x"}
	post := Request{Method: "POST", Path: "/api/x"}
	keyed := Request{Method: "POST", Path: "/api/x", IdempotencyKey: "k1"}

	for _, tt := range []struct {
		name  string
		req   Request
		fail  http.HandlerFunc
		calls int32
	}{
		{"read, bad gateway", get, fail(502, "<html>"), 3},
		{"read, dropped connection", get, drop, 3},
		{"write without a key, bad gateway", post, fail(502, ""), 1},
		{"write without a key, dropped connection", post, drop, 1},
		{"write with a key, bad gateway", keyed, fail(502, ""), 3},
		{"write with a key, dropped connection", keyed, drop, 3},
		{"write without a key, rate limited", post, fail(429, "{}", "Retry-After", "2"), 3},
		{"rate limited for too long", get, fail(429, "{}", "Retry-After", "3600"), 1},
		{"server says don't retry", keyed, fail(503, `{"error":"x","retryable":false}`), 1},
		{"plain server error", keyed, fail(500, "{}"), 1},
		{"refused", get, fail(403, "{}"), 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if got := r.Header.Get("Idempotency-Key"); got != tt.req.IdempotencyKey {
					t.Errorf("Idempotency-Key = %q", got)
				}
				tt.fail(w, r)
			})
			c.api.Transport = &http.Transport{DisableKeepAlives: true} // no hidden retries by net/http
			if err := c.Do(t.Context(), tt.req, nil); err == nil {
				t.Error("want an error")
			}
			if calls.Load() != tt.calls {
				t.Errorf("%d calls, want %d", calls.Load(), tt.calls)
			}
		})
	}
}

func TestRateLimitWaitsAsLongAsTheServerAsks(t *testing.T) {
	var calls atomic.Int32
	c, waits := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(429)
		}
	})
	if err := c.Do(t.Context(), Request{Method: "GET", Path: "/api/x"}, nil); err != nil {
		t.Fatal(err)
	}
	if len(*waits) != 1 || (*waits)[0] != 7*time.Second {
		t.Errorf("waits %v", *waits)
	}
}

func TestCancelStopsRetrying(t *testing.T) {
	var calls atomic.Int32
	ctx, cancel := context.WithCancel(t.Context())
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		cancel()
		w.WriteHeader(502)
	})
	err := c.Do(ctx, Request{Method: "GET", Path: "/api/x"}, nil)
	if !errors.Is(err, context.Canceled) || calls.Load() != 1 {
		t.Errorf("err %v after %d calls", err, calls.Load())
	}
}

func TestAPIErrorFields(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(402)
		_, _ = io.WriteString(w, `{"error":"Trial over `+testToken+`","code":"BILLING_REQUIRED","retryable":false,"requestId":"r1"}`)
	})
	err := c.Do(t.Context(), Request{Method: "GET", Path: "/api/x"}, nil)
	var ae *APIError
	if !errors.As(err, &ae) {
		t.Fatalf("err = %v", err)
	}
	if ae.Status != 402 || ae.Code != "BILLING_REQUIRED" || ae.RequestID != "r1" || ae.Retryable == nil || *ae.Retryable {
		t.Errorf("got %+v", ae)
	}
	if strings.Contains(err.Error(), testToken) {
		t.Error("the token leaked into an error")
	}
}

func TestAPICallsNeverFollowRedirects(t *testing.T) {
	var reached atomic.Bool
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			reached.Store(true)
			return
		}
		http.Redirect(w, r, "/login", http.StatusFound)
	})
	if err := c.Do(t.Context(), Request{Method: "POST", Path: "/api/x"}, nil); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Errorf("err = %v", err)
	}
	if reached.Load() {
		t.Error("the redirect was followed")
	}
}

func TestDownloadDropsTokenOnAnotherOrigin(t *testing.T) {
	// Same host, different port: net/http alone would keep the token here.
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("the token was sent to file storage: %q", got)
		}
		_, _ = io.WriteString(w, "bytes")
	}))
	defer storage.Close()
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			t.Error("the token is missing on our own server")
		}
		if r.URL.Path == "/api/media/image/1" {
			http.Redirect(w, r, "/api/files/a.png", http.StatusFound)
			return
		}
		http.Redirect(w, r, storage.URL+"/a.png?signature=s3cret", http.StatusFound)
	})
	resp, err := c.Open(t.Context(), "/api/media/image/1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if b, err := io.ReadAll(resp.Body); err != nil || string(b) != "bytes" {
		t.Errorf("got %q, %v", b, err)
	}
}

func TestDownloadErrorsHideSignedLinks(t *testing.T) {
	for _, target := range []string{"http://files.example.test/a?signature=s3cret", "https://127.0.0.1:1/a?signature=s3cret"} {
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target, http.StatusFound)
		})
		resp, err := c.Open(t.Context(), "/api/media/image/1")
		if err == nil {
			_ = resp.Body.Close()
			t.Fatalf("%s: want an error", target)
		}
		if strings.Contains(err.Error(), "s3cret") {
			t.Errorf("the signed link leaked: %v", err)
		}
	}
}

func TestDownloadReportsRefusal(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(404)
		_, _ = io.WriteString(w, `{"error":"Not found"}`)
	})
	resp, err := c.Open(t.Context(), "/api/media/image/1")
	if err == nil {
		_ = resp.Body.Close()
	}
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 404 {
		t.Errorf("err = %v", err)
	}
}

func TestDownloadTellsTimeoutFromCancel(t *testing.T) {
	open := func(ctx context.Context, wait time.Duration, started func()) error {
		c, _ := newTestClient(t, func(_ http.ResponseWriter, r *http.Request) {
			started()
			<-r.Context().Done()
		})
		c.firstByteWait = wait
		resp, err := c.Open(ctx, "/api/media/image/1")
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}

	err := open(t.Context(), 50*time.Millisecond, func() {})
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		t.Errorf("silent server: err = %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err = open(ctx, time.Minute, cancel)
	if !errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("caller cancelled: err = %v", err)
	}
}
