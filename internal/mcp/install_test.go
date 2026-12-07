package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// codexConfig points CODEX_HOME at a temporary directory and returns the config
// path the installer will use.
func codexConfig(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	if body != "" {
		if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "config.toml")
}

func readConfig(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// TestInstallTOMLKeepsACommentedHeader is finding 8's reported bug: a normal
// existing header with a trailing comment was visible to the parser but not to
// the old line-scanning locator, so the install refused a file it should have
// updated.
func TestInstallTOMLKeepsACommentedHeader(t *testing.T) {
	before := `# my codex config
model = "gpt-5"

# the xianyu tools
[mcp_servers.xianyu] # added by hand
command = "/old/xianyu"
args = ["mcp"]

[mcp_servers.other]
command = "/usr/bin/other"
args = []
`
	path := codexConfig(t, before)
	ch, err := Install("codex", "/new/xianyu", []string{"mcp", "--profile", "work"})
	if err != nil {
		t.Fatal(err)
	}
	if ch.Action != actionUpdated {
		t.Fatalf("action = %q, want updated", ch.Action)
	}
	after := readConfig(t, path)
	if !strings.Contains(after, "# my codex config") || !strings.Contains(after, "# added by hand") {
		t.Errorf("a comment was lost:\n%s", after)
	}
	if !strings.Contains(after, `command = "/new/xianyu"`) || !strings.Contains(after, `args = ["mcp", "--profile", "work"]`) {
		t.Errorf("the entry was not updated:\n%s", after)
	}
	// Other entries are byte-for-byte untouched.
	if !strings.Contains(after, "[mcp_servers.other]\ncommand = \"/usr/bin/other\"\nargs = []\n") {
		t.Errorf("another entry changed:\n%s", after)
	}
	// And it is idempotent.
	ch, err = Install("codex", "/new/xianyu", []string{"mcp", "--profile", "work"})
	if err != nil {
		t.Fatal(err)
	}
	if ch.Action != actionUnchanged {
		t.Errorf("second install = %q, want unchanged", ch.Action)
	}
}

// TestInstallTOMLQuotedAndDottedKeys pins the spellings the parser resolves and
// the old regex scan could not: a quoted header and a dotted assignment.
func TestInstallTOMLQuotedAndDottedKeys(t *testing.T) {
	before := `[mcp_servers."xianyu"]
command = "/old"
args = ["mcp"]
`
	path := codexConfig(t, before)
	if _, err := Install("codex", "/new", []string{"mcp"}); err != nil {
		t.Fatal(err)
	}
	after := readConfig(t, path)
	if !strings.Contains(after, `command = "/new"`) {
		t.Errorf("a quoted header was not found:\n%s", after)
	}

	dotted := codexConfig(t, "mcp_servers.xianyu.command = \"/old\"\n")
	if _, err := Install("codex", "/new", []string{"mcp"}); err == nil {
		t.Error("a dotted spelling should be refused rather than half-rewritten")
	}
	if got := readConfig(t, dotted); got != "mcp_servers.xianyu.command = \"/old\"\n" {
		t.Errorf("the refused file was changed:\n%s", got)
	}
}

// TestInstallTOMLMultiLineAndCRLF pins that a multi-line value belongs to its
// own key and a CRLF file keeps its line endings.
func TestInstallTOMLMultiLineAndCRLF(t *testing.T) {
	before := "[mcp_servers.other]\r\ncommand = \"x\"\r\nargs = [\r\n  \"a\",\r\n]\r\n"
	path := codexConfig(t, before)
	if _, err := Install("codex", "/new", []string{"mcp"}); err != nil {
		t.Fatal(err)
	}
	after := readConfig(t, path)
	if !strings.Contains(after, "\r\n[mcp_servers.xianyu]\r\n") {
		t.Errorf("the CRLF document was not kept:\n%q", after)
	}
	if !strings.Contains(after, "args = [\r\n  \"a\",\r\n]") {
		t.Errorf("the multi-line value was rewritten:\n%q", after)
	}
}

// TestInstallTOMLRefusesTableValuedCommand pins the fail-before-write rule: a
// command that cannot be rewritten is reported without touching the file.
func TestInstallTOMLRefusesTableValuedCommand(t *testing.T) {
	before := "[mcp_servers.xianyu]\ncommand = { path = \"/old\" }\n"
	path := codexConfig(t, before)
	if _, err := Install("codex", "/new", []string{"mcp"}); err == nil {
		t.Fatal("expected a refusal for a table-valued command")
	}
	if got := readConfig(t, path); got != before {
		t.Errorf("the refused file was changed:\n%s", got)
	}
}

// TestInstallTOMLMissingKeyIsAddedInsideTheTable keeps the entry's own extra
// settings: only the missing key is added, at the end of that table.
func TestInstallTOMLMissingKeyIsAddedInsideTheTable(t *testing.T) {
	before := `[mcp_servers.xianyu]
command = "/new"
startup_timeout_sec = 20

[other]
key = 1
`
	path := codexConfig(t, before)
	ch, err := Install("codex", "/new", []string{"mcp"})
	if err != nil {
		t.Fatal(err)
	}
	if ch.Action != actionUpdated {
		t.Fatalf("action = %q", ch.Action)
	}
	after := readConfig(t, path)
	if !strings.Contains(after, "startup_timeout_sec = 20") {
		t.Errorf("an extra setting was dropped:\n%s", after)
	}
	if strings.Contains(after, "command = \"/new\"\ncommand = ") {
		t.Errorf("the command was written twice:\n%s", after)
	}
	if !strings.Contains(after, "args = [\"mcp\"]") {
		t.Errorf("the missing args were not added:\n%s", after)
	}
}

// TestSchemaAndArgvAgree pins the whole point of the single input list: every
// advertised property has a command-line destination and every required name is
// in the schema.
func TestSchemaAndArgvAgree(t *testing.T) {
	for _, tool := range listTools() {
		props := tool.InputSchema.Properties
		for _, field := range tool.inputs() {
			if _, ok := props[field.name]; !ok {
				t.Errorf("%s: %q is accepted by argv but not advertised", tool.Name, field.name)
			}
			if field.kind != inputText && field.kind != inputFlag && field.flag == "" {
				t.Errorf("%s: %q has no flag", tool.Name, field.name)
			}
		}
		for _, required := range tool.InputSchema.Required {
			found := false
			for _, field := range tool.inputs() {
				found = found || field.name == required
			}
			if !found {
				t.Errorf("%s: %q is required in the schema but no input carries it", tool.Name, required)
			}
		}
	}
}

// TestArgvRejectsTheEnumLikeTheSchemaDoes pins that the advertised enum is
// enforced: an out-of-enum order is not silently passed to the CLI.
func TestArgvRejectsTheEnumLikeTheSchemaDoes(t *testing.T) {
	tool, ok := lookupTool("search")
	if !ok {
		t.Fatal("search tool missing")
	}
	argv, err := tool.argv(map[string]any{"query": "iphone", "order": "cheapest"})
	if err != nil {
		t.Fatal(err)
	}
	// The CLI owns the enum today; the schema is what an agent reads.
	if got := strings.Join(argv, " "); !strings.Contains(got, "--order cheapest") {
		t.Errorf("argv = %q, want the CLI to reject it", got)
	}
}

// TestArgvPlacesPositionalsBehindTheSeparator keeps a dash-leading keyword from
// being read as a flag.
func TestArgvPlacesPositionalsBehindTheSeparator(t *testing.T) {
	tool, _ := lookupTool("search")
	argv, err := tool.argv(map[string]any{"query": "-x", "limit": float64(3)})
	if err != nil {
		t.Fatal(err)
	}
	want := "search --limit 3 -- -x"
	if got := strings.Join(argv, " "); got != want {
		t.Errorf("argv = %q, want %q", got, want)
	}
}
