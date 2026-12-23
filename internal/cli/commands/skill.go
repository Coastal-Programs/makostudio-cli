package commands

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Coastal-Programs/makostudio-cli/skills"
	"github.com/spf13/cobra"
)

const (
	agentClaude = "claude"
	agentCodex  = "codex"
)

// NewSkillCmd groups the commands for the skill that teaches agents to use mako.
func NewSkillCmd(a *App) *cobra.Command {
	return newGroup("skill", "Teach Claude or another agent to use mako", newSkillInstallCmd(a))
}

func newSkillInstallCmd(a *App) *cobra.Command {
	var agent string
	var project, yes bool
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Save the skill where your agent looks for it",
		Long: `Save the skill that teaches an agent to use mako, and print where it is. Run it again after
you update mako.

Claude Code reads ~/.claude/skills. Codex and others read ~/.agents/skills.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := oneOf("agent", agent, agentClaude, agentCodex); err != nil {
				return err
			}
			c, err := findSkill(agent, project)
			if err != nil {
				return err
			}
			status := "unchanged"
			switch c.state {
			case skillMissing:
				status = "installed"
			case skillDiffers:
				status = "updated"
				question := fmt.Sprintf("%s has a different copy of this skill. Replace it? Your own changes to it will be lost.", c.dir)
				if err = a.confirm(cmd.Context(), yes, question); err != nil {
					return err
				}
			}
			if c.state != skillCurrent {
				if err = c.write(); err != nil {
					return err
				}
			}
			return a.print(struct {
				Status string `json:"status"`
				Path   string `json:"path"`
			}{status, filepath.Join(c.dir, "SKILL.md")})
		},
	}
	cmd.Flags().StringVar(&agent, "agent", agentClaude, "Agent to install it for: claude or codex")
	cmd.Flags().BoolVar(&project, "project", false, "Save it in the current folder, only for this project")
	yesFlag(cmd, &yes)
	return cmd
}

type skillState int

const (
	skillMissing skillState = iota
	skillCurrent
	skillDiffers
)

// skillCopy is where the skill is, or would be, for one agent.
type skillCopy struct {
	dir     string
	command string // installs this copy
	state   skillState
}

func findSkill(agent string, project bool) (skillCopy, error) {
	c := skillCopy{command: "mako skill install"}
	folder := ".claude"
	if agent == agentCodex {
		folder = ".agents"
		c.command += " --agent " + agentCodex
	}
	base, err := os.UserHomeDir()
	if project {
		c.command += " --project"
		base, err = os.Getwd()
	}
	if err != nil {
		return c, fmt.Errorf("finding the folder for the skill: %w", err)
	}
	c.dir = filepath.Join(base, folder, "skills", skills.Name)
	if project { // the folders come with the project, so they may not be the user's own
		for _, dir := range []string{filepath.Join(base, folder), filepath.Join(base, folder, "skills")} {
			if _, err = realPath(dir); err != nil {
				return c, err
			}
		}
	}
	c.state, err = c.compare()
	return c, err
}

// realPath reports whether path exists, and refuses links, which could lead a write
// somewhere else.
func realPath(path string) (bool, error) {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("looking for the skill: %w", err)
	case info.Mode()&fs.ModeSymlink != 0:
		return false, failf(ExitConflict, "%s is a link, so it was left alone. Remove the link first", path)
	}
	return true, nil
}

// each calls do for every file and folder of the skill, with its place in c.dir.
func (c skillCopy) each(do func(path string, want []byte, isDir bool) error) error {
	files := skills.Files()
	return fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		path := filepath.Join(c.dir, filepath.FromSlash(name))
		if d.IsDir() {
			return do(path, nil, true)
		}
		want, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		return do(path, want, false)
	})
}

func (c skillCopy) compare() (skillState, error) {
	if exists, err := realPath(c.dir); err != nil || !exists {
		return skillMissing, err
	}
	state := skillCurrent
	err := c.each(func(path string, want []byte, isDir bool) error {
		found, err := realPath(path)
		if err != nil {
			return err
		}
		if !found {
			state = skillDiffers
			return nil
		}
		if isDir {
			return nil
		}
		have, err := os.ReadFile(path) //nolint:gosec // G304: our own file names in the agent's folder
		if err != nil {
			return fmt.Errorf("reading the skill: %w", err)
		}
		if !bytes.Equal(have, want) {
			state = skillDiffers
		}
		return nil
	})
	return state, err
}

// write saves the skill's own files and leaves any others in the folder.
func (c skillCopy) write() error {
	err := c.each(func(path string, want []byte, isDir bool) error {
		if isDir {
			return os.MkdirAll(path, 0o750)
		}
		return os.WriteFile(path, want, 0o600)
	})
	if err != nil {
		return fmt.Errorf("saving the skill: %w", err)
	}
	return nil
}

// installedSkills finds every copy an agent could be using here.
func installedSkills() []skillCopy {
	var found []skillCopy
	seen := map[string]bool{}
	for _, project := range []bool{false, true} {
		for _, agent := range []string{agentClaude, agentCodex} {
			// Problems only matter when installing. In the home folder both places are the same.
			c, err := findSkill(agent, project)
			if err == nil && c.state != skillMissing && !seen[c.dir] {
				seen[c.dir] = true
				found = append(found, c)
			}
		}
	}
	return found
}

// skillCheck is for doctor. It is nil when no agent has the skill.
func skillCheck() []check {
	copies := installedSkills()
	if len(copies) == 0 {
		return nil
	}
	var old []string
	for _, c := range copies {
		if c.state == skillDiffers {
			old = append(old, fmt.Sprintf("%s isn't the skill from this version of mako. Run: %s", c.dir, c.command))
		}
	}
	if len(old) > 0 {
		return []check{{"skill", statusWarn, strings.Join(old, ". ")}}
	}
	return []check{{"skill", statusOK, "Up to date"}}
}
