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
	env := Classify(&xianyu.Error{Kind: xianyu.KindAuth, Msg: "x"}, "1.0.0", "xianyu me show")
	joined := strings.Join(env.SuggestedCommands, " ")
	if !strings.Contains(joined, "auth login") {
		t.Errorf("suggestions = %v", env.SuggestedCommands)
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

func TestTruncateIsRuneSafe(t *testing.T) {
	if got := Truncate("相机镜头一套", 3); got != "相机…" {
		t.Errorf("Truncate = %q", got)
	}
	if got := Truncate("ab", 5); got != "ab" {
		t.Errorf("Truncate short = %q", got)
	}
}
