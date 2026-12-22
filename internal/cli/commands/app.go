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

	"github.com/jakeschepis/makostudio-cli/internal/common/config"
	"github.com/jakeschepis/makostudio-cli/internal/mako"
	"github.com/jakeschepis/makostudio-cli/pkg/output"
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
	// ReadHidden reads a line without showing it. Nil when In is not a terminal.
	ReadHidden func(ctx context.Context) (string, error)

	// Set from the global flags.
	Format    string
	Workspace string

	Poll time.Duration // first wait between looks at a running job
}

// NewApp returns an App wired to the real terminal and keychain.
func NewApp(version, defaultURL string) *App {
	a := &App{Version: version, DefaultURL: defaultURL, Secrets: config.Keychain{}, In: os.Stdin, Out: os.Stdout, Err: os.Stderr, Poll: 2 * time.Second}
	if fd := int(os.Stdin.Fd()); term.IsTerminal(fd) { //nolint:gosec // G115: file descriptors are small
		a.ReadHidden = func(ctx context.Context) (string, error) { return readHidden(ctx, fd) }
	}
	return a
}

// readHidden restores the terminal when ctx ends, because term.ReadPassword can't
// be interrupted and would leave typing invisible.
func readHidden(ctx context.Context, fd int) (string, error) {
	state, err := term.GetState(fd)
	if err != nil {
		return "", fmt.Errorf("reading the terminal: %w", err)
	}
	type result struct {
		line []byte
		err  error
	}
	done := make(chan result, 1)
	go func() {
		line, err := term.ReadPassword(fd)
		done <- result{line, err}
	}()
	select {
	case r := <-done:
		return string(r.line), r.err
	case <-ctx.Done():
		_ = term.Restore(fd, state)
		return "", ctx.Err()
	}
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

// login is a usable token and where it came from.
type login struct {
	token  string
	url    string
	source string // "MAKO_TOKEN" or "keychain"
}

const envToken = "MAKO_TOKEN" //nolint:gosec // G101: a variable name, not a credential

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
	if token := strings.TrimSpace(os.Getenv(envToken)); token != "" {
		if a.Workspace != "" {
			return login{}, errors.New("MAKO_TOKEN already decides the workspace. Unset it to use --workspace")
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
	ws, err := cfg.Find(a.Workspace)
	if err != nil {
		return login{}, err
	}
	if address != "" && address != ws.URL {
		return login{}, fmt.Errorf("MAKO_API_URL is %s, but %s was saved for %s. Unset it, or log in to that address", address, ws.Name, ws.URL)
	}
	token, err := a.savedToken(ws)
	if err != nil {
		return login{}, err
	}
	return login{token: token, url: ws.URL, source: "keychain"}, nil
}

// pastedTokenError marks a failure of the token given to auth login, not of MAKO_TOKEN.
type pastedTokenError struct{ error }

func (e pastedTokenError) Unwrap() error { return e.error }

// ErrorMessage is err as shown to the user: no secrets, and how to replace a refused token.
func ErrorMessage(err error) string {
	msg := mako.Redact(err.Error())
	var ae *mako.APIError
	if !errors.As(err, &ae) || !ae.TokenRefused() {
		return msg
	}
	var pasted pastedTokenError
	if strings.TrimSpace(os.Getenv(envToken)) != "" && !errors.As(err, &pasted) {
		return msg + " and update " + envToken
	}
	return msg + ", then run: mako auth login"
}

func (a *App) savedToken(ws config.Workspace) (string, error) {
	token, err := a.Secrets.Get(ws.Key())
	if errors.Is(err, config.ErrSecretNotFound) {
		return "", fmt.Errorf("the token for %s is missing from the keychain. Run: mako auth login", ws.Name)
	}
	return token, err
}

func (a *App) client(l login) (*mako.Client, error) {
	c, err := mako.New(l.url, l.token, a.Version)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", l.source, err)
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
