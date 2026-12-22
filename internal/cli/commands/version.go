package commands

import (
	"runtime"

	"github.com/spf13/cobra"
)

// NewVersionCmd prints the version.
func NewVersionCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Show the version",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return a.print(map[string]string{"version": a.Version, "platform": runtime.GOOS + "/" + runtime.GOARCH})
		},
	}
}
