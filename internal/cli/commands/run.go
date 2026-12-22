package commands

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/jakeschepis/makostudio-cli/internal/common/config"
	"github.com/jakeschepis/makostudio-cli/internal/mako"
	"github.com/spf13/cobra"
)

// waitOpts is how to wait for a job and where its files go.
type waitOpts struct {
	noWait bool
	out    string
}

func (o *waitOpts) flags(cmd *cobra.Command, noWait bool) {
	cmd.Flags().StringVar(&o.out, "out", "", "Folder to save the finished files in")
	if noWait {
		cmd.Flags().BoolVar(&o.noWait, "no-wait", false, "Print the job straight away instead of waiting for it")
	}
}

// prepare finds problems with the folder before anything is paid for.
func (o *waitOpts) prepare() error {
	if o.out == "" {
		return nil
	}
	if o.noWait {
		return errors.New("--out needs the finished files, so leave out --no-wait")
	}
	if err := os.MkdirAll(o.out, 0o750); err != nil {
		return fmt.Errorf("creating the folder: %w", err)
	}
	return nil
}

// maker holds what every command that makes something shares.
type maker struct {
	waitOpts
	a           *App
	cmd         *cobra.Command
	kind        string
	yes, dryRun bool
	noFal       bool // the server can do it without a fal key
	inputFile   string
	set         []func(map[string]any)
}

const makerHelp = `

It shows the price and asks first. Scripts have to pass --yes, and --dry-run only shows the
price. Files on this computer are uploaded to the library first, even for a dry run.

Ctrl-C stops waiting, not the job. Pick it up again with: mako jobs wait <id>`

func newMaker(a *App, cmd *cobra.Command, kind string) *maker {
	m := &maker{a: a, cmd: cmd, kind: kind, noFal: kind == "edit"}
	if cmd.Long == "" {
		cmd.Long = cmd.Short + "."
	}
	cmd.Long += makerHelp
	yesFlag(cmd, &m.yes)
	cmd.Flags().BoolVar(&m.dryRun, "dry-run", false, "Show the price and stop")
	cmd.Flags().StringVar(&m.inputFile, "input", "", `JSON file with more settings, or "-" for stdin. Flags win over it`)
	m.flags(cmd, true)
	return m
}

// field makes a flag that is only sent when given, so the server keeps its defaults.
func field[T any](m *maker, add func(p *T, name string, value T, usage string), flag, name, usage string) {
	var v T
	add(&v, flag, v, usage)
	m.set = append(m.set, func(in map[string]any) {
		if m.cmd.Flags().Changed(flag) {
			in[name] = v
		}
	})
}

func (m *maker) str(flag, name, usage string) { field(m, m.cmd.Flags().StringVar, flag, name, usage) }
func (m *maker) num(flag, name, usage string) { field(m, m.cmd.Flags().Float64Var, flag, name, usage) }
func (m *maker) integer(flag, name, usage string) {
	field(m, m.cmd.Flags().IntVar, flag, name, usage)
}
func (m *maker) boolean(flag, name, usage string) {
	field(m, m.cmd.Flags().BoolVar, flag, name, usage)
}
func (m *maker) list(flag, name, usage string) {
	field(m, m.cmd.Flags().StringArrayVar, flag, name, usage)
}

// consentFields can only be set with their own flag, where the user sees what they
// are agreeing to.
var consentFields = []string{"faceConsent", "voiceConsent", "consent"}

// text is a flag that also takes "-" for stdin.
func (m *maker) text(ctx context.Context, in map[string]any, name string) error {
	v, ok := in[name].(string)
	if !ok {
		return nil
	}
	if v == "-" && m.inputFile == "-" {
		return errors.New("only one setting can be read from stdin")
	}
	text, err := m.a.text(ctx, v)
	in[name] = text
	return err
}

