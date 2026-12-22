package output

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

type item struct {
	Name string         `json:"name"`
	Size int            `json:"size"`
	Tags []string       `json:"tags,omitempty"`
	Meta map[string]int `json:"meta,omitempty"`
}

func render(t *testing.T, data any, f Format) string {
	t.Helper()
	var b bytes.Buffer
	if err := Print(&b, data, f); err != nil {
		t.Fatalf("Print: %v", err)
	}
	return b.String()
}

func TestPrintJSONKeepsLinksReadable(t *testing.T) {
	got := render(t, map[string]string{"url": "https://x.test/?a=1&b=2"}, FormatJSON)
	if got != `{"url":"https://x.test/?a=1&b=2"}`+"\n" {
		t.Errorf("got %q", got)
	}
}

func TestPrintRejectsUnknownFormat(t *testing.T) {
	var b bytes.Buffer
	err := Print(&b, item{}, "yaml")
	if err == nil || !strings.Contains(err.Error(), "json, text, table, csv") {
		t.Errorf("err = %v", err)
	}
	if b.Len() != 0 {
		t.Errorf("wrote %q", b.String())
	}
}

func TestParseFormatIgnoresCase(t *testing.T) {
	for in, want := range map[string]Format{"JSON": FormatJSON, "Text": FormatText, "Table": FormatTable, "csv": FormatCSV} {
		if got, err := ParseFormat(in); err != nil || got != want {
			t.Errorf("ParseFormat(%q) = %q, %v", in, got, err)
		}
	}
}

func TestPrintText(t *testing.T) {
	got := render(t, []item{{Name: "a", Size: 1, Tags: []string{"t"}}, {Name: "b", Size: 2}}, FormatText)
	want := "name: a\nsize: 1\ntags: [\"t\"]\n\nname: b\nsize: 2\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPrintTable(t *testing.T) {
	long := strings.Split(strings.Repeat("item ", 30), " ")
	got := render(t, []item{{Name: "a\tb\nc", Size: 1, Tags: long}, {Name: "d", Size: 2}}, FormatTable)
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("want header and 2 rows, got %q", got)
	}
	if f := strings.Fields(lines[0]); !reflect.DeepEqual(f, []string{"NAME", "SIZE", "TAGS"}) {
		t.Errorf("header %q", f)
	}
	if !strings.HasPrefix(lines[1], "a b c") || !strings.HasSuffix(lines[1], "…") {
		t.Errorf("row %q", lines[1])
	}
}

func TestPrintEmptyListWritesNothingInTableAndCSV(t *testing.T) {
	for _, f := range []Format{FormatTable, FormatCSV} {
		if got := render(t, []item{}, f); got != "" {
			t.Errorf("%s: got %q", f, got)
		}
	}
}

func TestPrintCSV(t *testing.T) {
	got := render(t, []item{{Name: `x, "y"`, Size: 1}, {Name: "z", Size: 2, Meta: map[string]int{"k": 1}}}, FormatCSV)
	recs, err := csv.NewReader(strings.NewReader(got)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"name", "size", "meta"}, {`x, "y"`, "1", ""}, {"z", "2", `{"k":1}`}}
	if !reflect.DeepEqual(recs, want) {
		t.Errorf("got %q", recs)
	}
}

func TestTerminalEscapeCodesAreRemoved(t *testing.T) {
	for _, f := range []Format{FormatText, FormatTable} {
		if got := render(t, item{Name: "\x1b[31mred"}, f); strings.Contains(got, "\x1b") {
			t.Errorf("%s: escape code kept in %q", f, got)
		}
	}
}

func TestPrintErrorShape(t *testing.T) {
	var b bytes.Buffer
	no := false
	if err := PrintError(&b, Failure{Error: "nope", Code: "TOKEN_SCOPE", Status: 403, Retryable: &no}); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"error": "nope", "code": "TOKEN_SCOPE", "status": 403.0, "retryable": false}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}
