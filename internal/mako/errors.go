package mako

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	maxErrorBody    = 64 << 10
	maxErrorMessage = 500
	maxBodyWait     = 24 * 60 * 60 // seconds
)

var oauthCode = regexp.MustCompile(`^[a-z]+(_[a-z]+)+$`)

// APIError is a refusal or failure reported by Mako Studio.
type APIError struct {
	Status     int
	Message    string
	Code       string
	Retryable  *bool // nil when the server didn't say
	RequestID  string
	RetryAfter time.Duration // zero when the server didn't say
}

func (e *APIError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = fmt.Sprintf("Mako Studio returned HTTP %d", e.Status)
	}
	if hint := e.hint(); hint != "" {
		msg = strings.TrimRight(msg, ".") + ". " + hint
	}
	return msg
}

// NeedsLogin reports whether logging in again would help. A 401 can also be about a
// missing key for another service, such as NO_API_KEY.
func (e *APIError) NeedsLogin() bool {
	return e.Code == "TOKEN_SCOPE" || e.Status == http.StatusUnauthorized && (e.Code == "" || e.Code == "TOKEN_INVALID")
}

func (e *APIError) hint() string {
	if e.Status == http.StatusTooManyRequests && e.RetryAfter > 0 {
		return fmt.Sprintf("Try again in %s", e.RetryAfter.Round(time.Second))
	}
	return ""
}

// NetworkError means no usable answer came back, so the outcome is unknown.
type NetworkError struct{ Err error }

func (e *NetworkError) Error() string { return "can't reach Mako Studio: " + e.Err.Error() }
func (e *NetworkError) Unwrap() error { return e.Err }

// InputError is a mistake in what the user gave, found before it was sent.
type InputError struct{ Err error }

func (e *InputError) Error() string { return e.Err.Error() }
func (e *InputError) Unwrap() error { return e.Err }

func inputErrorf(format string, args ...any) error {
	return &InputError{fmt.Errorf(format, args...)}
}

// networkError drops the URL that net/http adds: a redirected one can carry a signature.
func networkError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return &NetworkError{Err: err}
}

func readAPIError(resp *http.Response, now time.Time) *APIError {
	e := &APIError{Status: resp.StatusCode, RetryAfter: retryAfter(resp.Header.Get("Retry-After"), now)}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	if err != nil {
		return e
	}
	var body struct {
		Error     string `json:"error"`
		Code      string `json:"code"`
		Retryable *bool  `json:"retryable"`
		RequestID string `json:"requestId"`

		// Login answers are OAuth errors: a code in error, and maybe words here.
		Description string `json:"error_description"`

		// Some answers have the wait here instead of in the header.
		RetryAfter   float64 `json:"retryAfter"` // seconds
		RetryAfterMs float64 `json:"retryAfterMs"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return e // an HTML page from a proxy, for example: the status says enough
	}
	if body.Code == "" && oauthCode.MatchString(body.Error) {
		body.Code = body.Error
		if body.Description != "" {
			body.Error = body.Description
		}
	}
	e.Message = Redact(body.Error)
	if r := []rune(e.Message); len(r) > maxErrorMessage {
		e.Message = string(r[:maxErrorMessage]) + "…"
	}
	e.Code, e.Retryable, e.RequestID = body.Code, body.Retryable, body.RequestID
	if e.RetryAfter == 0 {
		secs := max(body.RetryAfter, body.RetryAfterMs/1000, 0)
		e.RetryAfter = time.Duration(min(secs, maxBodyWait) * float64(time.Second))
	}
	return e
}

func retryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if secs, err := strconv.Atoi(v); err == nil {
		return time.Duration(max(secs, 0)) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(t.Sub(now), 0)
	}
	return 0
}
