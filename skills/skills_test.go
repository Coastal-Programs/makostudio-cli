package skills

import (
	"encoding/json"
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

// Agents copy the example workflow, so its wires have to join steps that are there.
func TestSkillWorkflowExample(t *testing.T) {
	raw, err := fs.ReadFile(Files(), "references/building-workflows.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(string(raw), "```json\n")
	block, _, _ := strings.Cut(rest, "```")
	var flow struct {
		Nodes []struct{ ID, Type string }
		Edges []struct{ Source, SourceHandle, Target, TargetHandle string }
	}
	if err := json.Unmarshal([]byte(block), &flow); err != nil {
		t.Fatal(err)
	}
	ids, lists := map[string]bool{}, 0
	for _, n := range flow.Nodes {
		ids[n.ID] = true
		if n.Type == "iterator" {
			lists++
		}
	}
	if lists != 1 || len(flow.Edges) == 0 {
		t.Errorf("%d lists and %d wires", lists, len(flow.Edges))
	}
	for _, e := range flow.Edges {
		if !ids[e.Source] || !ids[e.Target] || e.SourceHandle == "" || e.TargetHandle == "" {
			t.Errorf("broken wire: %+v", e)
		}
	}
}

// The photo example replaces the picture step, and the app only reads /api/ addresses there.
func TestSkillWorkflowPhotoExample(t *testing.T) {
	raw, err := fs.ReadFile(Files(), "references/building-workflows.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(string(raw), "## Their own photo or clip")
	_, rest, _ = strings.Cut(rest, "```json\n")
	block, _, _ := strings.Cut(rest, "```")
	var part struct {
		Nodes []struct {
			ID, Type string
			Data     struct{ FileType, ImageURL string }
		}
		Edges []struct{ Source, SourceHandle, TargetHandle string }
	}
	if err := json.Unmarshal([]byte(block), &part); err != nil {
		t.Fatal(err)
	}
	if len(part.Nodes) != 1 || part.Nodes[0].Type != "file" || part.Nodes[0].Data.FileType != "image" ||
		!strings.HasPrefix(part.Nodes[0].Data.ImageURL, "/api/media/images/") {
		t.Fatalf("not a photo step: %+v", part.Nodes)
	}
	for _, e := range part.Edges {
		if e.Source == part.Nodes[0].ID && e.SourceHandle == "image" && e.TargetHandle == "firstFrame" {
			return
		}
	}
	t.Error("the photo isn't wired in as the first frame")
}
