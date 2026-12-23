package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Coastal-Programs/makostudio-cli/internal/mako"
	"github.com/spf13/cobra"
)

// NewWorkflowsCmd groups the workflow commands.
func NewWorkflowsCmd(a *App) *cobra.Command {
	return newGroup("workflows", "Manage and run workflows",
		newWorkflowsListCmd(a), newWorkflowsGetCmd(a), newWorkflowsExportCmd(a), newWorkflowsImportCmd(a),
		newWorkflowsUpdateCmd(a), newWorkflowsDeleteCmd(a), newWorkflowsRunCmd(a), newWorkflowsStatusCmd(a),
		newWorkflowsResumeCmd(a), newWorkflowsStopCmd(a))
}

func newWorkflowsListCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List workflows, last changed first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			list, err := c.Workflows(cmd.Context())
			if err != nil {
				return err
			}
			rows := make([]workflowRow, len(list))
			for i, w := range list {
				rows[i] = workflowRow{w.V.ID, w.V.Name, w.V.StepCount, w.V.UpdatedAt}
			}
			return a.printRows(list, rows)
		},
	}
}

type workflowRow struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Steps   int    `json:"steps"`
	Updated string `json:"updated"`
}

func (a *App) printWorkflow(w *mako.Raw[mako.Workflow]) error {
	return a.printRows(w, workflowRow{w.V.ID, w.V.Name, len(w.V.Nodes), w.V.UpdatedAt})
}

func newWorkflowsGetCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "Show one workflow with all its steps",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			w, err := c.Workflow(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.printWorkflow(w)
		},
	}
}

// workflowFile is the file the app downloads and imports.
type workflowFile struct {
	Name       string            `json:"name"`
	Nodes      []json.RawMessage `json:"nodes"`
	Edges      []json.RawMessage `json:"edges"`
	AppConfig  json.RawMessage   `json:"appConfig,omitempty"`
	ExportedAt string            `json:"exportedAt,omitempty"`
}

func newWorkflowsExportCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "export <id>",
		Short: "Write a workflow as a file the app and mako can import",
		Long:  "Write a workflow as a file the app and mako can import:\n\nmako workflows export <id> > workflow.json",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !a.json() {
				return usagef("an export is always JSON, so leave out --output")
			}
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			w, err := c.Workflow(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			f := workflowFile{Name: w.V.Name, Nodes: w.V.Nodes, Edges: w.V.Edges, ExportedAt: time.Now().UTC().Format(time.RFC3339)}
			if !bytes.Equal(w.V.AppConfig, []byte("null")) {
				f.AppConfig = w.V.AppConfig
			}
			return a.print(f)
		},
	}
}

const (
	workflowConsentFlag      = "confirm-media-rights"
	workflowConsentStatement = "you have permission to use the voices and edit the people in this workflow"
)

// readWorkflow reads an exported file. The server doesn't check the steps, so a
// wrong file has to be caught here. Permission ticked in a file isn't the user's
// word, so that needs the flag.
func (a *App) readWorkflow(ctx context.Context, file string, consent bool) (mako.WorkflowInput, error) {
	var raw []byte
	if file == "-" {
		text, err := a.text(ctx, "-")
		if err != nil {
			return mako.WorkflowInput{}, err
		}
		raw = []byte(text)
	} else {
		var err error
		if raw, err = os.ReadFile(file); err != nil { //nolint:gosec // G304: the user chose this file
			return mako.WorkflowInput{}, usagef("reading the workflow: %w", err)
		}
	}
	var f workflowFile
	if err := json.Unmarshal(raw, &f); err != nil || f.Nodes == nil {
		return mako.WorkflowInput{}, usagef("this isn't a workflow file. Make one with: mako workflows export <id>")
	}
	seen := map[string]bool{}
	for i, node := range f.Nodes {
		var n struct {
			ID       string `json:"id"`
			Type     string `json:"type"`
			Position struct {
				X *float64 `json:"x"` // pointers, because 0 is a real position
				Y *float64 `json:"y"`
			} `json:"position"`
			Data *struct {
				Consent      any `json:"consent"`
				VoiceConsent any `json:"voiceConsent"`
			} `json:"data"`
		}
		if err := json.Unmarshal(node, &n); err != nil || n.ID == "" || n.Type == "" || n.Data == nil || n.Position.X == nil || n.Position.Y == nil {
			return mako.WorkflowInput{}, usagef("step %d (id %q) in this workflow file needs an id, a type, data and a position with numbers for x and y", i+1, shorten(n.ID))
		}
		if seen[n.ID] {
			return mako.WorkflowInput{}, usagef("more than one step in this workflow file has the id %q. Each step needs its own", shorten(n.ID))
		}
		seen[n.ID] = true
		if n.Data.Consent == true || n.Data.VoiceConsent == true {
			if err := needConsent(consent, workflowConsentFlag, workflowConsentStatement); err != nil {
				return mako.WorkflowInput{}, err
			}
		}
	}
	if f.Edges == nil {
		f.Edges = []json.RawMessage{}
	}
	in := mako.WorkflowInput{Name: f.Name, AppConfig: f.AppConfig}
	var err error
	if in.Nodes, err = json.Marshal(f.Nodes); err == nil {
		in.Edges, err = json.Marshal(f.Edges)
	}
	return in, err
}

