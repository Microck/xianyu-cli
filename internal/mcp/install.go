package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

// ServerName is the key the entry is written under in every harness config.
const ServerName = "xianyu"

// Harnesses are the agent harnesses `xianyu mcp install` knows, in the order
// they are listed in help.
var Harnesses = []string{"claude-code", "codex", "cursor"}

// Change is what one install did, printed so the person can see the file and
// the decision rather than trusting a silent write.
type Change struct {
	Harness string   `json:"harness"`
	Path    string   `json:"path"`
	Action  string   `json:"action"` // added, updated or unchanged
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

const (
	actionAdded     = "added"
	actionUpdated   = "updated"
	actionUnchanged = "unchanged"
)

// Install writes the stdio server entry into the harness's config, leaving
// every other entry (and, in TOML, every comment) alone. Running it twice
// reports "unchanged" the second time.
func Install(harness, command string, args []string) (Change, error) {
	path, err := configPath(harness)
	if err != nil {
		return Change{}, err
	}
	ch := Change{Harness: harness, Path: path, Command: command, Args: args}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return ch, err
	}
	if harness == "codex" {
		ch.Action, err = installTOML(path, command, args)
	} else {
		ch.Action, err = installJSON(path, command, args)
	}
	return ch, err
}

// configPath locates the harness config. Each harness's own home variable wins,
// so an install lands where that harness actually reads from.
func configPath(harness string) (string, error) {
	// The home directory is only resolved where it is actually needed: a
	// container or service account with CODEX_HOME set but no HOME still has
	// everything this install requires.
	inHome := func(parts ...string) (string, error) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(append([]string{home}, parts...)...), nil
	}
	switch harness {
	case "claude-code":
		if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
			return filepath.Join(dir, ".claude.json"), nil
		}
		return inHome(".claude.json")
	case "codex":
		if dir := os.Getenv("CODEX_HOME"); dir != "" {
			return filepath.Join(dir, "config.toml"), nil
		}
		return inHome(".codex", "config.toml")
	case "cursor":
		return inHome(".cursor", "mcp.json")
	}
	return "", fmt.Errorf("unknown harness %q. Choose one of %s", harness, strings.Join(Harnesses, ", "))
}

// installJSON edits a harness config that is one JSON document. The file is
// decoded into a generic map and re-encoded, so keys this CLI knows nothing
// about survive; JSON carries no comments to lose.
func installJSON(path, command string, args []string) (string, error) {
	doc := map[string]any{}
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if len(raw) > 0 {
		// UseNumber: a float64 round-trip would round any integer setting
		// beyond 2^53 and quietly change a value this install promised to keep.
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&doc); err != nil {
			return "", fmt.Errorf("%s is not valid json: %w", path, err)
		}
		// Decode stops after the first value; anything following it would be
		// rewritten away, so refuse the file rather than eat half of it.
		if _, err := dec.Token(); !errors.Is(err, io.EOF) {
			return "", fmt.Errorf("%s is not valid json: data after the document", path)
		}
		// A document of literal `null` decodes to a nil map.
		if doc == nil {
			doc = map[string]any{}
		}
	}
	servers, err := table(doc, "mcpServers", path)
	if err != nil {
		return "", err
	}
	if servers == nil {
		servers = map[string]any{}
	}
	// Only command and args are this CLI's to write: an entry may also carry
	// env, timeouts or harness-specific keys the person put there, and an
	// install must not throw them away.
	entry, err := table(servers, ServerName, path)
	if err != nil {
		return "", err
	}
	action := actionAdded
	if entry != nil {
		if entry["command"] == command && reflect.DeepEqual(entry["args"], toAny(args)) {
			return actionUnchanged, nil
		}
		action = actionUpdated
	} else {
		entry = map[string]any{}
	}
	entry["command"] = command
	entry["args"] = toAny(args)
	servers[ServerName] = entry
	doc["mcpServers"] = servers
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", err
	}
	// 0600: a harness config holds the account's other server credentials.
	return action, replaceFile(path, append(out, '\n'), 0o600)
}

