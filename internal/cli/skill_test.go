package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Coastal-Programs/makostudio-cli/internal/cli/commands"
	"github.com/Coastal-Programs/makostudio-cli/skills"
)

func (h *harness) install(args ...string) (status, path string) {
	h.t.Helper()
	var got struct{ Status, Path string }
	if err := json.Unmarshal([]byte(h.mustRun("", append([]string{"skill", "install"}, args...)...)), &got); err != nil {
		h.t.Fatal(err)
	}
	return got.Status, got.Path
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSkillInstall(t *testing.T) {
	h := newHarness(t)
	status, path := h.install()
	want := filepath.Join(h.home, ".claude", "skills", skills.Name, "SKILL.md")
	if status != "installed" || path != want || !strings.HasPrefix(read(t, path), "---\nname: "+skills.Name) {
		t.Fatalf("%s %s", status, path)
	}
	dir := filepath.Dir(path)
	for _, name := range []string{"library.md", "workflows.md", "errors.md"} {
		read(t, filepath.Join(dir, "references", name))
	}
	if status, _ = h.install(); status != "unchanged" {
		t.Errorf("again: %s", status)
	}

	own := filepath.Join(dir, "notes.md")
	write(t, own, "mine")
	if status, _ = h.install(); status != "unchanged" {
		t.Errorf("with another file: %s", status)
	}
	write(t, path, "edited")
	if exit, f := h.exit("skill", "install"); exit != commands.ExitConfirm || !strings.Contains(f.Error, "different copy") {
		t.Errorf("exit %d, %+v", exit, f)
	}
	h.tty = true
	if _, _, err := h.run("n\n", "skill", "install"); err == nil || read(t, path) != "edited" {
		t.Errorf("replaced after a no: %v", err)
	}
	if status, _ = h.install("--yes"); status != "updated" || read(t, path) == "edited" || read(t, own) != "mine" {
		t.Errorf("replacing: %s", status)
	}
}

func TestSkillInstallPlaces(t *testing.T) {
	h := newHarness(t)
	project := t.TempDir()
	t.Chdir(project)
	project, err := os.Getwd() // macOS puts temporary folders behind a link
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		dir  string
	}{
		{[]string{"--agent", "codex"}, filepath.Join(h.home, ".agents")},
		{[]string{"--project"}, filepath.Join(project, ".claude")},
		{[]string{"--project", "--agent", "codex"}, filepath.Join(project, ".agents")},
	} {
		if _, path := h.install(c.args...); path != filepath.Join(c.dir, "skills", skills.Name, "SKILL.md") {
			t.Errorf("%v: %s", c.args, path)
		}
	}
	if exit, _ := h.exit("skill", "install", "--agent", "other"); exit != commands.ExitUsage {
		t.Errorf("unknown agent: exit %d", exit)
	}
}

func TestSkillInstallRefusesLinks(t *testing.T) {
	outside := t.TempDir()
	name := filepath.Join(outside, "SKILL.md")
	write(t, name, "someone else's")
	for _, c := range []struct {
		link    string // from the base folder
		project bool
	}{
		{".claude/skills/" + skills.Name, false},
		{".claude/skills/" + skills.Name + "/SKILL.md", false},
		{".claude/skills/" + skills.Name + "/references", false},
		{".claude", true},
		{".claude/skills", true},
	} {
		h := newHarness(t)
		base, args := h.home, []string{"skill", "install", "--yes"}
		if c.project {
			base = t.TempDir()
			t.Chdir(base)
			args = append(args, "--project")
		}
		link, target := filepath.Join(base, c.link), outside
		if strings.HasSuffix(c.link, ".md") {
			target = name
		}
		if err := os.MkdirAll(filepath.Dir(link), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Skip(err) // Windows needs a permission for this
		}
		if exit, f := h.exit(args...); exit != commands.ExitConflict || !strings.Contains(f.Error, "is a link") {
			t.Errorf("%s: exit %d, %+v", c.link, exit, f)
		}
	}
	if files, _ := os.ReadDir(outside); len(files) != 1 || read(t, name) != "someone else's" {
		t.Error("wrote through a link")
	}
}

func TestDoctorChecksTheSkill(t *testing.T) {
	h := assetHarness(t)
	if out := h.mustRun("", "doctor"); strings.Contains(out, `"skill"`) {
		t.Errorf("not installed: %s", out)
	}
	_, path := h.install("--agent", "codex")
	if out := h.mustRun("", "doctor"); !strings.Contains(out, `{"check":"skill","status":"ok"`) {
		t.Errorf("up to date: %s", out)
	}
	write(t, path, "old")
	if out := h.mustRun("", "doctor"); !strings.Contains(out, `{"check":"skill","status":"warn"`) || !strings.Contains(out, "Run: mako skill install --agent codex") {
		t.Errorf("out of date: %s", out)
	}
}

func TestLoginMentionsTheSkill(t *testing.T) {
	h := newHarness(t)
	for _, installed := range []bool{false, true} {
		if installed {
			h.install()
		}
		h.browserLogin(approved(tokenA))
		_, errOut, err := h.run("", "auth", "login")
		if err != nil || strings.Contains(errOut, "mako skill install") == installed {
			t.Errorf("installed %v: %v, %s", installed, err, errOut)
		}
	}
}
