package mcp

import (
	"slices"
	"testing"
)

// TestArgvOmitsBooleanValues pins the bug where a boolean flag was emitted as
// `--reverse true`, so cobra read "true" as the command's argument and reported
// "accepts 1 arg(s), received 2".
func TestArgvOmitsBooleanValues(t *testing.T) {
	tool, ok := lookupTool("agent_link")
	if !ok {
		t.Fatal("agent_link is not a tool")
	}
	argv, err := tool.argv(map[string]any{"item": "1045171414271", "reverse": true})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(argv, "true") {
		t.Errorf("a boolean flag carried a value: %q", argv)
	}
	// The flag must still be present, ahead of the -- separator.
	want := []string{"agent", "--reverse", "--", "1045171414271"}
	if !slices.Equal(argv, want) {
		t.Errorf("argv = %q, want %q", argv, want)
	}
}

// TestArgvPutsFlagsBeforePositionals: a positional that carries its own query
// parameters must stay one argument, so flags go first and the value sits behind
// the -- separator.
func TestArgvPutsFlagsBeforePositionals(t *testing.T) {
	tool, _ := lookupTool("search")
	argv, err := tool.argv(map[string]any{"query": "iphone 15", "personal": true})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"search", "--personal", "--", "iphone 15"}
	if !slices.Equal(argv, want) {
		t.Errorf("argv = %q, want %q", argv, want)
	}
}

// TestAgentLinkToolIsListed: the new tool must appear with a schema that names
// its required item, so a harness can call it without guessing.
func TestAgentLinkToolIsListed(t *testing.T) {
	tool, ok := lookupTool("agent_link")
	if !ok {
		t.Fatal("agent_link is not a tool")
	}
	schema := tool.schema()
	if !slices.Contains(schema.Required, "item") {
		t.Errorf("item is not required: %+v", schema.Required)
	}
	for _, name := range []string{"item", "agent", "reverse"} {
		if _, ok := schema.Properties[name]; !ok {
			t.Errorf("property %q is missing", name)
		}
	}
	if got := schema.Properties["reverse"].Type; got != "boolean" {
		t.Errorf("reverse type = %q", got)
	}
}

// TestEveryBooleanArgumentRendersBare is the end-to-end guard for the argv bug:
// every tool argument declared as a boolean must reach the command line as a
// bare flag, never as `--flag true`.
func TestEveryBooleanArgumentRendersBare(t *testing.T) {
	seen := 0
	for _, tool := range listTools() {
		for _, field := range tool.inputs() {
			if field.kind != inputFlag {
				continue
			}
			seen++
			in := map[string]any{}
			for _, req := range tool.schema().Required {
				in[req] = "1045171414271"
			}
			in[field.name] = true
			argv, err := tool.argv(in)
			if err != nil {
				t.Errorf("%s.%s: %v", tool.Name, field.name, err)
				continue
			}
			if !slices.Contains(argv, field.flag) {
				t.Errorf("%s.%s: %q is missing from %q", tool.Name, field.name, field.flag, argv)
			}
			if slices.Contains(argv, "true") {
				t.Errorf("%s.%s: a boolean carried a value: %q", tool.Name, field.name, argv)
			}
			// A true boolean also survives being alone with no other argument.
			solo, err := tool.argv(map[string]any{field.name: true})
			if err != nil && len(tool.schema().Required) == 0 {
				t.Errorf("%s.%s alone: %v", tool.Name, field.name, err)
			}
			if len(tool.schema().Required) == 0 && !slices.Equal(solo, append(tool.command(), field.flag)) {
				t.Errorf("%s.%s alone: argv = %q", tool.Name, field.name, solo)
			}
		}
	}
	if seen < 3 {
		t.Fatalf("found %d boolean arguments, want at least the three the tools declare", seen)
	}
}

// TestItemShowTakesAgent keeps the item tool's new argument declared, so a
// harness can ask for buy links without guessing the name.
func TestItemShowTakesAgent(t *testing.T) {
	tool, ok := lookupTool("item_show")
	if !ok {
		t.Fatal("item_show is not a tool")
	}
	argv, err := tool.argv(map[string]any{"item": "1045171414271", "agent": "superbuy,acbuy"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"item", "--agent", "superbuy,acbuy", "--", "1045171414271"}
	if !slices.Equal(argv, want) {
		t.Errorf("argv = %q, want %q", argv, want)
	}
	if _, ok := tool.schema().Properties["agent"]; !ok {
		t.Error("agent is missing from the item schema")
	}
}

// TestFalseBooleanSendsNothing: an explicit false must leave the flag off. The
// first fix dropped the value but still sent the bare flag, which turns a
// filter on, so an agent asking for false got the opposite.
func TestFalseBooleanSendsNothing(t *testing.T) {
	tool, _ := lookupTool("search")
	argv, err := tool.argv(map[string]any{"query": "x", "personal": false, "new": false})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"search", "--", "x"}
	if !slices.Equal(argv, want) {
		t.Errorf("argv = %q, want %q", argv, want)
	}
}