// table returns the map at key, nil when the key is absent, and an error when
// it holds anything else. A value this CLI did not write is never overwritten,
// and writing an entry next to it would only produce a file the harness cannot
// read.
func table(doc map[string]any, key, path string) (map[string]any, error) {
	v, ok := doc[key]
	if !ok || v == nil {
		return nil, nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s has %q set to a %T, not a table of servers. Fix it by hand and run this again", path, key, v)
	}
	return m, nil
}

// installTOML edits codex's config.toml as text, using the parser's own spans so
// only the two values this CLI owns change: comments, key order and every other
// table stay byte for byte. A generic parse-and-remarshal would drop them.
//
// The plan is built from the AST, so a table header with a trailing comment, a
// quoted or dotted spelling, and a multi-line value all resolve the same way.
// A spelling this command cannot rewrite (an inline table, a table-valued
// command) is refused before anything is written.
func installTOML(path, command string, args []string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	body := string(raw)
	// The document is edited as text with plain newlines; a file written on
	// Windows gets its CRLF back on the way out.
	crlf := strings.Contains(body, "\r\n")
	doc := strings.ReplaceAll(body, "\r\n", "\n")

	plan, err := planTOML(doc, command, args)
	if err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	if plan.action == actionUnchanged {
		return actionUnchanged, nil
	}
	out := plan.apply(doc)
	// One validation of the finished document: the edit must still be the TOML
	// the harness will read, and nothing after this point can fail.
	var parsed map[string]any
	if err := toml.Unmarshal([]byte(out), &parsed); err != nil {
		return "", fmt.Errorf("rewriting %s would not produce valid toml (%v); edit it by hand and run this again\n---\n%s", path, err, out)
	}
	if !entryMatches(parsed, command, args) {
		return "", fmt.Errorf("rewriting %s did not produce the expected entry; edit it by hand and run this again", path)
	}
	if crlf {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	return plan.action, replaceFile(path, []byte(out), 0o600)
}

// edit is one planned change: replace a byte span, or insert text at an offset.
type edit struct {
	start, end int
	text       string
}

type tomlPlan struct {
	action string
	edits  []edit
}

// apply runs the planned edits back to front, so an earlier offset never shifts
// under a later one.
func (p tomlPlan) apply(doc string) string {
	sort.Slice(p.edits, func(i, j int) bool { return p.edits[i].start > p.edits[j].start })
	for _, e := range p.edits {
		doc = doc[:e.start] + e.text + doc[e.end:]
	}
	return doc
}

// valueSpan is the byte span of a KeyValue's value. The parser reports no Raw
// range for an array or a table, so the span is derived: it starts at the first
// non-space byte after the `=` that follows the key, and ends at the expression's
// own end, trimmed back over trailing whitespace.
func valueSpan(doc string, exp *unstable.Node) (int, int) {
	end := int(exp.Raw.Offset + exp.Raw.Length)
	if exp.Raw.Length == 0 {
		end = len(doc)
	}
	from := int(exp.Raw.Offset)
	// Walk past the key (a dotted key may hold several parts) to the first =.
	seenKey := false
	for from < end {
		if doc[from] == '"' || doc[from] == '\'' {
			quote := doc[from]
			from++
			for from < end && doc[from] != quote {
				from++
			}
			from++
			seenKey = true
			continue
		}
		if doc[from] == '=' && seenKey {
			from++
			break
		}
		if doc[from] == '.' || doc[from] == ' ' || doc[from] == '\t' || doc[from] == '\n' || doc[from] == '\r' {
			from++
			continue
		}
		seenKey = true
		from++
	}
	for from < end && (doc[from] == ' ' || doc[from] == '\t' || doc[from] == '\n' || doc[from] == '\r') {
		from++
	}
	for end > from && (doc[end-1] == ' ' || doc[end-1] == '\t' || doc[end-1] == '\n' || doc[end-1] == '\r') {
		end--
	}
	return from, end
}

// expression is one document expression, copied out of the parser's arena while
// it is still valid: the arena is reused between expressions, so a pointer
// cannot be kept.
type expression struct {
	kind      unstable.Kind
	path      []string
	rawStart  int
	rawEnd    int
	valueFrom int
	valueTo   int
}

// planTOML reads the document's expressions and plans the smallest change that
// gives mcp_servers.xianyu its command and args.
func planTOML(doc, command string, args []string) (tomlPlan, error) {
	p := &unstable.Parser{}
	p.Reset([]byte(doc))
	var expressions []expression
	for p.NextExpression() {
		exp := p.Expression()
		e := expression{kind: exp.Kind, path: keyPath(exp), rawStart: int(exp.Raw.Offset), rawEnd: int(exp.Raw.Offset + exp.Raw.Length)}
		if exp.Kind == unstable.KeyValue {
			e.valueFrom, e.valueTo = valueSpan(doc, exp)
		}
		expressions = append(expressions, e)
	}
	if err := p.Error(); err != nil {
		return tomlPlan{}, fmt.Errorf("not valid toml: %w", err)
	}

	tablePath := []string{}
	entry := -1 // index of the [mcp_servers.xianyu] header
	var commandKV, argsKV *expression
	for i := range expressions {
		e := &expressions[i]
		switch e.kind {
		case unstable.Table, unstable.ArrayTable:
			tablePath = e.path
			if isEntryPath(e.path) {
				if e.kind == unstable.ArrayTable {
					return tomlPlan{}, editByHand(command, args, "it is an array table")
				}
				entry = i
			}
		case unstable.KeyValue:
			// Only a key inside a table is qualified by it; the parser reports
			// a bare key after a header, and the header is what scopes it.
			path := append(append([]string{}, tablePath...), e.path...)
			switch {
			case matches(path, "command"):
				commandKV = e
			case matches(path, "args"):
				argsKV = e
			case hasPrefix(path):
				return tomlPlan{}, editByHand(command, args, "it is set inline")
			}
		}
	}
	// A table nested under the entry (an inline `[mcp_servers.xianyu.x]`) is
	// not ours to edit around.
	for _, e := range expressions {
		if (e.kind == unstable.Table || e.kind == unstable.ArrayTable) && len(e.path) > 2 && e.path[0] == "mcp_servers" && e.path[1] == ServerName {
			return tomlPlan{}, editByHand(command, args, "it has nested tables")
		}
	}

	// The rendered value, and the whole assignment for a key that is missing.
	commandValue, argsValue := strconv.Quote(command), "["+strings.Join(quoteAll(args), ", ")+"]"
	desired := []struct {
		node    *expression
		value   string
		missing string
	}{
		{commandKV, commandValue, "command = " + commandValue},
		{argsKV, argsValue, "args = " + argsValue},
	}
	var plan tomlPlan
	exists := entry >= 0 || commandKV != nil || argsKV != nil
	missing := 0
	for _, want := range desired {
		if want.node == nil {
			missing++
			continue
		}
		// An edit that would not change the file is not a change: the second
		// install of the same values must report unchanged.
		if doc[want.node.valueFrom:want.node.valueTo] == want.value {
			continue
		}
		plan.edits = append(plan.edits, edit{start: want.node.valueFrom, end: want.node.valueTo, text: want.value})
	}
	if !exists {
		// Nothing of ours exists yet: append one whole block.
		plan.action = actionAdded
		plan.edits = append(plan.edits, edit{start: len(doc), end: len(doc), text: newBlock(doc, command, args)})
		return plan, nil
	}
	plan.action = actionUpdated
	if missing > 0 {
		// Part of the entry exists: put the missing lines at the end of this
		// table's own block, before the next header.
		insert := blockEnd(doc, expressions, entry)
		var lines []string
		for _, want := range desired {
			if want.node == nil {
				lines = append(lines, want.missing)
			}
		}
		plan.edits = append(plan.edits, edit{start: insert, end: insert, text: strings.Join(lines, "\n") + "\n"})
	}
	if len(plan.edits) == 0 {
		// Every owned value already reads as planned: nothing to write.
		plan.action = actionUnchanged
	}
	return plan, nil
}

// blockEnd is where new lines for the entry table belong: after the table's
// last expression, or after the header itself when the table is empty.
func blockEnd(doc string, expressions []expression, header int) int {
	if header < 0 {
		return len(doc)
	}
	end := expressions[header].rawEnd
	for _, exp := range expressions[header+1:] {
		if exp.kind == unstable.Table || exp.kind == unstable.ArrayTable {
			break
		}
		end = exp.rawEnd
	}
	// Sit on a line boundary so the insert does not split an expression.
	if nl := strings.IndexByte(doc[end:], '\n'); nl >= 0 && end+1 < len(doc) {
		end += nl + 1
	}
	return end
}

// newBlock renders the entry as a fresh table, separated from the existing
// document by a blank line.
func newBlock(doc, command string, args []string) string {
	block := "[mcp_servers." + ServerName + "]\ncommand = " + strconv.Quote(command) + "\nargs = [" + strings.Join(quoteAll(args), ", ") + "]\n"
	joined := strings.TrimRight(doc, "\n")
	if joined != "" {
		joined += "\n\n"
	} else {
		joined = ""
	}
	return strings.TrimPrefix(joined+block, doc)
}

// editByHand is the refusal for a spelling this command will not rewrite: the
// person gets the exact lines to paste instead of a silently broken file.
func editByHand(command string, args []string, why string) error {
	return fmt.Errorf("the mcp_servers.%s entry uses a spelling this command will not rewrite (%s). Edit it by hand: command = %s, args = [%s]",
		ServerName, why, strconv.Quote(command), strings.Join(quoteAll(args), ", "))
}

// entryMatches reports whether the finished document holds the entry this
// install meant to write.
func entryMatches(doc map[string]any, command string, args []string) bool {
	servers, _ := doc["mcp_servers"].(map[string]any)
	entry, _ := servers[ServerName].(map[string]any)
	return entry != nil && entry["command"] == command && reflect.DeepEqual(entry["args"], toAny(args))
}

// keyPath is an expression's decoded key parts.
func keyPath(exp *unstable.Node) []string {
	var out []string
	it := exp.Key()
	for it.Next() {
		out = append(out, string(it.Node().Data))
	}
	return out
}

func isEntryPath(path []string) bool {
	return len(path) == 2 && path[0] == "mcp_servers" && path[1] == ServerName
}

func matches(path []string, key string) bool {
	return len(path) == 3 && isEntryPath(path[:2]) && path[2] == key
}

// hasPrefix reports a key nested inside one of this CLI's values (a dotted
// `command.path`), which is a spelling this command will not rewrite. A plain
// key of the entry table such as startup_timeout_sec is not one.
func hasPrefix(path []string) bool {
	return len(path) > 3 && path[0] == "mcp_servers" && path[1] == ServerName
}

// replaceFile replaces the file atomically, keeping the mode it already had.
// A config kept by a dotfile manager is usually a symlink, so the target is
// rewritten rather than replaced by a regular file.
func replaceFile(path string, content []byte, mode os.FileMode) error {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	} else if target, ok := followDanglingLink(path); ok {
		// A link whose target does not exist yet still says where the file
		// belongs; replacing the link with a regular file would break the
		// dotfile manager that made it.
		path = target
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
	}
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	// A temp file of its own: two installs running at once must not share one,
	// and the rename onto the config is still atomic.
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op once the rename has moved it
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// followDanglingLink walks a chain of symlinks to the name at its end, which
// EvalSymlinks refuses to report once that name does not exist. The hop limit
// is the usual guard against a loop.
func followDanglingLink(path string) (string, bool) {
	found := false
	for hop := 0; hop < 32; hop++ {
		next, err := os.Readlink(path)
		if err != nil {
			return path, found
		}
		if !filepath.IsAbs(next) {
			next = filepath.Join(filepath.Dir(path), next)
		}
		path, found = next, true
	}
	return path, found
}

func toAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// ToolNames lists the tools this server exposes, for help text and docs.
func ToolNames() []string {
	names := make([]string, 0, len(tools))
	for _, t := range tools {
		names = append(names, t.Name)
	}
	return names
}
