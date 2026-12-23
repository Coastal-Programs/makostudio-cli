package commands

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Coastal-Programs/makostudio-cli/internal/mako"
	"github.com/spf13/cobra"
)

const expiryWarning = 7 * 24 * time.Hour

const (
	statusOK   = "ok"
	statusWarn = "warn"
	statusFail = "fail"
)

type check struct {
	Check   string `json:"check"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

// NewDoctorCmd checks that everything needed to make media is in place.
func NewDoctorCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check the login, billing, connected services and agent skill",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			checks, err := a.diagnose(cmd.Context())
			if err != nil {
				return err
			}
			checks = append(checks, skillCheck()...)
			if err := a.print(checks); err != nil {
				return err
			}
			failed := 0
			for _, c := range checks {
				if c.Status == statusFail {
					failed++
				}
			}
			if failed > 0 {
				return failf(ExitDoctor, "checks failed: %d", failed)
			}
			return nil
		},
	}
}

func (a *App) diagnose(ctx context.Context) ([]check, error) {
	l, err := a.currentLogin()
	if err != nil {
		return []check{{"login", statusFail, mako.Redact(err.Error())}}, nil
	}
	checks := []check{{"login", statusOK, "Token from " + l.source}}
	c, err := a.client(l)
	if err != nil {
		return append(checks, check{"token", statusFail, mako.Redact(err.Error())}), nil
	}
	me, err := c.Me(ctx)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		name := "connection"
		var ae *mako.APIError
		if errors.As(err, &ae) && (ae.Status == 401 || ae.Status == 403) {
			checks = append(checks, check{"connection", statusOK, l.url})
			name = "token"
		}
		return append(checks, check{name, statusFail, ErrorMessage(err)}), nil
	}
	checks = append(checks,
		check{"connection", statusOK, l.url},
		tokenCheck(me, time.Now()),
		scopeCheck(me),
	)
	billing := check{"billing", statusOK, me.Access.Message}
	if !me.Access.CanCreate {
		billing.Status = statusFail
	}
	return append(checks, billing,
		connection("fal", me.Connections.Fal, statusFail, "needed to make images, video and audio"),
		connection("anthropic", me.Connections.Anthropic, statusWarn, "only needed for writing help"),
		connection("chatgpt", me.Connections.ChatGPT, statusWarn, "optional"),
	), nil
}

func tokenCheck(me *mako.Me, now time.Time) check {
	c := check{"token", statusOK, fmt.Sprintf("%s in %s", me.User.Email, me.Workspace.Name)}
	if exp := me.Token.ExpiresAt; exp != nil {
		c.Message += ", expires " + exp.Local().Format("2 Jan 2006")
		if exp.Sub(now) < expiryWarning {
			c.Status = statusWarn
			c.Message += ". Log in again soon. " + logInAgain()
		}
	}
	return c
}

func scopeCheck(me *mako.Me) check {
	var missing []string
	for _, s := range []string{"read", "write", "create"} {
		if !slices.Contains(me.Token.Scopes, s) {
			missing = append(missing, s)
		}
	}
	if len(missing) > 0 {
		return check{"permissions", statusWarn, fmt.Sprintf("This login can't: %v. %s", missing, logInAgain())}
	}
	return check{"permissions", statusOK, "read, write, create"}
}

func connection(name string, connected bool, otherwise, why string) check {
	if connected {
		return check{name, statusOK, "Connected"}
	}
	return check{name, otherwise, "Not connected in Settings; " + why}
}
