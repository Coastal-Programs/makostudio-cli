package commands

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/Coastal-Programs/makostudio-cli/internal/common/config"
	"github.com/Coastal-Programs/makostudio-cli/internal/mako"
)

// Exit codes. Scripts and agents rely on them, so a released number never changes.
const (
	ExitError       = 1
	ExitUsage       = 3
	ExitLogin       = 4
	ExitNotFound    = 5
	ExitConflict    = 6
	ExitRateLimited = 7
	ExitUnavailable = 8
	ExitDoctor      = 9
	ExitConfirm     = 10
	ExitAccount     = 11
	ExitJobFailed   = 12
	ExitUnknown     = 13
	ExitInterrupted = 130
)

// Error codes that are more exact than the one for their exit code.
const (
	codeBilling = "BILLING_REQUIRED"
	codeRights  = "RIGHTS_REQUIRED"
	CodeSave    = "SAVE_FAILED"
	codeNoKey   = "NO_API_KEY"
	codeUnknown = "OUTCOME_UNKNOWN"
	codeRunning = "STILL_RUNNING"
)

// exitCodes are the codes of errors that don't have a more exact one.
var exitCodes = map[int]string{
	ExitUsage:       "USAGE",
	ExitLogin:       "LOGIN_REQUIRED",
	ExitNotFound:    "NOT_FOUND",
	ExitConflict:    "CONFLICT",
	ExitRateLimited: "RATE_LIMITED",
	ExitUnavailable: "UNAVAILABLE",
	ExitDoctor:      "CHECKS_FAILED",
	ExitConfirm:     "CONFIRMATION_REQUIRED",
	ExitAccount:     "ACCOUNT_PROBLEM",
	ExitJobFailed:   "JOB_FAILED",
	ExitUnknown:     codeUnknown,
}

// accountCodes need a person to fix billing, storage or a connected account.
var accountCodes = []string{codeBilling, "STORAGE_LIMIT", codeNoKey, "INVALID_API_KEY", "INSUFFICIENT_CREDITS", "FORBIDDEN"}

// exitError decides the exit code of err, whatever it wraps.
type exitError struct {
	exit int
	code string // empty for the one in exitCodes
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }

func withExit(exit int, code string, err error) error {
	if err == nil {
		return nil
	}
	return &exitError{exit, code, err}
}

func failf(exit int, format string, args ...any) error {
	return &exitError{exit: exit, err: fmt.Errorf(format, args...)}
}

// Usage marks a mistake in the command line itself.
func Usage(err error) error { return withExit(ExitUsage, "", err) }

func usagef(format string, args ...any) error { return failf(ExitUsage, format, args...) }

// refused reports whether the server turned a request down, so nothing was started.
func refused(err error) bool {
	var known *exitError
	if errors.As(err, &known) && known.exit == ExitUnknown {
		return false
	}
	var ae *mako.APIError
	// Full storage is checked before anything starts, unlike the other 5xx answers.
	return errors.As(err, &ae) && (ae.Status < http.StatusInternalServerError || ae.Status == http.StatusInsufficientStorage)
}

// lostAnswer is for a request that may have worked, and may cost money or save
// something twice if it is repeated. Only a clear refusal keeps its own exit code.
func lostAnswer(err error) error {
	var input *mako.InputError
	if err == nil || refused(err) || errors.As(err, &input) {
		return err
	}
	return withExit(ExitUnknown, "", err)
}

// ExitCode is the number mako exits with for err.
func ExitCode(err error) int {
	var known *exitError
	var input *mako.InputError
	var lost *mako.NetworkError
	var ae *mako.APIError
	switch {
	case err == nil:
		return 0
	case errors.Is(err, context.Canceled):
		return ExitInterrupted
	case errors.As(err, &known):
		return known.exit
	case errors.Is(err, config.ErrNotLoggedIn):
		return ExitLogin
	case errors.Is(err, config.ErrBadPath):
		return ExitUsage
	case errors.As(err, &input):
		return ExitUsage
	case errors.As(err, &lost):
		return ExitUnavailable
	case errors.As(err, &ae):
		return apiExit(ae)
	}
	return ExitError
}

func apiExit(e *mako.APIError) int {
	switch {
	case e.NeedsLogin():
		return ExitLogin
	case e.Code == codeUnknown:
		return ExitUnknown
	case e.Code == "FACE_CONSENT_REQUIRED":
		return ExitConfirm
	case slices.Contains(accountCodes, e.Code):
		return ExitAccount
	case e.Status == 0: // why a job failed, not an answer to a request
		return ExitJobFailed
	case e.Status >= 500 && e.Status != http.StatusInsufficientStorage:
		return ExitUnavailable
	}
	switch e.Status {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return ExitUsage
	case http.StatusPaymentRequired, http.StatusInsufficientStorage:
		return ExitAccount
	case http.StatusNotFound, http.StatusGone:
		return ExitNotFound
	case http.StatusConflict:
		return ExitConflict
	case http.StatusTooManyRequests:
		return ExitRateLimited
	}
	return ExitError
}

// ErrorCode is the code of err in the JSON, or "" when there is nothing to act on.
func ErrorCode(err error) string {
	var known *exitError
	var ae *mako.APIError
	switch {
	case errors.As(err, &known) && known.code != "":
		return known.code
	case known == nil && errors.As(err, &ae) && ae.Code != "":
		return ae.Code
	}
	return exitCodes[ExitCode(err)]
}
