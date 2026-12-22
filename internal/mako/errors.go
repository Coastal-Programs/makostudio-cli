package mako

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	maxErrorBody    = 64 << 10
	maxErrorMessage = 500
)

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

func (e *APIError) hint() string {
	switch {
	case e.Status == http.StatusUnauthorized:
		return "Create a new token in Settings, CLI access"
	case e.Code == "TOKEN_SCOPE":
		return "Create a token with the permission this needs in Settings, CLI access"
	case e.Status == http.StatusTooManyRequests && e.RetryAfter > 0:
		return fmt.Sprintf("Try again in %s", e.RetryAfter.Round(time.Second))
	}
	return ""
}

// NetworkError means no usable answer came back, so the outcome is unknown.
type NetworkError struct{ Err error }

func (e *NetworkError) Error() string { return "can't reach Mako Studio: " + e.Err.Error() }
func (e *NetworkError) Unwrap() error { return e.Err }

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
	}
	if json.Unmarshal(raw, &body) != nil {
		return e // an HTML page from a proxy, for example: the status says enough
	}
	e.Message = Redact(body.Error)
	if r := []rune(e.Message); len(r) > maxErrorMessage {
		e.Message = string(r[:maxErrorMessage]) + "…"
	}
	e.Code, e.Retryable, e.RequestID = body.Code, body.Retryable, body.RequestID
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
