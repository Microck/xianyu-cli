package output

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/Microck/xianyu-cli/internal/xianyu"
)

func TestParseFormat(t *testing.T) {
	for _, ok := range []string{"json", "jsonl", "pretty", "toon"} {
		if _, err := ParseFormat(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	if _, err := ParseFormat("yaml"); err == nil {
		t.Fatal("expected an error for yaml")
	}
}

type fakeView struct{ Name string }

func (v fakeView) Pretty(w io.Writer, color bool) { fmt.Fprint(w, "pretty:"+v.Name) }

func TestPrintJSONIsIndentedAndUnescaped(t *testing.T) {
	var buf bytes.Buffer
	p := Printer{W: &buf, Format: JSON}
	if err := p.Print(map[string]string{"title": "Capes & ponchos"}); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "\n  ") {
		t.Errorf("json should be indented: %q", out)
	}
	if !strings.Contains(out, "Capes & ponchos") {
		t.Errorf("& must not be escaped: %q", out)
	}
}

func TestPrintJSONLSplitsASlice(t *testing.T) {
	var buf bytes.Buffer
	p := Printer{W: &buf, Format: JSONL}
	if err := p.Print([]map[string]int{{"a": 1}, {"a": 2}}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %v", lines)
	}
	for _, l := range lines {
		if !json.Valid([]byte(l)) {
			t.Errorf("not json: %q", l)
		}
	}
}

func TestPrintJSONLDocumentIsOneLine(t *testing.T) {
	var buf bytes.Buffer
	p := Printer{W: &buf, Format: JSONL}
	if err := p.Print(map[string]any{"items": []int{1, 2}}); err != nil {
		t.Fatal(err)
	}
	if n := len(strings.Split(strings.TrimSpace(buf.String()), "\n")); n != 1 {
		t.Fatalf("document should be one line, got %d", n)
	}
}

// listView is a result that carries a list under a key rather than as the
// whole value: every list command prints one.
type listView struct{ Items []map[string]int }

func (v listView) StreamItems() []any {
	if len(v.Items) == 0 {
		return nil
	}
	out := make([]any, len(v.Items))
	for i, it := range v.Items {
		out[i] = it
	}
	return out
}

// TestPrintJSONLStreamsAStreamer pins finding 2: `--format jsonl` printed the
// whole {items:[...]} envelope on one line, so `while read` saw a single
// object. A list command's items are now one per line.
func TestPrintJSONLStreamsAStreamer(t *testing.T) {
	var buf bytes.Buffer
	p := Printer{W: &buf, Format: JSONL}
	if err := p.Print(listView{Items: []map[string]int{{"a": 1}, {"a": 2}, {"a": 3}}}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %v", lines)
	}
	for _, l := range lines {
		if !json.Valid([]byte(l)) {
			t.Errorf("not json: %q", l)
		}
	}
}

// TestPrintJSONLFallbackForAnEmptyStreamer keeps the envelope for an empty
// list: a caller still needs the page and total it came with.
func TestPrintJSONLFallbackForAnEmptyStreamer(t *testing.T) {
	var buf bytes.Buffer
	p := Printer{W: &buf, Format: JSONL}
	if err := p.Print(listView{}); err != nil {
		t.Fatal(err)
	}
	if n := len(strings.Split(strings.TrimSpace(buf.String()), "\n")); n != 1 {
		t.Fatalf("empty list should be one document, got %d lines", n)
	}
}

func TestPrintPrettyUsesTheView(t *testing.T) {
	var buf bytes.Buffer
	p := Printer{W: &buf, Format: Pretty}
	// fakeView needs io.Writer; a bytes.Buffer satisfies it.
	if err := p.Print(fakeView{"x"}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(buf.String(), "pretty:") {
		t.Fatalf("out = %q", buf.String())
	}
}

func TestClassifyMapsKindsToExitCodes(t *testing.T) {
	cases := []struct {
		err      error
		code     int
		category string
	}{
		{&xianyu.Error{Kind: xianyu.KindAuth, Msg: "x"}, 3, "auth"},
		{&xianyu.Error{Kind: xianyu.KindBlocked, Msg: "x"}, 5, "blocked"},
		{&xianyu.Error{Kind: xianyu.KindNotFound, Msg: "x"}, 4, "not_found"},
		{&xianyu.Error{Kind: xianyu.KindAPIChanged, Msg: "x"}, 7, "api_changed"},
		{&xianyu.Error{Kind: xianyu.KindNetwork, Msg: "x"}, 6, "network"},
		{Usagef("bad flag"), 2, "usage"},
		{errors.New("boom"), 1, "generic"},
	}
	for _, c := range cases {
		env := Classify(c.err, "1.0.0", "xianyu search")
		if env.Code != c.code || env.Category != c.category {
			t.Errorf("%v: got %d/%s, want %d/%s", c.err, env.Code, env.Category, c.code, c.category)
		}
	}
}

func TestClassifySuggestsAuthCommands(t *testing.T) {
	for _, tc := range []struct {
		reason string
		login  bool
	}{
		{"session_expired", true},
		{"session_missing", true},
		{"reauth_required", true},
		{"access_denied", false},
		{"", false},
	} {
		env := Classify(&xianyu.Error{Kind: xianyu.KindAuth, Reason: tc.reason}, "1.0.0", "xianyu me show")
		joined := strings.Join(env.SuggestedCommands, " ")
		if !strings.Contains(joined, "auth status") || strings.Contains(joined, "auth login") != tc.login {
			t.Errorf("reason %q: suggestions = %v", tc.reason, env.SuggestedCommands)
		}
	}
}

func TestIssueURLForAPIChangedIsPrefilled(t *testing.T) {
	err := &xianyu.Error{Kind: xianyu.KindAPIChanged, Msg: "x", Endpoint: "POST mtop.x/1.0", Body: "body", Status: 200}
	env := Classify(err, "1.2.3", "xianyu item show")
	if !strings.Contains(env.IssueURL, "template=api-change.yml") {
		t.Errorf("issue url = %s", env.IssueURL)
	}
	if !strings.Contains(env.IssueURL, "endpoint=") {
		t.Errorf("issue url missing endpoint: %s", env.IssueURL)
	}
}

func TestPrintErrorTextAndJSON(t *testing.T) {
	var buf bytes.Buffer
	code := PrintError(&buf, &xianyu.Error{Kind: xianyu.KindAuth, Msg: "goofish rejected the stored session"}, ErrText, "1.0.0", "xianyu item")
	if code != 3 {
		t.Errorf("code = %d", code)
	}
	if !strings.HasPrefix(buf.String(), "xianyu: ") {
		t.Errorf("out = %q", buf.String())
	}
	buf.Reset()
	code = PrintError(&buf, &xianyu.Error{Kind: xianyu.KindBlocked, Msg: "blocked"}, ErrJSON, "1.0.0", "xianyu search")
	if code != 5 {
		t.Errorf("code = %d", code)
	}
	var env Envelope
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("not a json envelope: %v", err)
	}
	if env.Code != 5 || env.Category != "blocked" {
		t.Errorf("envelope = %+v", env)
	}
}

func TestTableAlignsColumns(t *testing.T) {
	var buf bytes.Buffer
	Table(&buf, false, []string{"ID", "TITLE"}, [][]string{{"1", "a"}, {"22", "bb"}})
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %v", lines)
	}
	if !strings.HasPrefix(lines[1], "1 ") || !strings.HasPrefix(lines[2], "22") {
		t.Errorf("rows = %v", lines[1:])
	}
}

