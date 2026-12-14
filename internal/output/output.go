// Package output renders command results (json, jsonl, pretty, toon) and
// errors (text or JSON envelope), and owns the exit-code mapping.
package output

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"runtime"
	"strings"

	"github.com/Microck/xianyu-cli/internal/xianyu"
	"github.com/mattn/go-runewidth"
	toon "github.com/toon-format/toon-go"
)

type Format string

const (
	JSON   Format = "json"
	JSONL  Format = "jsonl"
	Pretty Format = "pretty"
	Toon   Format = "toon"
)

func ParseFormat(s string) (Format, error) {
	switch Format(s) {
	case JSON, JSONL, Pretty, Toon:
		return Format(s), nil
	}
	return "", xianyu.Usage("unknown format %q. Use json, jsonl, pretty or toon", s)
}

// Prettier is implemented by result types that have a human rendering. Types
// without one fall back to indented JSON in pretty mode.
type Prettier interface {
	Pretty(w io.Writer, color bool)
}

// Printer writes results to stdout in the chosen format.
type Printer struct {
	W      io.Writer
	Format Format
	Color  bool
}

// Streamer is implemented by result types that have a natural list of items.
// In jsonl mode a Streamer writes those items one per line instead of the
// envelope: README promises `search ... --format jsonl` is one item per line,
// and a list command that printed its `{items:[...]}` envelope as a single
// line was not usable with `while read`.
type Streamer interface {
	// StreamItems returns the list to write one per line. It returns nil when
	// the result holds nothing to stream, so the whole value is written.
	StreamItems() []any
}

// Print renders one value. In jsonl mode a slice is written one element per
// line, a Streamer's items likewise, and anything else is one line.
func (p Printer) Print(v any) error {
	switch p.Format {
	case JSONL:
		enc := newEncoder(p.W, "")
		if items, ok := asSlice(v); ok {
			for _, it := range items {
				if err := enc.Encode(it); err != nil {
					return err
				}
			}
			return nil
		}
		if s, ok := v.(Streamer); ok {
			if items := s.StreamItems(); items != nil {
				for _, it := range items {
					if err := enc.Encode(it); err != nil {
						return err
					}
				}
				return nil
			}
		}
		return enc.Encode(v)
	case Pretty:
		if pr, ok := v.(Prettier); ok {
			pr.Pretty(p.W, p.Color)
			return nil
		}
		return newEncoder(p.W, "  ").Encode(v)
	case Toon:
		// Round-trip through JSON so toon keys follow the json tags, keeping the
		// field names identical to the JSON contract.
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		var generic any
		if err := json.Unmarshal(raw, &generic); err != nil {
			return err
		}
		out, err := toon.Marshal(generic)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(p.W, string(out))
		return err
	}
	return newEncoder(p.W, "  ").Encode(v)
}

// newEncoder writes JSON as data rather than as something to paste into
// HTML: a title like "Capes & ponchos" stays readable instead of becoming
// "Capes \u0026 ponchos".
func newEncoder(w io.Writer, indent string) *json.Encoder {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", indent)
	return enc
}

// asSlice splits a value that marshals to a JSON array into its elements,
// each kept as raw JSON so the jsonl lines have the same field order as the
// json output.
func asSlice(v any) ([]json.RawMessage, bool) {
	var buf bytes.Buffer
	if err := newEncoder(&buf, "").Encode(v); err != nil || buf.Len() == 0 || buf.Bytes()[0] != '[' {
		return nil, false
	}
	raw := buf.Bytes()
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return nil, false
	}
	return items, true
}

// Table is the shared pretty renderer: columns padded to their widest cell,
// header bolded when colour is on, two spaces between columns. Deliberately
// plain; no box drawing.
//
// Widths are display widths, not rune or byte counts, so a hanzi (two cells)
// and a latin letter (one) line up in the same column. A cell may hold
// newlines: each continuation line starts in its own cell's column, which is
// what an agent link's note under its URL needs.
func Table(w io.Writer, color bool, header []string, rows [][]string) {
	cols := len(header)
	for _, r := range rows {
		cols = max(cols, len(r))
	}
	if cols == 0 {
		return
	}

	// Widths are measured over every line of every cell, so a continuation
	// line cannot be wider than the column it sits in. A tab would move the
	// terminal's own cursor past the column this grid computes, so it is
	// flattened to a space first.
	widths := make([]int, cols)
	for _, row := range append([][]string{header}, rows...) {
		for i := 0; i < cols && i < len(row); i++ {
			for _, line := range strings.Split(strings.ReplaceAll(row[i], "\t", " "), "\n") {
				widths[i] = max(widths[i], Width(line))
			}
		}
	}

	write := func(row []string, bold bool) {
		lines := make([][]string, cols)
		height := 1
		for i := 0; i < cols; i++ {
			if i < len(row) {
				lines[i] = strings.Split(strings.ReplaceAll(row[i], "\t", " "), "\n")
			} else {
				lines[i] = []string{""}
			}
			height = max(height, len(lines[i]))
		}
		for ln := 0; ln < height; ln++ {
			var b strings.Builder
			for i := 0; i < cols; i++ {
				cell := ""
				if ln < len(lines[i]) {
					cell = lines[i][ln]
				}
				b.WriteString(cell)
				if i < cols-1 {
					b.WriteString(strings.Repeat(" ", widths[i]-Width(cell)+2))
				}
			}
			out := strings.TrimRight(b.String(), " ")
			if bold && out != "" {
				out = "\x1b[1m" + out + "\x1b[0m"
			}
			fmt.Fprintln(w, out)
		}
	}
	if len(header) > 0 {
		write(header, color)
	}
	for _, r := range rows {
		write(r, false)
	}
}

