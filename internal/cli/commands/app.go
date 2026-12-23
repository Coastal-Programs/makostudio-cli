// Package commands holds the command groups and what they share.
package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/Coastal-Programs/makostudio-cli/internal/common/config"
	"github.com/Coastal-Programs/makostudio-cli/internal/mako"
	"github.com/Coastal-Programs/makostudio-cli/pkg/output"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// App is what every command needs. Tests swap the parts that touch the machine.
type App struct {
	Version    string
	DefaultURL string
	Secrets    config.SecretStore
	In         io.Reader
	Out        io.Writer
	Err        io.Writer
	// Interactive means someone is at the terminal to answer questions.
	Interactive bool

	// OpenBrowser may be nil. A failure only means the user opens the link themselves.
	OpenBrowser func(ctx context.Context, url string) error

	// Set from the global flags.
	Format    string
	Workspace string

	Poll  time.Duration                                    // first wait between looks at a running job
	Sleep func(ctx context.Context, d time.Duration) error // between looks at a login
}

// NewApp returns an App wired to the real terminal and keychain.
func NewApp(version, defaultURL string) *App {
	a := &App{Version: version, DefaultURL: defaultURL, Secrets: config.Keychain{}, In: os.Stdin, Out: os.Stdout, Err: os.Stderr, OpenBrowser: openBrowser, Poll: 2 * time.Second, Sleep: mako.Sleep}
	a.Interactive = term.IsTerminal(int(os.Stdin.Fd())) //nolint:gosec // G115: file descriptors are small
	return a
}

func (a *App) print(data any) error { return output.Print(a.Out, data, output.Format(a.Format)) }

func (a *App) json() bool { return output.Format(a.Format) == output.FormatJSON }

// printRows prints everything as JSON, and only the short rows in formats people read.
func (a *App) printRows(full, rows any) error {
	if a.json() {
		return a.print(full)
	}
	return a.print(rows)
}

// noteMore says how to get the next page, which JSON already shows.
func (a *App) noteMore(hasMore bool, cursor *string) {
	if !a.json() && hasMore && cursor != nil {
		a.notef("There are more. Add --all, or --cursor %s", *cursor)
	}
}

func (a *App) notef(format string, args ...any) {
	_, _ = fmt.Fprintf(a.Err, format+"\n", args...)
}

// newGroup returns a command that only holds subcommands and refuses unknown ones.
func newGroup(use, short string, subs ...*cobra.Command) *cobra.Command {
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.NoArgs,
		// Without RunE, Cobra shows help and exits 0 before it checks Args.
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(subs...)
	return cmd
}

func loadConfig() (*config.Config, error) {
	path, err := config.DefaultPath()
	if err != nil {
		return nil, err
	}
	return config.Load(path)
}

// findWorkspace is cfg.Find with exit codes: a wrong name is not a missing login.
func findWorkspace(cfg *config.Config, query string) (config.Workspace, error) {
	ws, err := cfg.Find(query)
	if err != nil && !errors.Is(err, config.ErrNotLoggedIn) {
		err = Usage(err)
	}
	return ws, err
}

// login is a usable token and where it came from.
type login struct {
	token  string
	url    string
	source string // "MAKO_TOKEN" or "keychain"
}

const envToken = "MAKO_TOKEN" //nolint:gosec // G101: a variable name, not a credential

// sandboxed fails inside Codex's default sandbox. It has no network, and there the keychain
// answers "not found", which would otherwise send the person to log in again for nothing.
func sandboxed() error {
	if os.Getenv("CODEX_SANDBOX_NETWORK_DISABLED") == "" {
		return nil
	}
	return withExit(ExitUnavailable, "SANDBOXED", errors.New("this sandbox keeps mako from the network and the keychain. Run the command again outside the sandbox, or with network access. Don't log in again"))
}

func tokenFromEnv() string { return strings.TrimSpace(os.Getenv(envToken)) }

// currentLogin picks the token: MAKO_TOKEN first, then the saved workspace. A saved
// token only ever goes to the address it was saved with.
func (a *App) currentLogin() (login, error) {
	address := os.Getenv("MAKO_API_URL")
	if address != "" {
		u, err := mako.ParseURL(address)
		if err != nil {
			return login{}, fmt.Errorf("MAKO_API_URL: %w", err)
		}
		address = u.String()
	}
	if token := tokenFromEnv(); token != "" {
		if a.Workspace != "" {
			return login{}, usagef("MAKO_TOKEN already decides the workspace. Unset it to use --workspace")
		}
		if address == "" {
			address = a.DefaultURL
		}
		return login{token: token, url: address, source: envToken}, nil
	}
	cfg, err := loadConfig()
	if err != nil {
		return login{}, err
	}
	ws, err := findWorkspace(cfg, a.Workspace)
	if err != nil {
		return login{}, err
	}
	if address != "" && address != ws.URL {
		return login{}, usagef("MAKO_API_URL is %s, but %s was saved for %s. Unset it, or log in to that address", address, ws.Name, ws.URL)
	}
	token, err := a.savedToken(ws)
	if err != nil {
		return login{}, err
	}
	return login{token: token, url: ws.URL, source: "keychain"}, nil
}

// newTokenError marks a failure of the token auth login just got, not of MAKO_TOKEN.
type newTokenError struct{ error }

func (e newTokenError) Unwrap() error { return e.error }

// ErrorMessage is err as shown to the user: no secrets, and how to replace a login that
// is refused or lacks a permission.
func ErrorMessage(err error) string {
	msg := mako.Redact(err.Error())
	var ae *mako.APIError
	if !errors.As(err, &ae) || !ae.NeedsLogin() {
		return msg
	}
	msg = strings.TrimRight(msg, ".")
	var fresh newTokenError
	if errors.As(err, &fresh) {
		return msg + ". Run: mako auth login"
	}
	return msg + ". " + logInAgain()
}

// logInAgain says how to replace the login in use. MAKO_TOKEN would win over a new one.
func logInAgain() string {
	if tokenFromEnv() != "" {
		return "Unset " + envToken + ", then run: mako auth login"
	}
	return "Run: mako auth login"
}

func (a *App) savedToken(ws config.Workspace) (string, error) {
	token, err := a.Secrets.Get(ws.Key())
	if errors.Is(err, config.ErrSecretNotFound) {
		if blocked := sandboxed(); blocked != nil {
			return "", blocked
		}
		return "", failf(ExitLogin, "the login for %s is missing from the keychain. Run: mako auth login", ws.Name)
	}
	return token, err
}

func (a *App) client(l login) (*mako.Client, error) {
	c, err := mako.New(l.url, l.token, a.Version)
	if err != nil {
		return nil, failf(ExitLogin, "%s: %w", l.source, err)
	}
	return c, nil
}

// session is a client for the chosen workspace and what the server said about it.
type session struct {
	*mako.Client
	me  *mako.Me
	url string
}

// open checks the login with the server, which also confirms it speaks this
// build's API version.
func (a *App) open(ctx context.Context) (*session, error) {
	l, err := a.currentLogin()
	if err != nil {
		return nil, err
	}
	c, err := a.client(l)
	if err != nil {
		return nil, err
	}
	me, err := c.Me(ctx)
	if err != nil {
		return nil, err
	}
	return &session{c, me, l.url}, nil
}

func (a *App) connect(ctx context.Context) (*mako.Client, error) {
	s, err := a.open(ctx)
	if err != nil {
		return nil, err
	}
	return s.Client, nil
}