// columnStarts returns the display cell where each column's value begins, read
// off every row of a table with one key column and one value column.
func valueColumn(t *testing.T, out string) []int {
	t.Helper()
	var cols []int
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		// The value is the last whitespace-separated run of the line; its
		// display start is the width of everything before it.
		i := strings.LastIndex(line, "  ")
		if i < 0 {
			t.Fatalf("line has no column gap: %q", line)
		}
		rest := line[i:]
		lead := len(rest) - len(strings.TrimLeft(rest, " "))
		cols = append(cols, Width(line[:i+lead]))
	}
	return cols
}

// TestTableAlignsWideRunes pins the demo-GIF bug: a hanzi is two terminal
// cells, so a rune-count pad pushed every value after it one column right.
func TestTableAlignsWideRunes(t *testing.T) {
	cases := []struct {
		name string
		rows [][]string
	}{
		{
			name: "spec labels",
			rows: [][]string{
				{"分类", "键盘"},
				{"功能状态", "功能完好无维修"},
				{"是否无线", "有线"},
				{"键盘类型", "机械键盘"},
				{"id", "1107376368098"},
				{"agent superbuy", "https://example.com/x"},
			},
		},
		{
			name: "mixed scripts in the value column",
			rows: [][]string{
				{"ID", "1098273851711"},
				{"title", "二手机械键盘达尔优"},
				{"price", "¥26.99"},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			Table(&buf, false, nil, tc.rows)
			cols := valueColumn(t, buf.String())
			for i, c := range cols {
				if c != cols[0] {
					t.Errorf("row %d value starts at cell %d, row 0 at %d\n%s", i, c, cols[0], buf.String())
				}
			}
		})
	}
}

