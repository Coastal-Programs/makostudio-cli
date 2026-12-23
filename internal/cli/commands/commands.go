package commands

import (
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type flagInfo struct {
	Name        string `json:"name"`
	Short       string `json:"short,omitempty"`
	Type        string `json:"type"`
	Default     string `json:"default,omitempty"`
	Required    bool   `json:"required,omitempty"`
	Description string `json:"description"`
}

type commandInfo struct {
	Command     string     `json:"command"`
	Usage       string     `json:"usage"`
	Description string     `json:"description"`
	Flags       []flagInfo `json:"flags,omitempty"`
	Examples    []string   `json:"examples,omitempty"`
}

// NewCommandsCmd lists every command, so an agent can learn them in one call.
func NewCommandsCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "commands",
		Short: "List every command, flag and example as JSON",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			type row struct {
				Command     string `json:"command"`
				Description string `json:"description"`
			}
			root := cmd.Root()
			all := describeCommands(root)
			rows := make([]row, len(all))
			for i, c := range all {
				rows[i] = row{c.Command, c.Description}
			}
			return a.printRows(struct {
				GlobalFlags []flagInfo    `json:"globalFlags"`
				Commands    []commandInfo `json:"commands"`
			}{describeFlags(root.PersistentFlags()), all}, rows)
		},
	}
}

func describeCommands(parent *cobra.Command) []commandInfo {
	var all []commandInfo
	for _, cmd := range parent.Commands() {
		// Cobra adds these two itself.
		if cmd.Hidden || cmd.Name() == "help" || cmd.Name() == "completion" {
			continue
		}
		// A group only shows help. mako video is a command and a group.
		if !cmd.HasSubCommands() || cmd.HasLocalFlags() {
			all = append(all, commandInfo{
				cmd.CommandPath(), cmd.UseLine(), cmd.Short, describeFlags(cmd.LocalNonPersistentFlags()), Examples(cmd),
			})
		}
		all = append(all, describeCommands(cmd)...)
	}
	return all
}

// Examples are the example lines of cmd.
func Examples(cmd *cobra.Command) []string {
	var lines []string
	for line := range strings.Lines(cmd.Example) {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func describeFlags(set *pflag.FlagSet) []flagInfo {
	var flags []flagInfo
	set.VisitAll(func(f *pflag.Flag) {
		if f.Hidden || f.Name == "help" || f.Name == "version" {
			return
		}
		info := flagInfo{
			Name: "--" + f.Name, Type: f.Value.Type(), Description: f.Usage,
			Required: slices.Contains(f.Annotations[cobra.BashCompOneRequiredFlag], "true"),
		}
		if f.Shorthand != "" {
			info.Short = "-" + f.Shorthand
		}
		if !slices.Contains([]string{"false", "0", "[]"}, f.DefValue) {
			info.Default = f.DefValue
		}
		flags = append(flags, info)
	})
	return flags
}
