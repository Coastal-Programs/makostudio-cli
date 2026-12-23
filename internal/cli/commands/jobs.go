package commands

import (
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/Coastal-Programs/makostudio-cli/internal/common/config"
	"github.com/Coastal-Programs/makostudio-cli/internal/mako"
	"github.com/spf13/cobra"
)

// NewJobsCmd groups the job commands.
func NewJobsCmd(a *App) *cobra.Command {
	return newGroup("jobs", "Follow what you are making",
		newJobsListCmd(a), newJobsGetCmd(a), newJobsWaitCmd(a), newJobsResumeCmd(a))
}

func newJobsListCmd(a *App) *cobra.Command {
	var limit int
	var cursor string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List your jobs, newest first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			q := url.Values{"limit": {strconv.Itoa(limit)}}
			if cursor != "" {
				q.Set("cursor", cursor)
			}
			page, err := c.Jobs(cmd.Context(), q)
			if err != nil {
				return err
			}
			if !a.json() && page.HasMore && page.NextCursor != nil {
				a.notef("There are more. Add --cursor %s", *page.NextCursor)
			}
			rows := make([]jobRow, len(page.Data))
			for i, j := range page.Data {
				rows[i] = newJobRow(j.V)
			}
			return a.printRows(page, rows)
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 20, "Jobs per page, up to 100")
	cmd.Flags().StringVar(&cursor, "cursor", "", "Continue from nextCursor of an earlier page")
	return cmd
}

func newJobsGetCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "Show one job as it is now",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			job, err := c.Job(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.printJob(job, nil)
		},
	}
}

func newJobsWaitCmd(a *App) *cobra.Command {
	var o waitOpts
	cmd := &cobra.Command{
		Use:   "wait <id>...",
		Short: "Wait for jobs to finish",
		Long: `Wait for jobs to finish. It only looks, so it is always safe to run again.

One job prints that job. Several print a list, and one that fails doesn't stop the rest.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := o.prepare(); err != nil {
				return err
			}
			s, err := a.open(cmd.Context())
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if len(args) > 1 {
				return a.awaitAll(ctx, s, args, o.out)
			}
			job, err := s.Job(ctx, args[0])
			if err != nil {
				return err
			}
			if job, err = a.await(ctx, s, job); err != nil {
				return err
			}
			return a.printFinished(ctx, s, job, o.out)
		},
	}
	o.flags(cmd, false)
	return cmd
}

func newJobsResumeCmd(a *App) *cobra.Command {
	var o waitOpts
	var discard bool
	cmd := &cobra.Command{
		Use:   "resume [run]",
		Short: "Pick up a run whose answer got lost, without paying twice",
		Long: `Pick up a run whose answer got lost, for example when the connection dropped.

If Mako Studio already has the run, this finds it. If the run never arrived, this starts it, at
the price you agreed to. Without a run, it lists the ones that never got an answer.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := o.prepare(); err != nil {
				return err
			}
			ctx := cmd.Context()
			s, err := a.open(ctx)
			if err != nil {
				// This try sent nothing, but the first one may have been paid for.
				if len(args) == 1 && !discard && ExitCode(err) == ExitUnavailable && isSavedRun(args[0]) {
					return a.stillLost(args[0], err)
				}
				return err
			}
			runs, err := a.lostRuns(s)
			if err != nil {
				return err
			}
			if len(args) == 0 {
				if discard {
					return usagef("say which run to discard")
				}
				return a.printRuns(runs)
			}
			i := slices.IndexFunc(runs, func(r config.Run) bool { return r.ID == args[0] })
			if i < 0 {
				return failf(ExitNotFound, "no run %s is waiting in %s. See: mako jobs resume, or mako jobs list", mako.Redact(args[0]), s.me.Workspace.Name)
			}
			run := runs[i]
			if discard {
				if err = run.Delete(); err != nil {
					return err
				}
				return a.printRuns(slices.Delete(runs, i, i+1))
			}
			// Kept until there is a job: any refusal here may be about the token or
			// billing, and says nothing about the first try.
			job, err := s.Submit(ctx, run.Kind, run.Input, run.ID)
			if err != nil {
				if !refused(err) {
					err = a.stillLost(run.ID, err)
				}
				return err
			}
			_ = run.Delete()
			return a.finish(ctx, s, job, o)
		},
	}
	o.flags(cmd, true)
	cmd.Flags().BoolVar(&discard, "discard", false, "Forget the run instead. This doesn't stop it if it did start")
	return cmd
}

func isSavedRun(id string) bool {
	runs, _ := config.Runs()
	return slices.ContainsFunc(runs, func(r config.Run) bool { return r.ID == id })
}

// stillLost is for a resume that didn't find out how the first try went.
func (a *App) stillLost(runID string, err error) error {
	a.notef("Still no clear answer, so it may have started. The run is kept. Try again without paying twice: mako jobs resume %s", runID)
	return withExit(ExitUnknown, "", err)
}

func (a *App) printRuns(runs []config.Run) error {
	type row struct {
		Run     string `json:"run"`
		Kind    string `json:"kind"`
		Created string `json:"created"`
	}
	rows := make([]row, len(runs))
	for i, r := range runs {
		rows[i] = row{r.ID, r.Kind, r.CreatedAt.Format(time.RFC3339)}
	}
	return a.print(rows)
}
