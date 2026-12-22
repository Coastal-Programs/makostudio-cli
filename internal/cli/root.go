// Package cli builds the mako command.
package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/jakeschepis/makostudio-cli/internal/cli/commands"
	"github.com/jakeschepis/makostudio-cli/internal/mako"
	"github.com/jakeschepis/makostudio-cli/pkg/output"
	"github.com/spf13/cobra"
)

// Execute runs the command line in args and reports any failure on a.Err.
func Execute(ctx context.Context, a *commands.App, args []string) error {
	root := newRootCmd(a)
	root.SetArgs(args)
	root.SetIn(a.In)
	root.SetOut(a.Out)
	root.SetErr(a.Err)
	err := root.ExecuteContext(ctx)
	if err != nil {
		_ = output.PrintError(a.Err, failure(err))
	}
	return err
}

func failure(err error) output.Failure {
	if errors.Is(err, context.Canceled) {
		return output.Failure{Error: "stopped"}
	}
	f := output.Failure{Error: commands.ErrorMessage(err)}
	var ae *mako.APIError
	if errors.As(err, &ae) {
		f.Code, f.Status, f.Retryable, f.RequestID = ae.Code, ae.Status, ae.Retryable, ae.RequestID
	}
	return f
}

func newRootCmd(a *commands.App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mako",
		Short: "Mako Studio from the command line",
		Long: `mako works with Mako Studio from a terminal, a script or an AI agent.

Results are JSON on stdout. Errors are JSON on stderr, with a non-zero exit code.`,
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
		commands.NewVersionCmd(a),
	)
	return cmd
}
