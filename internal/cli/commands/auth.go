package commands

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jakeschepis/makostudio-cli/internal/common/config"
	"github.com/jakeschepis/makostudio-cli/internal/mako"
	"github.com/spf13/cobra"
)

// NewAuthCmd groups the login commands.
func NewAuthCmd(a *App) *cobra.Command {
	return newGroup("auth", "Log in and choose a workspace",
		newLoginCmd(a), newLogoutCmd(a), newStatusCmd(a), newUseCmd(a))
}

type loginResult struct {
	Workspace   string     `json:"workspace"`
	WorkspaceID string     `json:"workspaceId"`
	User        string     `json:"user"`
	Role        string     `json:"role"`
	Scopes      []string   `json:"scopes"`
	ExpiresAt   *time.Time `json:"expiresAt"`
	URL         string     `json:"url"`
}

func describeLogin(me *mako.Me, address string) loginResult {
	return loginResult{
		Workspace: me.Workspace.Name, WorkspaceID: me.Workspace.ID, User: me.User.Email,
		Role: me.Role, Scopes: me.Token.Scopes, ExpiresAt: me.Token.ExpiresAt, URL: address,
	}
}

func newLoginCmd(a *App) *cobra.Command {
	var address string
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Save an access token",
		Long: `Save an access token for one workspace.

Create the token in Mako Studio under Settings, CLI access, then paste it when asked.
Scripts can pipe it in instead: mako auth login < token.txt`,
		// The default message repeats the argument, which may be a token.
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return errors.New("don't put the token in the command, because it stays in your shell history. Run mako auth login and paste it when asked")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if a.Workspace != "" {
				return errors.New("the token decides the workspace. Leave out --workspace")
			}
			if address == "" {
				address = os.Getenv("MAKO_API_URL")
			}
			if address == "" {
				address = a.DefaultURL
			}
			return a.login(cmd.Context(), address)
		},
	}
	cmd.Flags().StringVar(&address, "url", "", "Mako Studio address (default "+a.DefaultURL+")")
	return cmd
}

func (a *App) login(ctx context.Context, address string) error {
	u, err := mako.ParseURL(address)
	if err != nil {
		return err
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	token, err := a.readToken(ctx, u.String())
	if err != nil {
		return err
	}
	c, err := mako.New(u.String(), token, a.Version)
	if err != nil {
		return err
	}
	me, err := c.Me(ctx)
	if err != nil {
		return pastedTokenError{err}
	}
	ws := config.Workspace{ID: me.Workspace.ID, Name: me.Workspace.Name, URL: u.String(), TokenName: me.Token.Name}
	if err := a.Secrets.Set(ws.Key(), token); err != nil {
		return err
	}
	cfg.Put(ws)
	if err := cfg.Save(); err != nil {
		return err
	}
	if os.Getenv(envToken) != "" {
		a.notef("Note: MAKO_TOKEN is set, so commands will use it instead of this login.")
	}
	return a.print(describeLogin(me, u.String()))
}

func (a *App) readToken(ctx context.Context, address string) (string, error) {
	if a.ReadHidden != nil {
		_, _ = fmt.Fprintf(a.Err, "Paste your access token for %s: ", address)
		token, err := a.ReadHidden(ctx)
		a.notef("")
		return strings.TrimSpace(token), err
	}
	type result struct {
		line string
		err  error
	}
	// A pipe read can't be interrupted, so wait for it or ctx, whichever ends first.
	done := make(chan result, 1)
	go func() {
		line, err := bufio.NewReader(io.LimitReader(a.In, 4096)).ReadString('\n')
		done <- result{line, err}
	}()
	select {
	case r := <-done:
		if r.err != nil && !errors.Is(r.err, io.EOF) {
			return "", fmt.Errorf("reading the token: %w", r.err)
		}
		return strings.TrimSpace(r.line), nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func newLogoutCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Revoke the saved token and forget it",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return a.logout(cmd.Context()) },
	}
}

// logout only touches saved logins. A MAKO_TOKEN belongs to whoever set it.
func (a *App) logout(ctx context.Context) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	ws, err := cfg.Find(a.Workspace)
	if err != nil {
		return err
	}
	revokeErr := a.revoke(ctx, ws)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := a.Secrets.Delete(ws.Key()); err != nil {
		return err
	}
	cfg.Remove(ws.Key())
	if err := cfg.Save(); err != nil {
		return err
	}
	if revokeErr != nil {
		a.notef("Warning: the token was removed from this computer but may still work: %s. Revoke it in Settings, CLI access.", mako.Redact(revokeErr.Error()))
	}
	if os.Getenv(envToken) != "" {
		a.notef("Note: MAKO_TOKEN is still set, so commands will keep using it.")
	}
	return a.print(struct {
		Workspace string `json:"workspace"`
		Revoked   bool   `json:"revoked"`
	}{ws.Name, revokeErr == nil})
}

func (a *App) revoke(ctx context.Context, ws config.Workspace) error {
	token, err := a.savedToken(ws)
	if err != nil {
		return err
	}
	c, err := mako.New(ws.URL, token, a.Version)
	if err != nil {
		return err
	}
	err = c.RevokeToken(ctx)
	var ae *mako.APIError
	if errors.As(err, &ae) && ae.Status == http.StatusUnauthorized {
		return nil // already revoked or expired
	}
	return err
}

func newStatusCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show who you are logged in as",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			l, err := a.currentLogin()
			if err != nil {
				return err
			}
			c, err := a.client(l)
			if err != nil {
				return err
			}
			me, err := c.Me(cmd.Context())
			if err != nil {
				return err
			}
			// MAKO_TOKEN works on its own, so a damaged settings file only matters without it.
			saved := []string{}
			if cfg, err := loadConfig(); err == nil {
				for _, w := range cfg.Workspaces {
					saved = append(saved, w.Name)
				}
			}
			return a.print(struct {
				loginResult
				TokenFrom string   `json:"tokenFrom"`
				Saved     []string `json:"savedWorkspaces"`
			}{describeLogin(me, l.url), l.source, saved})
		},
	}
}

func newUseCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "use <workspace>",
		Short: "Switch to another saved workspace, by name or ID",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if a.Workspace != "" {
				return errors.New("name the workspace once, without --workspace: mako auth use <workspace>")
			}
			if strings.TrimSpace(args[0]) == "" {
				return errors.New("give a workspace name or ID")
			}
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			ws, err := cfg.Find(args[0])
			if err != nil {
				return err
			}
			cfg.Current = ws.Key()
			if err := cfg.Save(); err != nil {
				return err
			}
			if os.Getenv(envToken) != "" {
				a.notef("Note: MAKO_TOKEN is set, so commands will use it instead.")
			}
			return a.print(ws)
		},
	}
}
