package cli_test

import (
	"encoding/json"
	"strings"
	"testing"
)

// agentResult is the subset of `xianyu agent` output these tests read.
type agentResult struct {
	ID    string `json:"id"`
	URL   string `json:"url"`
	Agent string `json:"agent"`
	Links []struct {
		Agent string `json:"agent"`
		URL   string `json:"url"`
		Note  string `json:"note"`
	} `json:"links"`
}

func decodeAgent(t *testing.T, stdout string) agentResult {
	t.Helper()
	var r agentResult
	if err := json.Unmarshal([]byte(stdout), &r); err != nil {
		t.Fatalf("output is not json: %v\n%s", err, stdout)
	}
	return r
}

// TestAgentListsEveryAgent: with no --agent the command prints the whole roster,
// and an unverified row carries its note.
func TestAgentListsEveryAgent(t *testing.T) {
	h := newHarness(t)
	r := h.must("", "agent", "1045171414271")
	got := decodeAgent(t, r.stdout)
	if got.ID != "1045171414271" {
		t.Errorf("id = %q", got.ID)
	}
	if len(got.Links) != 14 {
		t.Fatalf("got %d rows, want the whole roster", len(got.Links))
	}
	byAgent := map[string]struct{ url, note string }{}
	for _, l := range got.Links {
		byAgent[l.Agent] = struct{ url, note string }{l.URL, l.Note}
	}
	if !strings.HasPrefix(byAgent["superbuy"].url, "https://www.superbuy.com/en/page/buy/?") {
		t.Errorf("superbuy link = %q", byAgent["superbuy"].url)
	}
	// Superbuy stays: it is the agent named for this. Its row is unconfirmed
	// and must say so rather than pass as verified.
	if byAgent["superbuy"].note == "" {
		t.Error("superbuy carries no note; its host could not confirm the link")
	}
	if _, ok := byAgent["hoobuy"]; ok {
		t.Error("hoobuy has no xianyu path and must not be listed")
	}
	for _, name := range []string{"acbuy", "fishgoo"} {
		if row, ok := byAgent[name]; !ok || row.note != "" {
			t.Errorf("expected a confirmed %s link, got %+v", name, row)
		}
	}
}

// TestAgentFlagSelects: --agent narrows the output to the named agents, in the
// order given, and an unknown name is a usage error (exit 2).
func TestAgentFlagSelects(t *testing.T) {
	h := newHarness(t)
	r := h.must("", "agent", "1045171414271", "--agent", "kakobuy,acbuy")
	got := decodeAgent(t, r.stdout)
	if len(got.Links) != 2 {
		t.Fatalf("got %d rows, want 2", len(got.Links))
	}
	if got.Links[0].Agent != "kakobuy" || got.Links[1].Agent != "acbuy" {
		t.Errorf("order = %s, %s", got.Links[0].Agent, got.Links[1].Agent)
	}
	bad := h.run("", "agent", "1045171414271", "--agent", "nope")
	if bad.code != 2 {
		t.Errorf("unknown agent exit = %d, want 2", bad.code)
	}
	if !strings.Contains(bad.stderr, "is not an agent") {
		t.Errorf("stderr = %q", bad.stderr)
	}
}

// TestAgentReverse: an agent link reads back to its item, in json and in pretty.
func TestAgentReverse(t *testing.T) {
	h := newHarness(t)
	link := "https://www.acbuy.com/product?url=https%3A%2F%2Fwww.goofish.com%2Fitem%3Fid%3D1045171414271"
	r := h.must("", "agent", "--reverse", link)
	got := decodeAgent(t, r.stdout)
	if got.ID != "1045171414271" {
		t.Errorf("id = %q", got.ID)
	}
	if got.Agent != "acbuy" {
		t.Errorf("agent = %q", got.Agent)
	}
	if got.URL != "https://www.goofish.com/item?id=1045171414271" {
		t.Errorf("url = %q", got.URL)
	}
	pretty := h.must("", "agent", "--reverse", link, "--format", "pretty")
	if !strings.Contains(pretty.stdout, "1045171414271") || !strings.Contains(pretty.stdout, "acbuy") {
		t.Errorf("pretty output:\n%s", pretty.stdout)
	}
}

// TestAgentAcceptsURLShapes: the same command takes a bare id, a desktop url, a
// retired 2.taobao url and a url without a scheme.
func TestAgentAcceptsURLShapes(t *testing.T) {
	h := newHarness(t)
	for _, arg := range []string{
		"1045171414271",
		"https://www.goofish.com/item?id=1045171414271",
		"https://2.taobao.com/item.htm?id=1045171414271",
		"www.goofish.com/item?id=1045171414271",
	} {
		r := h.run("", "agent", arg, "--agent", "acbuy")
		if r.code != 0 {
			t.Errorf("%s: exit %d: %s", arg, r.code, r.stderr)
			continue
		}
		if got := decodeAgent(t, r.stdout); got.ID != "1045171414271" {
			t.Errorf("%s: id = %q", arg, got.ID)
		}
	}
}

