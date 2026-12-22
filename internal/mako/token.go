package mako

import (
	"errors"
	"regexp"
)

var (
	tokenShape = regexp.MustCompile(`^mako_[A-Za-z0-9_-]{43}$`)
	tokenText  = regexp.MustCompile(`mako_[A-Za-z0-9_-]{16,}`)
)

// CheckToken catches paste mistakes before anything is sent. The error never
// repeats the value.
func CheckToken(token string) error {
	if !tokenShape.MatchString(token) {
		return errors.New("that isn't a Mako access token. It starts with mako_ and is 48 characters long")
	}
	return nil
}

// Redact hides anything that looks like an access token.
func Redact(s string) string { return tokenText.ReplaceAllString(s, "mako_[hidden]") }
