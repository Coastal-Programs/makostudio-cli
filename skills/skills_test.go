package skills

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// The limits are from https://agentskills.io/specification.
func TestSkillFollowsTheStandard(t *testing.T) {
	raw, err := fs.ReadFile(Files(), "SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	front, body, ok := strings.Cut(strings.TrimPrefix(string(raw), "---\n"), "\n---\n")
	if !ok || !strings.HasPrefix(string(raw), "---\n") {
		t.Fatal("no frontmatter")
	}
	fields := map[string]string{}
	for line := range strings.Lines(front) {
		key, value, found := strings.Cut(strings.TrimSpace(line), ": ")
		// Plain YAML text can't hold these, and there is no YAML parser here to catch it.
		if !found || strings.Contains(value, ": ") || strings.Contains(value, " #") || strings.ContainsAny(value[:1], "\"'[{&*!|>%@`") {
			t.Errorf("not plain YAML: %s", line)
		}
		fields[key] = value
	}
	if fields["name"] != Name || len(Name) > 64 || !regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`).MatchString(Name) {
		t.Errorf("name %q", fields["name"])
	}
	if n := len(fields["description"]); n == 0 || n > 1024 {
		t.Errorf("the description has %d characters", n)
	}
	if n := len(fields["compatibility"]); n > 500 {
		t.Errorf("compatibility has %d characters", n)
	}
	if n := strings.Count(body, "\n"); n >= 500 {
		t.Errorf("%d lines", n)
	}
}

func TestSkillLinksWork(t *testing.T) {
	link := regexp.MustCompile(`\]\(([^)#]+)\)`)
	err := fs.WalkDir(Files(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		text, err := fs.ReadFile(Files(), name)
		if err != nil {
			return err
		}
		dir := strings.TrimSuffix(name, d.Name())
		for _, m := range link.FindAllStringSubmatch(string(text), -1) {
			if _, err := fs.Stat(Files(), dir+m[1]); err != nil {
				t.Errorf("%s links to %s: %v", name, m[1], err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
