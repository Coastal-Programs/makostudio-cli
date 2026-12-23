package commands

import (
	"slices"
	"strings"

	"github.com/Coastal-Programs/makostudio-cli/internal/mako"
	"github.com/spf13/cobra"
)

// NewModelsCmd lists the models Mako Studio offers.
func NewModelsCmd(a *App) *cobra.Command {
	var kind string
	cmd := &cobra.Command{
		Use:   "models [id]",
		Short: "List models with their settings and prices, or show one",
		Long: `List models, or show the one with this ID. JSON has every setting, limit and price; the other
formats only a summary.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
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
				return usagef("no %q models. Kinds: %s", kind, strings.Join(kinds, ", "))
			}
			if len(args) == 1 {
				if models, err = oneModel(models, args[0]); err != nil {
					return err
				}
			}
			type row struct {
				Kind   string `json:"kind"`
				ID     string `json:"id"`
				Name   string `json:"name"`
				Legacy bool   `json:"legacy"`
				Priced bool   `json:"priceListed"`
			}
			rows := make([]row, len(models))
			for i, m := range models {
				rows[i] = row{m.Kind, m.ID, m.Name, m.Legacy, m.Priced}
			}
			if len(args) == 1 {
				return a.printRows(models[0], rows[0])
			}
			return a.printRows(models, rows)
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "", "Only show one kind, such as image or video")
	return cmd
}

// oneModel keeps only the model with this ID. Different kinds can use the same ID.
func oneModel(models []mako.Model, id string) ([]mako.Model, error) {
	var found []mako.Model
	var kinds []string
	for _, m := range models {
		if m.ID == id {
			found = append(found, m)
			kinds = append(kinds, m.Kind)
		}
	}
	switch len(found) {
	case 0:
		return nil, failf(ExitNotFound, "there is no model %q. See: mako models -o table", mako.Redact(id))
	case 1:
		return found, nil
	}
	return nil, usagef("more than one model has the ID %q. Add --kind: %s", id, strings.Join(kinds, " or "))
}
