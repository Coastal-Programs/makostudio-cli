// Package output renders command results as json, text, table or csv.
package output

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"unicode"
	"unicode/utf8"
)

// Format selects the output encoding used by Print.
type Format string

// Supported output formats. JSON is the default; text is human-readable
// key/value output; table aligns fields into columns; csv emits RFC 4180 CSV.
const (
	FormatJSON  Format = "json"
	FormatText  Format = "text"
	FormatTable Format = "table"
	FormatCSV   Format = "csv"
)

// Formats lists every supported format in display order.
var Formats = []Format{FormatJSON, FormatText, FormatTable, FormatCSV}

// tableCellMaxRunes caps the width of nested (object/array) values in table cells.
const tableCellMaxRunes = 40

// ParseFormat converts s (case-insensitive, surrounding whitespace ignored)
// into a Format, or returns an error listing the valid formats.
func ParseFormat(s string) (Format, error) {
	f := Format(strings.ToLower(strings.TrimSpace(s)))
	for _, valid := range Formats {
		if f == valid {
			return f, nil
		}
	}
	names := make([]string, len(Formats))
	for i, valid := range Formats {
		names[i] = string(valid)
	}
	return "", fmt.Errorf("invalid output format %q: must be one of %s", s, strings.Join(names, ", "))
}

// Print renders data to w in the requested format. Unknown formats
// return an error rather than silently falling back to JSON.
func Print(w io.Writer, data any, format Format) error {
	f, err := ParseFormat(string(format))
	if err != nil {
		return err
	}
	switch f {
	case FormatText:
		return printText(w, data)
	case FormatTable:
		return printTable(w, data)
	case FormatCSV:
		return printCSV(w, data)
	default:
		return printJSON(w, data)
	}
}

// Failure is the JSON shape written to stderr when a command fails.
type Failure struct {
	Error     string `json:"error"`
	Code      string `json:"code,omitempty"`
	Status    int    `json:"status,omitempty"`
	Retryable *bool  `json:"retryable,omitempty"`
	RequestID string `json:"requestId,omitempty"`
}

// PrintError writes f to w as indented JSON.
func PrintError(w io.Writer, f Failure) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(f)
}

func printJSON(w io.Writer, data any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false) // keep & readable in links
	return enc.Encode(data)
}

// field is one key/value pair of a JSON object, in encoding order.
type field struct {
	key string
	val json.RawMessage
}

// node is a decoded top-level JSON value: an object (fields in JSON order)
// or any other value kept as raw JSON.
type node struct {
	isObject bool
	fields   []field
	raw      json.RawMessage
}

// normalize marshals data to JSON and returns its top-level elements: each
// element of an array, or the single value otherwise; a JSON null yields no
// elements.
// Field order follows the JSON encoding (struct declaration order, sorted map keys).
func normalize(data any) ([]node, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(data); err != nil {
		return nil, fmt.Errorf("encode output: %w", err)
	}
	raw := bytes.TrimSpace(buf.Bytes())
	switch {
	case bytes.Equal(raw, []byte("null")):
		return nil, nil
	case len(raw) > 0 && raw[0] == '[':
		var elems []json.RawMessage
		if err := json.Unmarshal(raw, &elems); err != nil {
			return nil, fmt.Errorf("decode output: %w", err)
		}
		nodes := make([]node, 0, len(elems))
		for _, e := range elems {
			n, err := toNode(e)
			if err != nil {
				return nil, err
			}
			nodes = append(nodes, n)
		}
		return nodes, nil
	default:
		n, err := toNode(raw)
		if err != nil {
			return nil, err
		}
		return []node{n}, nil
	}
}

// toNode decodes raw into a node, preserving object key order via the token stream.
func toNode(raw json.RawMessage) (node, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return node{raw: raw}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil { // opening '{'
		return node{}, fmt.Errorf("decode output: %w", err)
	}
	n := node{isObject: true, raw: raw}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return node{}, fmt.Errorf("decode output: %w", err)
		}
		key, ok := tok.(string)
		if !ok {
			return node{}, fmt.Errorf("decode output: unexpected object key %v", tok)
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return node{}, fmt.Errorf("decode output: %w", err)
		}
		n.fields = append(n.fields, field{key: key, val: val})
	}
	return n, nil
}