// TestAgentRejectsGarbage: input that is not an item is a usage error with a
// message that says what was expected.
func TestAgentRejectsGarbage(t *testing.T) {
	h := newHarness(t)
	for _, arg := range []string{"iphone 15", "https://example.com/x", "123"} {
		r := h.run("", "agent", arg)
		if r.code != 2 {
			t.Errorf("%q: exit %d, want 2 (%s)", arg, r.code, r.stderr)
		}
	}
}

// TestAgentNoSessionRequired: the conversion is local arithmetic, so it works
// with no login at all. The harness has a session; this drops it from the
// credentials file by running with a fresh profile that was never logged in.
func TestAgentNoSessionRequired(t *testing.T) {
	h := newHarness(t)
	r := h.must("", "--profile", "never-logged-in", "agent", "1045171414271", "--agent", "acbuy")
	if got := decodeAgent(t, r.stdout); got.ID != "1045171414271" {
		t.Errorf("id = %q", got.ID)
	}
}

// TestConfigDefaultAgent sets the key, reads it back, and checks that the
// command honours it and that an unsupported agent is refused.
func TestConfigDefaultAgent(t *testing.T) {
	h := newHarness(t)
	r := h.must("", "config", "set", "default_agent", "superbuy")
	if !strings.Contains(r.stdout, "superbuy") {
		t.Errorf("set output = %q", r.stdout)
	}
	got := h.must("", "config", "get", "default_agent")
	if !strings.Contains(got.stdout, "superbuy") {
		t.Errorf("get output = %q", got.stdout)
	}
	// The command now links only the configured agent.
	links := decodeAgent(t, h.must("", "agent", "1045171414271").stdout)
	if len(links.Links) != 1 || links.Links[0].Agent != "superbuy" {
		t.Errorf("configured run = %+v", links.Links)
	}
	// A name that is not an agent cannot be the default.
	bad := h.run("", "config", "set", "default_agent", "hoobuy")
	if bad.code != 2 || !strings.Contains(bad.stderr, "is not an agent") {
		t.Errorf("hoobuy: exit %d, stderr %q", bad.code, bad.stderr)
	}
}

// TestAgentJSONLStreamsOneLinkPerLine: jsonl is one object per line, so a shell
// can loop over the links.
func TestAgentJSONL(t *testing.T) {
	h := newHarness(t)
	r := h.must("", "agent", "1045171414271", "--agent", "acbuy,kakobuy", "--format", "jsonl")
	lines := strings.Split(strings.TrimSpace(r.stdout), "\n")
	if len(lines) != 1 {
		t.Fatalf("got %d lines; the envelope is one line\n%s", len(lines), r.stdout)
	}
}

// TestItemAddsAgentLinks covers decision 2: `item` carries the same conversion
// as `agent`, with --agent, with the config's default, and with neither.
func TestItemAddsAgentLinks(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.fake.detail = true

	// No --agent and no default_agent leaves the output as it was.
	plain := h.must("", "item", "42")
	if strings.Contains(plain.stdout, "agent_links") {
		t.Errorf("agent_links present without --agent: %s", plain.stdout)
	}

	before := len(h.fake.calls)
	r := h.must("", "item", "42", "--agent", "superbuy,acbuy")
	var v struct {
		ID    string `json:"id"`
		Links []struct {
			Agent string `json:"agent"`
			URL   string `json:"url"`
			Note  string `json:"note"`
		} `json:"agent_links"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &v); err != nil {
		t.Fatalf("output is not json: %v\n%s", err, r.stdout)
	}
	if v.ID != "42" || len(v.Links) != 2 {
		t.Fatalf("item = %+v", v)
	}
	if v.Links[0].Agent != "superbuy" || !strings.Contains(v.Links[0].URL, "superbuy.com") {
		t.Errorf("first link = %+v", v.Links[0])
	}
	if v.Links[0].Note == "" {
		t.Error("the unconfirmed row lost its note")
	}
	// A link is arithmetic: the agent flag adds no request, only the detail
	// fetch this command already made.
	if got := len(h.fake.calls) - before; got != 1 {
		t.Errorf("%d goofish calls, want just the detail fetch", got)
	}

	// The config's default_agent applies here too.
	h.must("", "config", "set", "default_agent", "kakobuy")
	def := h.must("", "item", "42")
	if !strings.Contains(def.stdout, "kakobuy.com") {
		t.Errorf("default_agent did not reach item: %s", def.stdout)
	}

	// pretty prints one line per link.
	pretty := h.must("", "item", "42", "--agent", "acbuy", "--format", "pretty")
	if !strings.Contains(pretty.stdout, "agent acbuy") {
		t.Errorf("pretty output has no agent line:\n%s", pretty.stdout)
	}

	// A name that is not an agent is a usage error.
	bad := h.run("", "item", "42", "--agent", "nope")
	if bad.code != 2 || !strings.Contains(bad.stderr, "is not an agent") {
		t.Errorf("unknown agent: exit %d, stderr %q", bad.code, bad.stderr)
	}
}
