// Package cli builds the mako command.
package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/Coastal-Programs/makostudio-cli/internal/cli/commands"
	"github.com/Coastal-Programs/makostudio-cli/internal/mako"
	"github.com/Coastal-Programs/makostudio-cli/pkg/output"
	"github.com/spf13/cobra"
)

// Execute runs the command line in args and reports any failure on a.Err.
func Execute(ctx context.Context, a *commands.App, args []string) error {
	root := newRootCmd(a)
	root.SetArgs(args)
	root.SetIn(a.In)
	root.SetOut(a.Out)
	root.SetErr(a.Err)
	started := false
	eachCommand(root, func(cmd *cobra.Command) {
		if run := cmd.RunE; run != nil {
			cmd.RunE = func(cmd *cobra.Command, args []string) error {
				started = true
				return run(cmd, args)
			}
		}
	})
	err := root.ExecuteContext(ctx)
	if err != nil && !started {
		err = commands.Usage(err) // Cobra refused the command line
	}
	if err != nil {
		_ = output.PrintError(a.Err, failure(err))
	}
	return err
}

func eachCommand(cmd *cobra.Command, do func(*cobra.Command)) {
	do(cmd)
	for _, sub := range cmd.Commands() {
		eachCommand(sub, do)
	}
}

func failure(err error) output.Failure {
	if errors.Is(err, context.Canceled) {
		return output.Failure{Error: "stopped"}
	}
	f := output.Failure{Error: commands.ErrorMessage(err), Code: commands.ErrorCode(err)}
	var ae *mako.APIError
	if errors.As(err, &ae) {
		f.Status, f.Retryable, f.RequestID = ae.Status, ae.Retryable, ae.RequestID
	}
	if commands.ExitCode(err) == commands.ExitUnknown || f.Code == commands.CodeSave {
		f.Retryable = new(bool) // whatever the server said, running it again could pay or save twice
	}
	return f
}

func newRootCmd(a *commands.App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mako",
		Short: "Mako Studio from the command line",
		Long: `mako works with Mako Studio from a terminal, a script or an AI agent.

Results are JSON on stdout. Errors are JSON on stderr, with a non-zero exit code.`,
		Version:       a.Version,
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(*cobra.Command, []string) error {
			f, err := output.ParseFormat(a.Format)
			if err != nil {
				return fmt.Errorf("--output: %w", err)
			}
			a.Format = string(f)
			return nil
		},
	}
	cmd.PersistentFlags().StringVarP(&a.Format, "output", "o", "json", "Output format: json, text, table, csv")
	cmd.PersistentFlags().StringVarP(&a.Workspace, "workspace", "w", "", "Saved workspace to use, by name or ID")
	_ = cmd.RegisterFlagCompletionFunc("output", cobra.FixedCompletions(
		[]string{"json", "text", "table", "csv"}, cobra.ShellCompDirectiveNoFileComp))

	cmd.AddCommand(
		commands.NewAuthCmd(a),
		commands.NewDoctorCmd(a),
		commands.NewModelsCmd(a),
		commands.NewImageCmd(a),
		commands.NewVideoCmd(a),
		commands.NewVoiceoverCmd(a),
		commands.NewTalkCmd(a),
		commands.NewWorkflowsCmd(a),
		commands.NewJobsCmd(a),
		commands.NewAssetsCmd(a),
		commands.NewCharactersCmd(a),
		commands.NewProductsCmd(a),
		commands.NewPromptsCmd(a),
		commands.NewQuotesCmd(a),
		commands.NewSkillCmd(a),
		commands.NewCommandsCmd(a),
		commands.NewVersionCmd(a),
	)
	eachCommand(cmd, commands.AddExamples)
	cmd.SetVersionTemplate("{{.Name}} {{.Version}}\n")
	return cmd
}