func workflowConsent(cmd *cobra.Command, consent *bool) {
	cmd.Flags().BoolVar(consent, workflowConsentFlag, false, "Say that "+workflowConsentStatement)
}

func newWorkflowsImportCmd(a *App) *cobra.Command {
	var name string
	var consent bool
	cmd := &cobra.Command{
		Use:   "import <file>",
		Short: `Save a workflow file as a new workflow. Use "-" to read it from stdin`,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			in, err := a.readWorkflow(cmd.Context(), args[0], consent)
			if err != nil {
				return err
			}
			if name != "" {
				in.Name = name
			}
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			w, err := c.CreateWorkflow(cmd.Context(), in)
			if err != nil {
				return lostAnswer(err)
			}
			return a.printWorkflow(w)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Name to use instead of the file's")
	workflowConsent(cmd, &consent)
	return cmd
}

// sameJSON ignores spacing and key order.
func sameJSON(a, b json.RawMessage) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

func newWorkflowsUpdateCmd(a *App) *cobra.Command {
	var name, file string
	var consent, yes bool
	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Rename a workflow, or replace its steps from a file",
		Long: `Rename a workflow, or replace its steps from a file.

App view settings in the file are not used. Edit those in Mako Studio.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if strings.TrimSpace(name) == "" && (file == "" || cmd.Flags().Changed("name")) {
				return usagef("add a new --name, or a --file with the steps")
			}
			var in mako.WorkflowInput
			var appConfig json.RawMessage
			if file != "" {
				var err error
				if in, err = a.readWorkflow(ctx, file, consent); err != nil {
					return err
				}
				appConfig, in.AppConfig = in.AppConfig, nil // the server only takes it for a new workflow
			}
			in.Name = name
			c, err := a.connect(ctx)
			if err != nil {
				return err
			}
			appIgnored := false
			if file != "" {
				current, getErr := c.Workflow(ctx, args[0])
				if getErr != nil {
					return getErr
				}
				appIgnored = len(appConfig) > 0 && !bytes.Equal(appConfig, []byte("null")) && !sameJSON(appConfig, current.V.AppConfig)
				question := fmt.Sprintf("Replace the %d steps of %q? This can't be undone.", len(current.V.Nodes), shorten(current.V.Name))
				if err = a.confirm(ctx, yes, question); err != nil {
					return err
				}
			}
			w, err := c.UpdateWorkflow(ctx, args[0], in)
			if err != nil {
				return err
			}
			if appIgnored {
				a.notef("The app view settings in this file were not applied. You can edit them in Mako Studio.")
			}
			return a.printWorkflow(w)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "New name")
	cmd.Flags().StringVar(&file, "file", "", `Workflow file whose steps replace the current ones, or "-" for stdin`)
	workflowConsent(cmd, &consent)
	yesFlag(cmd, &yes)
	return cmd
}

func newWorkflowsDeleteCmd(a *App) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <id>...",
		Short: "Delete workflows for good",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			find := func(c *mako.Client, ids []string) ([]named, error) {
				list, err := c.Workflows(ctx)
				if err != nil {
					return nil, err
				}
				return pick(ids, list, func(w mako.Raw[mako.WorkflowItem]) named { return named{w.V.ID, w.V.Name} },
					"no workflow has this ID. See: mako workflows list")
			}
			return deleteItems(ctx, a, args, yes, "workflow", find, func(c *mako.Client, id string) error {
				return c.DeleteWorkflow(ctx, id)
			})
		},
	}
	yesFlag(cmd, &yes)
	return cmd
}

func newWorkflowsRunCmd(a *App) *cobra.Command {
	var draft, all bool
	m := &maker{a: a, noFal: true} // depends on the steps, so the server decides
	cmd := &cobra.Command{
		Use:   "run <id>",
		Short: "Make everything in a workflow that has a List step",
		Long: `Make everything in a workflow. Results it already has are kept, unless you add --all.
Mako Studio only runs workflows with a List step this way. Run others in the app.

It shows the price and asks first. Scripts have to pass --yes, and --dry-run only shows the price.

mako sends the steps one by one, so it has to stay open. If it stops, carry on with:
mako workflows resume <id>`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, err := m.start(ctx)
			if err != nil {
				return err
			}
			in := mako.BatchInput{Nonce: newRunID(), Draft: draft, Mode: "pending"}
			if all {
				in.Mode = "all"
			}
			price, err := s.PriceBatch(ctx, args[0], in)
			if err != nil {
				return err
			}
			if m.dryRun {
				return a.print(price)
			}
			if price.V.Pending == 0 {
				return failf(ExitConflict, "everything is already made. Add --all to make it again")
			}
			question := fmt.Sprintf("About $%.2f for %d steps, and %d already made.", float64(price.V.Cents)/100, price.V.Pending, price.V.Reused)
			if m.yes {
				a.notef("%s", question)
			} else if err = a.confirm(ctx, false, question+" Go ahead?"); err != nil {
				return err
			}
			in.Confirmation, in.Confirmed = price.V.Confirmation, true
			b, err := s.StartBatch(ctx, args[0], in)
			if err != nil {
				if !refused(err) {
					a.notef("Nothing was paid for. See if it started with: mako workflows status %s", args[0])
				}
				return err
			}
			return a.runBatch(ctx, s, args[0], b, m.out)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&draft, "draft", false, "Make cheaper drafts where the model can")
	f.BoolVar(&all, "all", false, "Make everything again, even what is already made")
	yesFlag(cmd, &m.yes)
	f.BoolVar(&m.dryRun, "dry-run", false, "Show the price and stop")
	m.flags(cmd, false)
	return cmd
}

const batchFlagHelp = "Run to use, by ID (default: the latest)"

// batchOf reads a run and fails when there is none.
func batchOf(ctx context.Context, c *mako.Client, workflowID, batchID string) (*mako.Raw[mako.Batch], error) {
	b, err := c.Batch(ctx, workflowID, batchID)
	if err == nil && b == nil {
		err = failf(ExitNotFound, "this workflow has no runs to show")
	}
	return b, err
}

func newWorkflowsStatusCmd(a *App) *cobra.Command {
	var batch string
	cmd := &cobra.Command{
		Use:   "status <id>",
		Short: "Show how the latest run went",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			b, err := batchOf(cmd.Context(), c, args[0], batch)
			if err != nil {
				return err
			}
			return a.printBatch(b)
		},
	}
	cmd.Flags().StringVar(&batch, "batch", "", batchFlagHelp)
	return cmd
}

func newWorkflowsResumeCmd(a *App) *cobra.Command {
	var batch string
	var o waitOpts
	cmd := &cobra.Command{
		Use:   "resume <id>",
		Short: "Carry on with a run that was interrupted, at the price you agreed to",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := o.prepare(); err != nil {
				return err
			}
			ctx := cmd.Context()
			s, err := a.open(ctx)
			if err != nil {
				return err
			}
			if err = s.needCreate(); err != nil {
				return err
			}
			b, err := batchOf(ctx, s.Client, args[0], batch)
			if err != nil {
				return err
			}
			if b.V.Status != mako.BatchRunning {
				if hasLostStep(b.V) {
					return failf(ExitUnknown, "this run is %s, so there is nothing to resume. %s", b.V.Status, lostStepHelp(args[0]))
				}
				return failf(ExitConflict, "this run is %s, so there is nothing to resume. Start another with: mako workflows run %s", b.V.Status, args[0])
			}
			if hasLostStep(b.V) {
				target := args[0]
				if batch != "" {
					target += " --batch " + batch
				}
				return failf(ExitUnknown, "a step is still being made. Look again in a few minutes with `mako workflows status %[1]s`. "+
					"If it is still stuck, stop the run with `mako workflows stop %[1]s`. %[2]s", target, lostStepHelp(args[0]))
			}
			return a.runBatch(ctx, s, args[0], b, o.out)
		},
	}
	cmd.Flags().StringVar(&batch, "batch", "", batchFlagHelp)
	o.flags(cmd, false)
	return cmd
}

func newWorkflowsStopCmd(a *App) *cobra.Command {
	var batch string
	cmd := &cobra.Command{
		Use:   "stop <id>",
		Short: "Stop the latest run. Steps already sent still finish and are paid for",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.connect(ctx)
			if err != nil {
				return err
			}
			b, err := batchOf(ctx, c, args[0], batch)
			if err != nil {
				return err
			}
			if b, err = c.StopBatch(ctx, args[0], b.V.ID); err != nil {
				return err
			}
			return a.printBatch(b)
		},
	}
	cmd.Flags().StringVar(&batch, "batch", "", batchFlagHelp)
	return cmd
}

// hasLostStep finds a step that was sent without a known result. The server won't
// send it again, and refuses a new run that isn't --all.
func hasLostStep(b mako.Batch) bool {
	for _, step := range b.Steps {
		if step.Status == mako.StepStarted || step.Unknown {
			return true
		}
	}
	return false
}

func lostStepHelp(workflowID string) string {
	return fmt.Sprintf("A step that was sent may have been made and paid for, so check for its result with `mako assets list`. "+
		"Then make everything again with `mako workflows run %s --all`, which can charge again for finished steps", workflowID)
}

const stepsAtOnce = 2 // the server refuses more

// runBatch sends every step that is ready until none are left, then reports how
// the run ended.
func (a *App) runBatch(ctx context.Context, s *session, workflowID string, b *mako.Raw[mako.Batch], out string) error {
	if b.V.Status == mako.BatchRunning {
		if err := a.sendSteps(ctx, s, workflowID, b.V); err != nil {
			a.notef("No more steps are being sent. Steps already sent still finish and are paid for.\n"+
				"See how it went: mako workflows status %[1]s\nCarry on: mako workflows resume %[1]s", workflowID)
			if !refused(err) {
				err = withExit(ExitUnknown, "", err)
			}
			return err
		}
	}
	b, err := batchOf(ctx, s.Client, workflowID, b.V.ID)
	if err != nil {
		a.notef("See how the run went: mako workflows status %s", workflowID)
		return withExit(ExitUnknown, "", err)
	}
	if err = a.printBatch(b); err != nil {
		return err
	}
	saveErr := a.saveBatch(ctx, s, b.V, out)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case hasLostStep(b.V):
		return failf(ExitUnknown, "the run ended as %s. %s", b.V.Status, lostStepHelp(workflowID))
	case b.V.Status != mako.BatchDone:
		return failf(ExitJobFailed, "the run ended as %s. See the error of each step", b.V.Status)
	}
	return saveErr
}

// saveBatch downloads every file of a run to out. One that fails doesn't stop the
// others. A run can't be resumed for its files, so it notes how to get the rest.
func (a *App) saveBatch(ctx context.Context, s *session, b mako.Batch, out string) error {
	if out == "" {
		return nil
	}
	var refs []mako.AssetRef
	for _, t := range b.Tasks {
		for _, ref := range b.Steps[t.ID].Outputs() {
			if !slices.Contains(refs, ref) { // steps can share a result
				refs = append(refs, ref)
			}
		}
	}
	var unsaved []string
	var first error
	for _, ref := range refs {
		saved, err := s.Download(ctx, ref, out, true) // names are unique IDs
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			a.notef("Saving %s failed: %s", ref.Key(), ErrorMessage(err))
			unsaved = append(unsaved, ref.Key())
			if first == nil {
				first = err
			}
			continue
		}
		a.notef("Saved %s", saved.Path)
	}
	if first == nil {
		return nil
	}
	again := fmt.Sprintf("mako assets download %s --out %s", strings.Join(unsaved, " "), shellQuote(out))
	a.notef("%d of %d files were made but not saved here. Get them with: %s", len(unsaved), len(refs), again)
	return withExit(ExitError, CodeSave, fmt.Errorf("the run is %s, but saving %d of %d files here failed. Try: %s: %w", b.Status, len(unsaved), len(refs), again, first))
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./~-]+$`)

// shellQuote makes a folder name safe to paste into a command.
func shellQuote(s string) string {
	if plainWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// sendSteps never sends a step twice. It returns an error when it can't tell how a
// step went, or when interrupted. A step that failed is not an error here.
func (a *App) sendSteps(ctx context.Context, s *session, workflowID string, b mako.Batch) error {
	type result struct {
		id    string
		batch *mako.Raw[mako.Batch]
		err   error
	}
	steps := maps.Clone(b.Steps)
	if steps == nil {
		steps = map[string]mako.BatchStep{}
	}
	results := make(chan result)
	sent := map[string]bool{}
	inFlight, open := 0, true
	var stopped error
	ready := func(t mako.BatchTask) bool {
		_, known := steps[t.ID]
		return !known && !sent[t.ID] && !slices.ContainsFunc(t.Deps, func(d string) bool { return steps[d].Status != mako.StepDone })
	}
	for {
		for _, t := range b.Tasks {
			if !open || stopped != nil || ctx.Err() != nil || inFlight == stepsAtOnce {
				break
			}
			if ready(t) {
				sent[t.ID] = true
				inFlight++
				go func() {
					next, err := a.sendStep(ctx, s, workflowID, b.ID, t.ID)
					results <- result{t.ID, next, err}
				}()
			}
		}
		if inFlight == 0 {
			return errors.Join(ctx.Err(), stopped)
		}
		r := <-results
		inFlight--
		if r.err != nil {
			if stopped == nil || refused(stopped) { // a lost answer matters more than a refusal
				stopped = r.err
			}
			continue
		}
		step := r.batch.V.Steps[r.id]
		steps[r.id] = step
		open = open && r.batch.V.Status == mako.BatchRunning
		done := 0
		for _, st := range steps {
			if st.Status == mako.StepDone {
				done++
			}
		}
		if step.Status == mako.StepDone {
			a.notef("%d of %d steps done", done, len(b.Tasks))
		} else {
			a.notef("Step %s %s: %s", r.id, step.Status, mako.Redact(step.Error))
		}
	}
}

// sendStep waits as long as the server asks when a step comes too soon, because
// then it wasn't started.
func (a *App) sendStep(ctx context.Context, s *session, workflowID, batchID, stepID string) (*mako.Raw[mako.Batch], error) {
	for {
		b, err := s.SendStep(ctx, workflowID, batchID, stepID)
		var ae *mako.APIError
		if errors.As(err, &ae) && ae.Status == http.StatusBadRequest && ae.Code == "" {
			// The server also answers this when it can't save a step it already paid for.
			return nil, withExit(ExitUnknown, "", err)
		}
		if ae == nil || ae.Code != "BATCH_THROTTLED" {
			return b, err
		}
		a.notef("Waiting %s for the rate limit", ae.RetryAfter.Round(time.Second))
		select {
		case <-time.After(max(ae.RetryAfter, a.Poll)):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (a *App) printBatch(b *mako.Raw[mako.Batch]) error {
	type row struct {
		Step    string `json:"step"`
		Variant string `json:"variant"`
		Status  string `json:"status"`
		Keys    string `json:"keys"`
		Error   string `json:"error"`
	}
	rows := make([]row, len(b.V.Tasks))
	for i, t := range b.V.Tasks {
		step := b.V.Steps[t.ID]
		var keys []string
		for _, ref := range step.Outputs() {
			keys = append(keys, ref.Key())
		}
		rows[i] = row{Step: t.ID, Status: step.Status, Keys: strings.Join(keys, " "), Error: step.Error}
		if t.Row >= 0 {
			rows[i].Variant = fmt.Sprint(t.Row + 1)
		}
		if step.Status == "" {
			rows[i].Status = "waiting"
		}
	}
	if !a.json() {
		a.notef("Run %s is %s", b.V.ID, b.V.Status)
	}
	return a.printRows(b, rows)
}
