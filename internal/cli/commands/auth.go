package commands

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Coastal-Programs/makostudio-cli/internal/common/config"
	"github.com/Coastal-Programs/makostudio-cli/internal/mako"
	"github.com/spf13/cobra"
)

// NewAuthCmd groups the login commands.
func NewAuthCmd(a *App) *cobra.Command {
	return newGroup("auth", "Log in and choose a workspace",
		newLoginCmd(a), newLogoutCmd(a), newStatusCmd(a), newUseCmd(a))
}

const (
	maxDeviceName = 60 // the server's limit
	queueCheck    = 15 * time.Second
	discardWait   = 10 * time.Second
)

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
		Short: "Log in with your browser",
		Long: `Log in with your browser. Check that the page shows the same code as your terminal,
choose a workspace and approve it. You can open the link on another device.

Logging in to the same workspace again replaces the login saved here.`,
		// The default message repeats the argument, which may be a secret.
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usagef("this takes no arguments. Run: mako auth login")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if a.Workspace != "" {
				return usagef("logging in decides the workspace. Leave out --workspace")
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
	if err = sandboxed(); err != nil {
		return err
	}
	// Nothing is stored under "check". Reading it finds a missing keychain before anyone approves a login.
	if _, err = a.Secrets.Get("check"); err != nil && !errors.Is(err, config.ErrSecretNotFound) {
		return err
	}
	token, err := a.browserToken(ctx, u.String())
	if err != nil {
		return err
	}
	c, err := mako.New(u.String(), token, a.Version)
	if err != nil {
		return err
	}
	me, err := c.Me(ctx)
	if err != nil {
		discardNewToken(ctx, c)
		return newTokenError{err}
	}
	ws := config.Workspace{ID: me.Workspace.ID, Name: me.Workspace.Name, URL: u.String(), TokenName: me.Token.Name}
	replaced, _ := a.Secrets.Get(ws.Key()) // most logins replace nothing
	if err := a.Secrets.Set(ws.Key(), token); err != nil {
		discardNewToken(ctx, c)
		return err
	}
	cfg.Put(ws)
	if err := cfg.Save(); err != nil {
		// The older login was not revoked yet, so putting it back keeps it working.
		if replaced != "" {
			_ = a.Secrets.Set(ws.Key(), replaced)
		} else {
			_ = a.Secrets.Delete(ws.Key())
		}
		discardNewToken(ctx, c)
		return err
	}
	if replaced != "" && replaced != token {
		a.disconnectReplaced(ctx, ws.URL, replaced)
	}
	if tokenFromEnv() != "" {
		a.notef("Note: MAKO_TOKEN is set, so commands will use it instead of this login.")
	}
	if len(installedSkills()) == 0 {
		a.notef("Using Claude Code? Teach it to use mako: mako skill install")
	}
	return a.print(describeLogin(me, u.String()))
}

// discardNewToken ends a token that a failed login can't keep, even after Ctrl-C.
func discardNewToken(ctx context.Context, c *mako.Client) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), discardWait)
	defer cancel()
	_ = c.RevokeToken(ctx) // best effort: the login's own error matters more
}

// disconnectReplaced leaves the old login working while jobs are queued, because
// the server checks the token that sent a job again when its turn comes. It asks with
// the old login, which may be another person's: people only see their own jobs.
func (a *App) disconnectReplaced(ctx context.Context, address, replaced string) {
	queued := false
	c, err := mako.New(address, replaced, a.Version)
	if err == nil {
		queued, err = hasQueuedJobs(ctx, c)
	}
	var ae *mako.APIError
	if errors.As(err, &ae) && ae.Status == http.StatusUnauthorized {
		return // already revoked or expired
	}
	if err != nil {
		a.notef("Note: couldn't check for queued jobs, so the login this replaced was left connected: %s. Once your jobs finish, you can disconnect it in Settings, CLI access.", mako.Redact(err.Error()))
		return
	}
	if queued {
		a.notef("Note: jobs are still queued under the old login, so it was left connected. Once they finish, you can disconnect it in Settings, CLI access.")
		return
	}
	if err := a.revoke(ctx, address, replaced); err != nil {
		a.notef("Warning: you're logged in, but the login this replaced may still work: %s. Disconnect it in Settings, CLI access.", mako.Redact(err.Error()))
	}
}