// input reads --input and then the flags.
func (m *maker) input(ctx context.Context) (map[string]any, error) {
	in := map[string]any{}
	if m.inputFile != "" {
		text, err := m.a.text(ctx, m.inputFile)
		if err != nil {
			return nil, err
		}
		if m.inputFile != "-" {
			b, err := os.ReadFile(m.inputFile)
			if err != nil {
				return nil, fmt.Errorf("reading --input: %w", err)
			}
			text = string(b)
		}
		if err := json.Unmarshal([]byte(text), &in); err != nil || in == nil {
			return nil, errors.New("--input must be a JSON object, like {\"seed\": 7}")
		}
		for _, name := range consentFields {
			if _, ok := in[name]; ok {
				return nil, fmt.Errorf("take %s out of --input. Permission needs its own flag. See: %s --help", name, m.cmd.CommandPath())
			}
		}
	}
	for _, set := range m.set {
		set(in)
	}
	return in, nil
}

// start checks what it can before anything is uploaded.
func (m *maker) start(ctx context.Context) (*session, error) {
	if !m.yes && !m.dryRun && m.a.ReadHidden == nil {
		return nil, errors.New("this may cost money. Add --yes to go ahead, or --dry-run to only see the price")
	}
	if !m.dryRun {
		if err := m.prepare(); err != nil {
			return nil, err
		}
	}
	s, err := m.a.open(ctx)
	if err != nil {
		return nil, err
	}
	if m.dryRun {
		return s, nil
	}
	if err := s.needCreate(); err != nil {
		return nil, err
	}
	if !s.me.Access.CanCreate {
		return nil, fmt.Errorf("this workspace can't make anything right now. %s", s.me.Access.Message)
	}
	if !m.noFal && !s.me.Connections.Fal {
		who := "Add"
		if s.me.Role != "owner" {
			who = "Ask a workspace owner to add"
		}
		return nil, fmt.Errorf("this needs a fal key. %s one in Settings, Connections", who)
	}
	return s, nil
}

// needCreate refuses a token that may look but not make anything.
func (s *session) needCreate() error {
	if slices.Contains(s.me.Token.Scopes, "create") {
		return nil
	}
	return errors.New("this token doesn't have the Create permission. Make a new token with it in Settings, CLI access")
}

// run uploads files, shows the price, asks, starts the job and waits for it. fill
// puts the URLs of the files in the input.
func (m *maker) run(ctx context.Context, s *session, in map[string]any, files []media, fill func(urls []string)) error {
	job, err := withUploads(ctx, m.a, s.Client, files, func(urls []string) (*mako.Raw[mako.Job], error) {
		fill(urls)
		input, err := json.Marshal(in)
		if err != nil {
			return nil, fmt.Errorf("encoding the settings: %w", err)
		}
		price, err := s.Price(ctx, m.kind, input)
		if err != nil {
			return nil, err
		}
		if m.dryRun {
			return nil, m.a.print(struct {
				Kind string `json:"kind"`
				*mako.Price
				Input json.RawMessage `json:"input"`
			}{m.kind, price, input})
		}
		question := strings.TrimSpace(price.Line + " " + price.Note)
		if m.yes || price.USD != nil && *price.USD == 0 {
			m.a.notef("%s", question)
		} else if err = m.a.confirm(ctx, false, question+" Go ahead?"); err != nil {
			return nil, err
		}
		return m.a.submit(ctx, s, m.kind, input)
	})
	if err != nil || m.dryRun {
		return err
	}
	return m.a.finish(ctx, s, job, m.waitOpts)
}

func newRunID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // never fails
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// lostAfter is longer than one send can take with its retries, so a run this old
// isn't still being sent by another mako.
const lostAfter = 5 * time.Minute

