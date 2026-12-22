package commands

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jakeschepis/makostudio-cli/internal/mako"
	"github.com/spf13/cobra"
)

// NewModelsCmd lists the models Mako Studio offers.
func NewModelsCmd(a *App) *cobra.Command {
	var kind string
	cmd := &cobra.Command{
		Use:   "models",
		Short: "List models with their settings and prices",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.connect(cmd.Context())
			if err != nil {
				return err
			}
			all, err := c.Models(cmd.Context())
			if err != nil {
				return err
			}
			models := make([]mako.Model, 0, len(all))
			var kinds []string
			for _, m := range all {
				if !slices.Contains(kinds, m.Kind) {
					kinds = append(kinds, m.Kind)
				}
				if kind == "" || strings.EqualFold(m.Kind, kind) {
					models = append(models, m)
				}
			}
			if kind != "" && len(models) == 0 {
				return fmt.Errorf("no %q models. Kinds: %s", kind, strings.Join(kinds, ", "))
			}
			return a.print(models)
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "", "Only show one kind, such as image or video")
	return cmd
}