// cell renders a raw JSON value for display: strings unquoted, null empty,
// numbers/bools verbatim, objects/arrays as compact JSON. nested reports
// whether the value was an object or array.
func cell(raw json.RawMessage) (s string, nested bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return "", false
	}
	switch raw[0] {
	case '"':
		var str string
		if err := json.Unmarshal(raw, &str); err == nil {
			return str, false
		}
		return string(raw), false
	case '{', '[':
		var buf bytes.Buffer
		if err := json.Compact(&buf, raw); err == nil {
			return buf.String(), true
		}
		return string(raw), true
	default:
		return string(raw), false
	}
}

// columns returns the union of keys across object nodes, in first-seen order.
func columns(nodes []node) []string {
	seen := make(map[string]bool)
	var cols []string
	for _, n := range nodes {
		for _, f := range n.fields {
			if !seen[f.key] {
				seen[f.key] = true
				cols = append(cols, f.key)
			}
		}
	}
	return cols
}

// allObjects reports whether every node is a JSON object.
func allObjects(nodes []node) bool {
	for _, n := range nodes {
		if !n.isObject {
			return false
		}
	}
	return true
}

// row returns n's cells aligned to cols; missing keys yield empty cells.
func row(n node, cols []string, render func(json.RawMessage) string) []string {
	vals := make(map[string]json.RawMessage, len(n.fields))
	for _, f := range n.fields {
		vals[f.key] = f.val
	}
	cells := make([]string, len(cols))
	for i, c := range cols {
		if v, ok := vals[c]; ok {
			cells[i] = render(v)
		}
	}
	return cells
}

func printText(w io.Writer, data any) error {
	nodes, err := normalize(data)
	if err != nil {
		return err
	}
	var b strings.Builder
	for i, n := range nodes {
		if !n.isObject {
			s, _ := cell(n.raw)
			b.WriteString(printable(s))
			b.WriteByte('\n')
			continue
		}
		if i > 0 {
			b.WriteByte('\n') // blank line between records
		}
		for _, f := range n.fields {
			s, _ := cell(f.val)
			fmt.Fprintf(&b, "%s: %s\n", printable(f.key), printable(s))
		}
	}
	_, err = io.WriteString(w, b.String())
	return err
}

func printTable(w io.Writer, data any) error {
	nodes, err := normalize(data)
	if err != nil {
		return err
	}
	if len(nodes) == 0 {
		return nil
	}
	if !allObjects(nodes) {
		return printText(w, data)
	}
	cols := columns(nodes)
	if len(cols) == 0 {
		return nil
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	headers := make([]string, len(cols))
	for i, c := range cols {
		headers[i] = strings.ToUpper(c)
	}
	_, _ = fmt.Fprintln(tw, strings.Join(headers, "\t"))
	for _, n := range nodes {
		_, _ = fmt.Fprintln(tw, strings.Join(row(n, cols, tableCell), "\t"))
	}
	return tw.Flush()
}

// tableCell renders a value for a table cell: control whitespace is
// flattened so tabwriter alignment holds, and nested values are truncated.
func tableCell(raw json.RawMessage) string {
	s, nested := cell(raw)
	s = strings.NewReplacer("\t", " ", "\r\n", " ", "\n", " ", "\r", " ").Replace(s)
	s = printable(s)
	if nested {
		s = truncate(s, tableCellMaxRunes)
	}
	return s
}

// printable drops control characters, so a name saved by someone else can't send
// escape codes to the terminal.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
}

// truncate shortens s to at most limit runes, ending with an ellipsis when cut.
func truncate(s string, limit int) string {
	if limit < 1 || utf8.RuneCountInString(s) <= limit {
		return s
	}
	runes := []rune(s)
	return string(runes[:limit-1]) + "…"
}

func printCSV(w io.Writer, data any) error {
	nodes, err := normalize(data)
	if err != nil {
		return err
	}
	if len(nodes) == 0 {
		return nil
	}
	cw := csv.NewWriter(w)
	plain := func(raw json.RawMessage) string { s, _ := cell(raw); return s }
	if allObjects(nodes) {
		cols := columns(nodes)
		if err := cw.Write(cols); err != nil {
			return fmt.Errorf("write csv: %w", err)
		}
		for _, n := range nodes {
			if err := cw.Write(row(n, cols, plain)); err != nil {
				return fmt.Errorf("write csv: %w", err)
			}
		}
	} else {
		// Scalars (or mixed values): a single "value" column.
		if err := cw.Write([]string{"value"}); err != nil {
			return fmt.Errorf("write csv: %w", err)
		}
		for _, n := range nodes {
			if err := cw.Write([]string{plain(n.raw)}); err != nil {
				return fmt.Errorf("write csv: %w", err)
			}
		}
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		return fmt.Errorf("write csv: %w", err)
	}
	return nil
}