// submit sends a job once. The run is saved first, so a lost answer can't lead to
// paying twice.
func (a *App) submit(ctx context.Context, s *session, kind string, input json.RawMessage) (*mako.Raw[mako.Job], error) {
	if runs, err := a.lostRuns(s); err == nil && len(runs) > 0 && time.Since(runs[0].CreatedAt) > lostAfter {
		a.notef("An earlier run never got an answer. See: mako jobs resume")
	}
	run := config.Run{
		ID: newRunID(), URL: s.url, WorkspaceID: s.me.Workspace.ID, UserID: s.me.User.ID,
		Kind: kind, Input: input, CreatedAt: time.Now().UTC(),
	}
	if err := run.Save(); err != nil {
		return nil, fmt.Errorf("nothing was sent, because the run couldn't be saved first: %w", err)
	}
	job, err := s.Submit(ctx, run.Kind, run.Input, run.ID)
	var refused *mako.APIError
	if err == nil || errors.As(err, &refused) && refused.Status < 500 {
		_ = run.Delete()
		return job, err
	}
	a.notef("The answer got lost, so it may have started. To find out without paying twice: mako jobs resume %s", run.ID)
	return nil, err
}

// lostRuns are this login's runs that never got an answer, oldest first.
func (a *App) lostRuns(s *session) ([]config.Run, error) {
	runs, err := config.Runs()
	return slices.DeleteFunc(runs, func(r config.Run) bool {
		return r.URL != s.url || r.WorkspaceID != s.me.Workspace.ID || r.UserID != s.me.User.ID
	}), err
}

const maxPollFactor = 5

// finish waits for a job, saves its files and prints it.
func (a *App) finish(ctx context.Context, s *session, job *mako.Raw[mako.Job], o waitOpts) (err error) {
	if o.noWait {
		return a.printJob(job, nil)
	}
	id, seen := job.V.ID, ""
	defer func() {
		if err != nil && job.V.Err() == nil && job.V.Status != mako.JobSucceeded {
			a.notef("The job keeps going. Pick it up with: mako jobs wait %s", id)
		}
	}()
	for wait := a.Poll; job.V.Status == mako.JobQueued || job.V.Status == mako.JobRunning; wait = min(wait*3/2, a.Poll*maxPollFactor) {
		if job.V.Status != seen {
			seen = job.V.Status
			a.notef("Job %s is %s", id, seen)
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
		next, pollErr := s.Job(ctx, id)
		if pollErr != nil {
			return pollErr
		}
		job = next
	}
	if err = job.V.Err(); err != nil {
		a.notef("Job %s: %s", id, job.V.Status)
		return err
	}
	if job.V.Status != mako.JobSucceeded {
		return fmt.Errorf("this version of mako doesn't know the job status %q. Update the mako command", job.V.Status)
	}
	if o.out == "" {
		return a.printJob(job, nil)
	}
	files := []mako.Saved{}
	for _, ref := range job.V.Outputs() {
		saved, saveErr := s.Download(ctx, ref, o.out, true) // names are unique IDs
		if saveErr != nil {
			err = fmt.Errorf("it was made, but saving it here failed. Try: mako jobs wait %s --out %s: %w", id, o.out, saveErr)
			break
		}
		files = append(files, saved)
	}
	if err == nil && len(files) == 0 {
		err = errors.New("it was made, but the answer has no files to save. See: mako assets list")
	}
	return errors.Join(a.printJob(job, files), err)
}

type jobRow struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Status  string `json:"status"`
	Created string `json:"created"`
	Keys    string `json:"keys"`
}

func newJobRow(j mako.Job) jobRow {
	var keys []string
	for _, ref := range j.Outputs() {
		keys = append(keys, ref.Key())
	}
	return jobRow{j.ID, j.Kind, j.Status, j.CreatedAt, strings.Join(keys, " ")}
}

// printJob prints the job as the server sent it, plus any files saved here.
func (a *App) printJob(job *mako.Raw[mako.Job], files []mako.Saved) error {
	if files == nil {
		return a.printRows(job, newJobRow(job.V))
	}
	if !a.json() {
		return a.print(files)
	}
	raw, err := json.Marshal(job)
	if err != nil {
		return err
	}
	saved, err := json.Marshal(files)
	if err != nil {
		return err
	}
	raw = bytes.TrimSuffix(raw, []byte("}"))
	return a.print(json.RawMessage(string(raw) + `,"files":` + string(saved) + "}"))
}