// hasQueuedJobs reads one page. Jobs start oldest first, so queued ones are the newest.
func hasQueuedJobs(ctx context.Context, c *mako.Client) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, queueCheck)
	defer cancel()
	page, err := c.Jobs(ctx, url.Values{"limit": {"100"}})
	if err != nil {
		return false, err
	}
	for _, job := range page.Data {
		if job.V.Status == mako.JobQueued {
			return true, nil
		}
	}
	return false, nil
}

func deviceName() string {
	host, _ := os.Hostname()
	name := []rune(strings.TrimSuffix(host, ".local")) // macOS adds it
	if len(name) == 0 {
		return "My computer"
	}
	return string(name[:min(len(name), maxDeviceName)])
}

func (a *App) browserToken(ctx context.Context, address string) (string, error) {
	l, err := mako.StartLogin(ctx, address, a.Version, deviceName())
	if err != nil {
		return "", err
	}
	if a.OpenBrowser != nil && a.OpenBrowser(ctx, l.URL) == nil {
		a.notef("Opening your browser. If it doesn't open, go to:")
	} else {
		a.notef("Open this page in your browser:")
	}
	a.notef("  %s\n\nCheck that the page shows this code, then approve it: %s\nWaiting...", l.URL, l.Code)
	token, err := l.Wait(ctx, a.Sleep)
	if ExitCode(err) == ExitError { // refused, out of time or no use, so it takes another login
		err = withExit(ExitLogin, "", err)
	}
	return token, err
}

func newLogoutCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Disconnect this computer from a workspace",
		Long: `Disconnect this computer from a workspace.

Jobs sent with this login that are still queued will fail. Running jobs aren't affected.
To let queued jobs finish, wait for them before you log out: mako jobs list`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return a.logout(cmd.Context()) },
	}
}

// logout only touches saved logins. A MAKO_TOKEN belongs to whoever set it.
func (a *App) logout(ctx context.Context) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	ws, err := findWorkspace(cfg, a.Workspace)
	if err != nil {
		return err
	}
	token, revokeErr := a.savedToken(ws)
	if blocked := sandboxed(); blocked != nil && revokeErr != nil {
		return revokeErr // forgetting it here would leave a login that still works
	}
	if revokeErr == nil {
		queued := false
		if c, err := mako.New(ws.URL, token, a.Version); err == nil {
			queued, _ = hasQueuedJobs(ctx, c) // only for the note, so never in the way of logging out
		}
		revokeErr = a.revoke(ctx, ws.URL, token)
		if queued && revokeErr == nil {
			a.notef("Note: you still have queued jobs. Those sent with this login will fail.")
		}
	}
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
		a.notef("Warning: this computer forgot the login, but it may still work: %s. Disconnect it in Settings, CLI access.", mako.Redact(revokeErr.Error()))
	}
	if tokenFromEnv() != "" {
		a.notef("Note: MAKO_TOKEN is still set, so commands will keep using it.")
	}
	return a.print(struct {
		Workspace string `json:"workspace"`
		Revoked   bool   `json:"revoked"`
	}{ws.Name, revokeErr == nil})
}

func (a *App) revoke(ctx context.Context, address, token string) error {
	c, err := mako.New(address, token, a.Version)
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
				return usagef("name the workspace once, without --workspace: mako auth use <workspace>")
			}
			if strings.TrimSpace(args[0]) == "" {
				return usagef("give a workspace name or ID")
			}
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			ws, err := findWorkspace(cfg, args[0])
			if err != nil {
				return err
			}
			cfg.Current = ws.Key()
			if err := cfg.Save(); err != nil {
				return err
			}
			if tokenFromEnv() != "" {
				a.notef("Note: MAKO_TOKEN is set, so commands will use it instead.")
			}
			return a.print(ws)
		},
	}
}
