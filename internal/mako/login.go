package mako

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"time"
)

// The login follows RFC 8628, the OAuth device flow.
const (
	loginPath        = "/api/cli/login"
	loginClientID    = "mako-cli"
	deviceGrant      = "urn:ietf:params:oauth:grant-type:device_code"
	maxLoginWait     = 15 * time.Minute
	maxServerSeconds = 3600
	loginPollTimeout = 15 * time.Second
	defaultInterval  = 5 * time.Second
	slowDownStep     = 5 * time.Second
	maxPollBackoff   = 30 * time.Second
)

var (
	loginCode = regexp.MustCompile(`^[A-Z0-9]{4}-[A-Z0-9]{4}$`)

	// errNoBrowserLogin means the server is older than browser login.
	errNoBrowserLogin = errors.New("this Mako Studio doesn't support logging in from the command line yet")
	errLoginExpired   = errors.New("the login ran out of time or was already used. Run it again")
	errLoginAnswer    = errors.New("the server's login answer isn't what this version of mako expects")
)

// BrowserLogin is a login waiting for someone to approve it in the browser.
type BrowserLogin struct {
	Code string // shown in the terminal and on the page, so people can compare them
	URL  string

	c        *Client
	secret   string // swapped for the token once approved, so never shown
	interval time.Duration
	deadline time.Time
}

// StartLogin asks the server at address for a login. device names this computer on
// the approve page and in Settings.
func StartLogin(ctx context.Context, address, version, device string) (*BrowserLogin, error) {
	base, err := ParseURL(address)
	if err != nil {
		return nil, err
	}
	c := newClient(base, "", version)
	var out struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
		ExpiresIn  int    `json:"expires_in"` // seconds
		Interval   int    `json:"interval"`   // seconds
	}
	err = c.Do(ctx, Request{
		Method: http.MethodPost, Path: loginPath + "/device",
		Form: url.Values{"client_id": {loginClientID}, "device_name": {device}},
	}, &out)
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
		return nil, errNoBrowserLogin
	}
	if err != nil {
		return nil, err
	}
	if out.DeviceCode == "" || out.ExpiresIn <= 0 || !loginCode.MatchString(out.UserCode) {
		return nil, errLoginAnswer
	}
	interval := defaultInterval
	if out.Interval > 0 {
		interval = seconds(out.Interval)
	}
	return &BrowserLogin{
		Code: out.UserCode,
		// Built here, so a server can't choose what gets opened.
		URL: base.String() + "/connect/" + out.UserCode,
		c:   c, secret: out.DeviceCode, interval: interval,
		deadline: time.Now().Add(min(seconds(out.ExpiresIn), maxLoginWait)),
	}, nil
}

func seconds(n int) time.Duration { return time.Duration(min(n, maxServerSeconds)) * time.Second }

// Wait returns the new token once the login is approved. It waits with sleep.
func (l *BrowserLogin) Wait(ctx context.Context, sleep func(context.Context, time.Duration) error) (string, error) {
	for wait := l.interval; time.Until(l.deadline) > wait; {
		if err := sleep(ctx, wait); err != nil {
			return "", err
		}
		token, err := l.collect(ctx)
		if err == nil {
			return token, checkToken(token)
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		var ae *APIError
		if errors.As(err, &ae) {
			switch ae.Code {
			case "authorization_pending":
				wait = l.interval
				continue
			case "slow_down":
				l.interval += slowDownStep
				wait = l.interval
				continue
			case "access_denied":
				return "", errors.New("the login was cancelled in the browser")
			case "expired_token":
				return "", errLoginExpired
			}
		}
		if !passing(err) {
			return "", err
		}
		wait = max(l.interval, min(wait*2, maxPollBackoff))
	}
	return "", errLoginExpired
}

func (l *BrowserLogin) collect(ctx context.Context) (string, error) {
	var out struct {
		AccessToken string `json:"access_token"`
	}
	err := l.c.Do(ctx, Request{
		Method: http.MethodPost, Path: loginPath + "/token", Timeout: loginPollTimeout,
		Form: url.Values{"grant_type": {deviceGrant}, "device_code": {l.secret}, "client_id": {loginClientID}},
	}, &out)
	if err == nil && out.AccessToken == "" {
		err = errLoginAnswer
	}
	return out.AccessToken, err
}

// passing reports whether asking again later could work.
func passing(err error) bool {
	var ne *NetworkError
	var ae *APIError
	return errors.As(err, &ne) || errors.As(err, &ae) && (ae.Status >= 500 || ae.Status == http.StatusTooManyRequests)
}
