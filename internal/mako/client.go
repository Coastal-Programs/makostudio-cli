// Package mako is a client for the Mako Studio API.
package mako

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// APIVersion is the API this client was built for.
const APIVersion = 1

const (
	maxAttempts    = 3
	maxRetryWait   = 60 * time.Second
	maxRedirects   = 5
	maxResponse    = 32 << 20
	defaultTimeout = 60 * time.Second
)

// Client calls one Mako Studio server with one access token.
type Client struct {
	base      *url.URL
	token     string
	userAgent string
	api       *http.Client
	files     *http.Client

	// Swapped out by tests.
	backoff       []time.Duration
	sleep         func(context.Context, time.Duration) error
	firstByteWait time.Duration
}

// ParseURL checks a server address and returns it as scheme://host. The token is
// sent there, so it must be https, or http on this machine.
func ParseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return nil, inputErrorf("%q isn't a web address. Use one like https://my.makostudio.app", Redact(raw))
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return nil, inputErrorf("use only the start of the web address, like https://my.makostudio.app")
	}
	if !secure(u) {
		return nil, inputErrorf("the web address must start with https:// (http:// only works for localhost)")
	}
	return &url.URL{Scheme: strings.ToLower(u.Scheme), Host: strings.ToLower(u.Host)}, nil
}

func secure(u *url.URL) bool {
	switch strings.ToLower(u.Scheme) {
	case "https":
		return true
	case "http":
		host := strings.ToLower(u.Hostname())
		ip := net.ParseIP(host)
		return host == "localhost" || ip != nil && ip.IsLoopback()
	}
	return false
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

// New returns a client for the server at address.
func New(address, token, version string) (*Client, error) {
	base, err := ParseURL(address)
	if err != nil {
		return nil, err
	}
	if err := checkToken(token); err != nil {
		return nil, err
	}
	return newClient(base, token, version), nil
}

// newClient takes an empty token for the calls that come before a login.
func newClient(base *url.URL, token, version string) *Client {
	c := &Client{
		base:          base,
		token:         token,
		userAgent:     "mako-cli/" + version,
		backoff:       []time.Duration{500 * time.Millisecond, time.Second},
		sleep:         Sleep,
		firstByteWait: defaultTimeout,
	}
	// An API call never needs a redirect, and following one could turn a POST into a GET.
	c.api = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	c.files = &http.Client{CheckRedirect: c.checkFileRedirect}
	return c
}

// checkFileRedirect lets a download move to file storage without taking the token
// along. net/http only drops it across unrelated domains, so subdomains and other
// ports are handled here.
func (c *Client) checkFileRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return errors.New("too many redirects")
	}
	if !secure(req.URL) {
		return errors.New("the download was redirected to an address that isn't secure")
	}
	if !sameOrigin(req.URL, c.base) {
		req.Header.Del("Authorization")
		req.Header.Del("Referer")
	}
	return nil
}

// Request is one API call.
type Request struct {
	Method string
	Path   string // starts with /api/; escape any IDs in it
	Query  url.Values
	Body   any        // sent as JSON when not nil
	Form   url.Values // sent as a form instead of Body when not nil
	// IdempotencyKey makes a write safe to retry. Without one, a write is sent once
	// unless the server refused it with 429.
	IdempotencyKey string
	Timeout        time.Duration // per attempt; zero means one minute
}

// Do sends r and decodes the JSON answer into out, which may be nil.
func (c *Client) Do(ctx context.Context, r Request, out any) error {
	var payload []byte
	if r.Form != nil {
		payload = []byte(r.Form.Encode())
	} else if r.Body != nil {
		var err error
		if payload, err = json.Marshal(r.Body); err != nil {
			return fmt.Errorf("encoding the request: %w", err)
		}
	}
	for attempt := 1; ; attempt++ {
		err := c.attempt(ctx, r, payload, out)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		wait, ok := c.retryWait(r, err, attempt)
		if !ok {
			return err
		}
		if err := c.sleep(ctx, wait); err != nil {
			return err
		}
	}
}

func (c *Client) retryWait(r Request, err error, attempt int) (time.Duration, bool) {
	if attempt >= maxAttempts {
		return 0, false
	}
	backoff := c.backoff[min(attempt, len(c.backoff))-1]
	safe := r.Method == http.MethodGet || r.IdempotencyKey != ""

	var ne *NetworkError
	if errors.As(err, &ne) {
		return backoff, safe
	}
	var ae *APIError
	if !errors.As(err, &ae) || ae.Retryable != nil && !*ae.Retryable {
		return 0, false
	}
	wait := max(ae.RetryAfter, backoff)
	switch ae.Status {
	case http.StatusTooManyRequests:
		return wait, wait <= maxRetryWait
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return wait, safe && wait <= maxRetryWait
	}
	return 0, false
}

func (c *Client) newRequest(ctx context.Context, r Request, payload []byte) (*http.Request, error) {
	target := c.base.String() + r.Path
	if len(r.Query) > 0 {
		target += "?" + r.Query.Encode()
	}
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, target, body)
	if err != nil {
		return nil, errors.New("building the request failed")
	}
	if !sameOrigin(req.URL, c.base) {
		return nil, errors.New("refusing to send the token to another address")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	req.Header.Set("User-Agent", c.userAgent)
	if r.Form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if r.IdempotencyKey != "" {
		req.Header.Set("Idempotency-Key", r.IdempotencyKey)
	}
	return req, nil
}

func (c *Client) attempt(ctx context.Context, r Request, payload []byte, out any) error {
	timeout := r.Timeout
	if timeout == 0 {
		timeout = defaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := c.newRequest(ctx, r, payload)
	if err != nil {
		return err
	}
	return c.send(req, out)
}

func (c *Client) send(req *http.Request, out any) error {
	req.Header.Set("Accept", "application/json")
	resp, err := c.api.Do(req)
	if err != nil {
		return networkError(err)
	}
	defer func() { _ = resp.Body.Close() }()

	switch {
	case resp.StatusCode >= 400:
		return readAPIError(resp, time.Now())
	case resp.StatusCode >= 300:
		return errors.New("the server sent a redirect instead of an answer. Check the web address")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return networkError(err)
	}
	if len(raw) > maxResponse {
		return errors.New("the answer from Mako Studio is too large")
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("the server's answer isn't what this version of mako expects: %w", err)
	}
	return nil
}

// Open starts a download from an /api/ path. The caller closes the body. Only the
// wait for the first byte is limited, so large files can take as long as they need.
func (c *Client) Open(ctx context.Context, path string) (*http.Response, error) {
	reqCtx, cancel := context.WithCancel(ctx)
	req, err := c.newRequest(reqCtx, Request{Method: http.MethodGet, Path: path}, nil)
	if err != nil {
		cancel()
		return nil, err
	}
	timer := time.AfterFunc(c.firstByteWait, cancel)
	resp, err := c.files.Do(req)
	if err != nil {
		timedOut := !timer.Stop()
		cancel()
		// The timer cancels too, and a cancel would read as the user pressing Ctrl-C.
		if timedOut && ctx.Err() == nil {
			return nil, &NetworkError{Err: context.DeadlineExceeded}
		}
		return nil, networkError(err)
	}
	if !timer.Stop() {
		cancel()
		_ = resp.Body.Close()
		return nil, &NetworkError{Err: context.DeadlineExceeded}
	}
	if resp.StatusCode != http.StatusOK {
		defer cancel()
		defer func() { _ = resp.Body.Close() }()
		return nil, readAPIError(resp, time.Now())
	}
	resp.Body = &cancelOnClose{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelOnClose) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}

// Sleep waits for d, or until ctx ends.
func Sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
