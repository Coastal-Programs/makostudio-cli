package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Coastal-Programs/makostudio-cli/internal/cli/commands"
	"github.com/spf13/cobra"
)

var (
	shellWord  = regexp.MustCompile(`(?:"[^"]*"|'[^']*'|<[a-z][a-z-]*>|[^\s"'<>])+|[<>]`)
	inlineCode = regexp.MustCompile("`(mako [^`]+)`")
)

// checkCommand runs one documented line as far as Cobra checks it. Text between
// words often shortens a command, so complete is only for lines meant to be run.
func checkCommand(line string, complete bool) error {
	words := shellWord.FindAllString(line, -1)
	var args []string
	for _, w := range words[1:] {
		if w == ">" || w == "<" || w == "|" || w == "&&" || strings.HasPrefix(w, "#") {
			break
		}
		args = append(args, strings.Trim(w, `"'`))
	}
	root := newRootCmd(&commands.App{Out: io.Discard, Err: io.Discard})
	root.InitDefaultVersionFlag()
	cmd, rest, err := root.Find(args)
	if err != nil {
		return err
	}
	cmd.InitDefaultHelpFlag()
	if err = cmd.ParseFlags(rest); err != nil {
		return err
	}
	if left := cmd.Flags().Args(); complete || cmd.HasSubCommands() && len(left) > 0 {
		if err = cmd.ValidateArgs(left); err != nil {
			return err
		}
	}
	if complete {
		return cmd.ValidateRequiredFlags()
	}
	return nil
}

func TestCheckCommandFindsMistakes(t *testing.T) {
	for _, line := range []string{
		"mako imagine", "mako jobs wiat <id>", "mako image --size 2", "mako jobs get", "mako image --count two",
		"mako talk --quote hi", "mako video edit cut x",
	} {
		if checkCommand(line, true) == nil {
			t.Errorf("%s passed", line)
		}
	}
	if err := checkCommand("mako jobs resume", false); err != nil {
		t.Error(err)
	}
}

// Every command in the docs has to exist, with those flags.
func TestDocumentedCommandsWork(t *testing.T) {
	files, err := filepath.Glob("../../skills/*/references/*.md")
	if err != nil {
		t.Fatal(err)
	}
	skills, _ := filepath.Glob("../../skills/*/SKILL.md")
	for _, name := range append(append(files, skills...), "../../README.md") {
		text, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		found, fenced := 0, false
		for i, line := range strings.Split(string(text), "\n") {
			at := fmt.Sprintf("%s:%d", name, i+1)
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "```") {
				fenced = !fenced
				continue
			}
			if fenced {
				if strings.HasPrefix(line, "mako ") {
					found++
					if err := checkCommand(line, true); err != nil {
						t.Errorf("%s: %s: %v", at, line, err)
					}
				}
				continue
			}
			for _, m := range inlineCode.FindAllStringSubmatch(line, -1) {
				found++
				if err := checkCommand(m[1], false); err != nil {
					t.Errorf("%s: %s: %v", at, m[1], err)
				}
			}
		}
		if found == 0 {
			t.Errorf("%s has no commands", name)
		}
	}
}

func TestExamples(t *testing.T) {
	eachCommand(newRootCmd(&commands.App{Out: io.Discard, Err: io.Discard}), func(cmd *cobra.Command) {
		lines := commands.Examples(cmd)
		if strings.ContainsAny(cmd.Use, "<[") && len(lines) == 0 {
			t.Errorf("%s has no example", cmd.CommandPath())
		}
		for _, line := range lines {
			if !strings.HasPrefix(line, cmd.CommandPath()) {
				t.Errorf("%s has an example of something else: %s", cmd.CommandPath(), line)
			}
			if err := checkCommand(line, true); err != nil {
				t.Errorf("%s: %v", line, err)
			}
		}
	})
}