// Width is the number of terminal cells s occupies: two per hanzi and other
// East Asian wide runes, zero for ANSI SGR sequences and combining marks.
func Width(s string) int {
	return runewidth.StringWidth(stripSGR(s))
}

// stripSGR removes ANSI SGR sequences, which occupy no cells. Dim and the
// header bold are the only escapes pretty output emits, but a cell copied from
// elsewhere could carry a colour too.
func stripSGR(s string) string {
	if !strings.Contains(s, "\x1b[") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && (s[j] == ';' || (s[j] >= '0' && s[j] <= '9')) {
				j++
			}
			if j < len(s) && s[j] == 'm' {
				i = j + 1
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// Truncate cuts s to n display cells with an ellipsis, for table cells. A cut
// that lands inside a wide rune drops that rune rather than splitting it.
func Truncate(s string, n int) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	if n <= 0 {
		return ""
	}
	if Width(s) <= n {
		return s
	}
	const ellipsis = "…"
	return runewidth.Truncate(s, n-runewidth.StringWidth(ellipsis), "") + ellipsis
}

// Dim wraps s in the faint SGR when colour is on.
func Dim(s string, color bool) string {
	if !color {
		return s
	}
	return "\x1b[2m" + s + "\x1b[0m"
}

// Errors

// ErrorFormat selects stderr rendering.
type ErrorFormat string

const (
	ErrText ErrorFormat = "text"
	ErrJSON ErrorFormat = "json"
)

// Envelope is the machine-readable error, printed on stderr with --error-format json.
type Envelope struct {
	Code              int      `json:"code"`
	Category          string   `json:"category"`
	Reason            string   `json:"reason,omitempty"`
	Retryable         bool     `json:"retryable"`
	Message           string   `json:"message"`
	HTTPStatus        int      `json:"http_status,omitempty"`
	Endpoint          string   `json:"endpoint,omitempty"`
	SuggestedCommands []string `json:"suggested_commands,omitempty"`
	IssueURL          string   `json:"issue_url,omitempty"`
}

// Classify turns any error into its envelope. Command is the noun/verb path
// (no argument values) used in the issue link.
func Classify(err error, version, command string) Envelope {
	env := Envelope{Code: 1, Category: "generic", Message: err.Error()}
	var we *xianyu.Error
	if errors.As(err, &we) {
		env.Code = we.Kind.ExitCode()
		env.Category = we.Kind.String()
		env.Reason = we.Reason
		env.Retryable = we.Retryable
		env.HTTPStatus = we.Status
		env.Endpoint = we.Endpoint
		switch we.Kind {
		case xianyu.KindAuth:
			env.SuggestedCommands = []string{"xianyu auth status"}
			if we.NeedsLogin() {
				env.SuggestedCommands = append(env.SuggestedCommands, "xianyu auth login")
			}
		case xianyu.KindAPIChanged:
			env.IssueURL = IssueURL(version, command, we)
			env.SuggestedCommands = []string{"xianyu doctor", "rerun with --debug"}
		case xianyu.KindBlocked:
			env.SuggestedCommands = []string{"do not retry", "xianyu cooldown"}
		}
		if len(we.Suggest) > 0 {
			env.SuggestedCommands = we.Suggest
		}
	}
	var ue *UsageError
	if errors.As(err, &ue) {
		env.Code = 2
		env.Category = "usage"
	}
	return env
}

// UsageError marks caller mistakes detected in the CLI layer (bad flags,
// missing arguments); cobra parse failures are wrapped into it too.
type UsageError struct{ Msg string }

func (e *UsageError) Error() string { return e.Msg }

func Usagef(format string, args ...any) error { return &UsageError{Msg: fmt.Sprintf(format, args...)} }

const repo = "https://github.com/Microck/xianyu-cli"

// IssueURL prefills the api-change issue form. Field ids match
// .github/ISSUE_TEMPLATE/api-change.yml. No argument values are included.
func IssueURL(version, command string, e *xianyu.Error) string {
	q := url.Values{}
	q.Set("template", "api-change.yml")
	q.Set("title", "[api change] "+strings.TrimSpace(e.Endpoint+" "+command))
	q.Set("version", version)
	q.Set("os", runtime.GOOS+"/"+runtime.GOARCH)
	q.Set("command", command)
	q.Set("endpoint", e.Endpoint)
	if e.Status != 0 {
		q.Set("status", fmt.Sprint(e.Status))
	}
	q.Set("body_excerpt", e.Body)
	return repo + "/issues/new?" + q.Encode()
}

// PrintError writes the error to stderr in the chosen shape and returns the exit code.
func PrintError(w io.Writer, err error, format ErrorFormat, version, command string) int {
	env := Classify(err, version, command)
	if format == ErrJSON {
		_ = newEncoder(w, "").Encode(env)
		return env.Code
	}
	fmt.Fprintf(w, "xianyu: %s\n", env.Message)
	if env.Category == "api_changed" {
		fmt.Fprintf(w, "\nxianyu may have changed its api. Please report it (fields are prefilled):\n  %s\n", env.IssueURL)
		fmt.Fprintln(w, "rerun with --debug for the full request log.")
	} else if len(env.SuggestedCommands) > 0 {
		fmt.Fprintf(w, "  try: %s\n", strings.Join(env.SuggestedCommands, "  |  "))
	}
	return env.Code
}

// ColorEnabled follows NO_COLOR, TERM=dumb and TTY-ness of the writer.
func ColorEnabled(noColorFlag bool, f *os.File) bool {
	if noColorFlag || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	return IsTerminal(f)
}

// IsTerminal reports whether f is a character device (a TTY).
func IsTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}