// TestTableAlignsUnderHeaders keeps the header row on the same grid as the body.
func TestTableAlignsUnderHeaders(t *testing.T) {
	var buf bytes.Buffer
	Table(&buf, false, []string{"ID", "PLACE", "TITLE"}, [][]string{
		{"1098273851711", "辽宁", "达尔优键盘"},
		{"1043900280659", "广东", "雷柏V500白色机械键盘"},
		{"918461540893", "", "捡漏 包邮真机械键盘"},
	})
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("lines = %v", lines)
	}
	titleCol := func(line string) int {
		for _, probe := range []string{"TITLE", "达尔优", "雷柏", "捡漏"} {
			if i := strings.Index(line, probe); i >= 0 {
				return Width(line[:i])
			}
		}
		return -1
	}
	first := titleCol(lines[0])
	for i, l := range lines[1:] {
		if got := titleCol(l); got != first {
			t.Errorf("row %d title starts at %d, header at %d\n%s", i, got, first, buf.String())
		}
	}
}

// TestTablePaddingIgnoresColourEscapes: Dim and the bold header add SGR bytes
// that occupy no terminal cells, so the padding must be measured on the text.
func TestTablePaddingIgnoresColourEscapes(t *testing.T) {
	plain := [][]string{{"id", "42"}, {"分类", "键盘"}, {"agent", "https://example.com/x"}}
	colored := [][]string{{"id", "42"}, {"分类", "键盘"}, {"agent", Dim("https://example.com/x", true)}}
	var a, b bytes.Buffer
	Table(&a, false, nil, plain)
	Table(&b, true, nil, colored)
	pa := strings.Split(strings.TrimRight(a.String(), "\n"), "\n")
	pb := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	if len(pa) != len(pb) {
		t.Fatalf("lines %d vs %d", len(pa), len(pb))
	}
	for i := range pa {
		if Width(pa[i]) != Width(pb[i]) {
			t.Errorf("row %d: plain %d cells, colored %d cells\n%q\n%q", i, Width(pa[i]), Width(pb[i]), pa[i], pb[i])
		}
	}
}

// TestTableContinuationLineStaysInItsColumn keeps an agent link's note, which
// arrives as a second line in the same cell, under that cell.
func TestTableContinuationLineStaysInItsColumn(t *testing.T) {
	var buf bytes.Buffer
	Table(&buf, false, nil, [][]string{
		{"id", "42"},
		{"agent superbuy", "https://superbuy.example/x\nunverified: the site answers with a bot check"},
		{"agent acbuy", "https://acbuy.example/x"},
	})
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("lines = %v", lines)
	}
	if !strings.HasPrefix(strings.TrimLeft(lines[2], " "), "unverified:") {
		t.Errorf("note line = %q", lines[2])
	}
	urlCol := Width("agent superbuy") + 2
	noteCol := len(lines[2]) - len(strings.TrimLeft(lines[2], " "))
	if noteCol != urlCol {
		t.Errorf("note starts at %d, links at %d\n%s", noteCol, urlCol, buf.String())
	}
}

func TestWidthCountsCellsNotRunes(t *testing.T) {
	cases := []struct {
		s    string
		want int
	}{
		{"", 0},
		{"abc", 3},
		{"相机", 4},
		{"相机abc", 7},
		{"¥99", 3},
		{"·", 1},
		{"…", 1},
		{"ダル優", 6},          // halfwidth katakana is one cell each; wide katakana two
		{"ｶﾒﾗ", 3},          // halfwidth katakana
		{Dim("x", true), 1}, // an SGR escape occupies no cells
	}
	for _, c := range cases {
		if got := Width(c.s); got != c.want {
			t.Errorf("Width(%q) = %d, want %d", c.s, got, c.want)
		}
	}
}

func TestTruncateIsRuneSafe(t *testing.T) {
	// The bound is display cells, not runes: two hanzi are four cells.
	if got := Truncate("相机镜头一套", 3); got != "相…" {
		t.Errorf("Truncate = %q", got)
	}
	if got := Truncate("相机镜头一套", 5); got != "相机…" {
		t.Errorf("Truncate = %q", got)
	}
	if got := Truncate("ab", 5); got != "ab" {
		t.Errorf("Truncate short = %q", got)
	}
	// A cut inside a wide rune drops the rune instead of splitting it.
	if got := Truncate("相机", 2); got != "…" {
		t.Errorf("Truncate wide boundary = %q", got)
	}
	if got := Truncate("相机镜头", 10); got != "相机镜头" {
		t.Errorf("Truncate fits = %q", got)
	}
}
