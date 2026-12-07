package mcp

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Tool is one MCP tool: a command path, an ordered list of inputs, and the
// schema derived from that same list. One declaration is the whole definition,
// so a flag cannot exist in the schema but not in the argv builder (or the other
// way round).
type Tool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	InputSchema schema `json:"inputSchema"`
}

// input is one tool argument: its name, its type, how it is described, and where
// it lands on the command line. Exactly one of flag and positional is set.
type input struct {
	name     string
	kind     inputKind
	desc     string
	enum     []string
	flag     string
	required bool
}

type inputKind int

const (
	inputText inputKind = iota
	inputNumber
	inputInteger
	inputFlag
)

// argv renders one command line from validated input. Only the values the input
// carries are emitted, so the CLI's own defaults still apply; positionals go
// last behind --, so a keyword or an id that starts with a dash is never read
// as a flag.
func (t Tool) argv(in map[string]any) ([]string, error) {
	if in == nil {
		in = map[string]any{}
	}
	if err := t.InputSchema.validate(in); err != nil {
		return nil, err
	}
	out := t.command()
	var rest []string
	for _, field := range t.inputs() {
		value, ok := in[field.name]
		if !ok || value == nil {
			continue
		}
		rendered, isPositional, err := field.render(value)
		if err != nil {
			return nil, err
		}
		if isPositional {
			rest = append(rest, rendered)
			continue
		}
		if rendered == "" {
			continue
		}
		out = append(out, field.flag, rendered)
	}
	if len(rest) > 0 {
		out = append(out, "--")
		out = append(out, rest...)
	}
	return out, nil
}

// render converts one input value to its command-line text. A positional is
// returned separately so it can be placed behind --.
func (f input) render(value any) (text string, positional bool, err error) {
	switch f.kind {
	case inputFlag:
		on, ok := value.(bool)
		if !ok {
			return "", false, fmt.Errorf("argument %q must be a boolean, got %T", f.name, value)
		}
		if !on {
			return "", false, nil
		}
		return "true", false, nil
	case inputNumber, inputInteger:
		n, err := numberValue(f.name, value)
		if err != nil {
			return "", false, err
		}
		if f.kind == inputInteger && n != float64(int64(n)) {
			return "", false, fmt.Errorf("argument %q must be a whole number, got %v", f.name, value)
		}
		if f.kind == inputInteger {
			return strconv.FormatInt(int64(n), 10), false, nil
		}
		return strconv.FormatFloat(n, 'f', -1, 64), false, nil
	default:
		s, ok := value.(string)
		if !ok {
			return "", false, fmt.Errorf("argument %q must be a string, got %T", f.name, value)
		}
		if s == "" && f.required {
			return "", false, fmt.Errorf("argument %q must not be empty", f.name)
		}
		return s, f.flag == "", nil
	}
}

func numberValue(name string, value any) (float64, error) {
	n, ok := value.(float64)
	if !ok {
		return 0, fmt.Errorf("argument %q must be a number, got %T", name, value)
	}
	return n, nil
}

// schema derives the JSON Schema from the same input list, so the advertised
// types, enums and required names cannot drift from what argv accepts.
func (t Tool) schema() schema {
	properties := props{}
	var required []string
	for _, field := range t.inputs() {
		properties[field.name] = field.property()
		if field.required {
			required = append(required, field.name)
		}
	}
	return schema{Type: "object", Properties: properties, Required: required}
}

func (f input) property() property {
	p := property{Description: f.desc, Enum: f.enum}
	switch f.kind {
	case inputText:
		p.Type = "string"
	case inputNumber:
		p.Type = "number"
	case inputInteger:
		p.Type = "integer"
	case inputFlag:
		p.Type = "boolean"
	}
	return p
}

func (t Tool) inputs() []input { return toolInputs[t.Name] }
func (t Tool) command() []string {
	return toolCommands[t.Name]
}

// withheld names the commands that will not be tools, with the reason an agent
// gets when it asks for one. Actions that reach another person or change the
// account stay in the hands of the person at the terminal.
var withheld = []struct{ name, why string }{
	{"item_publish", "publishing an item changes the account in public; run `xianyu item publish` yourself"},
	{"item_delete", "deleting an item cannot be undone; run `xianyu item delete` yourself"},
	{"item_favorite", "favoriting changes the account and notifies the seller; run `xianyu item favorite` yourself"},
	{"chat_send", "sending a message reaches a real person; run `xianyu chat send` yourself"},
	{"auth_login", "logging in changes the stored session; run `xianyu auth login` yourself"},
}

// tools are the eight declarations, in the order the server lists them.
var tools = []Tool{
	{
		Name: "search",
		Description: "Search Xianyu (Goofish) listings. Mirrors `xianyu search`; returns {items:[...],page,total}. " +
			"A search row fills what the search page shows: condition, brand, model and storage come from its badges, " +
			"uploaded is the publish age, dropped_at and price_drop the price cuts, wants the want count. " +
			"seller_id is empty on search (only the detail call returns the numeric userId); seller_ref is an opaque handle, not a userId. Needs a logged-in session.",
	},
	{Name: "item_show", Description: "Show one listing in full: price of record, spec lines, description, seller. Mirrors `xianyu item`."},
	{Name: "user_show", Description: "Show a seller's public profile: nickname, city, listing count, credit tags. Mirrors `xianyu user show`."},
	{Name: "user_items", Description: "List a seller's live listings. Mirrors `xianyu user items`. currency converts their prices."},
	{Name: "me_show", Description: "Show the logged-in account's own profile. Mirrors `xianyu me show`."},
	{Name: "me_listings", Description: "List the logged-in account's own listings. Mirrors `xianyu me listings`. currency converts their prices."},
	{Name: "me_favorites", Description: "List the items the account favorited. Mirrors `xianyu me favorites`. currency converts their prices."},
	{Name: "auth_status", Description: "Report whether the stored session works, without a network round trip unless check is set. Mirrors `xianyu auth status`."},
}

var toolCommands = map[string][]string{
	"search":       {"search"},
	"item_show":    {"item"},
	"user_show":    {"user", "show"},
	"user_items":   {"user", "items"},
	"me_show":      {"me", "show"},
	"me_listings":  {"me", "listings"},
	"me_favorites": {"me", "favorites"},
	"auth_status":  {"auth", "status"},
}

// toolInputs is the one ordered list per tool. An argument's type, description
// and destination live together, so the schema and the argv builder cannot
// disagree about it.
// currencyInput is the optional argument every price-printing tool carries, so
// an agent can read prices in the currency the person thinks in.
func currencyInput(desc string) input {
	return input{name: "currency", kind: inputText, desc: desc, flag: "--currency"}
}

var toolInputs = map[string][]input{
	"search": {
		{name: "query", kind: inputText, desc: "keywords to search for", required: true},
		{name: "price_from", kind: inputNumber, desc: "minimum price in yuan", flag: "--price-from"},
		{name: "price_to", kind: inputNumber, desc: "maximum price in yuan", flag: "--price-to"},
		{name: "order", kind: inputText, desc: "result order", enum: []string{"relevance", "newest", "price_low_to_high", "price_high_to_low"}, flag: "--order"},
		{name: "personal", kind: inputFlag, desc: "only private sellers", flag: "--personal"},
		{name: "free_shipping", kind: inputFlag, desc: "only listings that post for free", flag: "--free-shipping"},
		{name: "days", kind: inputInteger, desc: "only listings from the last N days", flag: "--days"},
		{name: "page", kind: inputInteger, desc: "first result page (1 or above)", flag: "--page"},
		{name: "pages", kind: inputInteger, desc: "how many pages to fetch (1 to 5)", flag: "--pages"},
		{name: "limit", kind: inputInteger, desc: "stop after this many items (0 = whole pages)", flag: "--limit"},
		currencyInput("convert prices into this currency (EUR, USD, JPY...)"),
	},
	"item_show": {
		{name: "item", kind: inputText, desc: "numeric item id or a www.goofish.com/item?id=... url", required: true},
		currencyInput("convert prices into this currency (EUR, USD, JPY...)"),
	},
	"user_show": {
		{name: "user", kind: inputText, desc: "numeric user id (the `userId` on a goofish profile url)", required: true},
	},
	"user_items": {
		{name: "user", kind: inputText, desc: "numeric user id", required: true},
		{name: "page", kind: inputInteger, desc: "result page", flag: "--page"},
		{name: "limit", kind: inputInteger, desc: "listings per page (page size, not a total)", flag: "--limit"},
		currencyInput("convert prices into this currency (EUR, USD, JPY...)"),
	},
	"me_show": {},
	"me_listings": {
		{name: "page", kind: inputInteger, desc: "result page", flag: "--page"},
		{name: "limit", kind: inputInteger, desc: "listings per page (page size, not a total)", flag: "--limit"},
		currencyInput("convert prices into this currency (EUR, USD, JPY...)"),
	},
	"me_favorites": {
		{name: "page", kind: inputInteger, desc: "result page", flag: "--page"},
		{name: "limit", kind: inputInteger, desc: "items per page (page size, not a total)", flag: "--limit"},
		currencyInput("convert prices into this currency (EUR, USD, JPY...)"),
	},
	"auth_status": {
		{name: "check", kind: inputFlag, desc: "ask the session engine and goofish whether the session still works", flag: "--check"},
	},
}

// listTools returns every tool with its schema filled in from its inputs.
func listTools() []Tool {
	out := make([]Tool, len(tools))
	for i, t := range tools {
		t.InputSchema = t.schema()
		out[i] = t
	}
	return out
}

func lookupTool(name string) (Tool, bool) {
	for _, t := range listTools() {
		if t.Name == name {
			return t, true
		}
	}
	return Tool{}, false
}

// Schema

type schema struct {
	Type                 string   `json:"type"`
	Properties           props    `json:"properties"`
	Required             []string `json:"required,omitempty"`
	AdditionalProperties bool     `json:"additionalProperties"`
}

type props map[string]property

type property struct {
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Enum        []string `json:"enum,omitempty"`
}

// validate rejects unknown, null and missing keys before anything reaches the
// CLI, so a mistyped argument names itself instead of being silently dropped.
func (s schema) validate(in map[string]any) error {
	var unknown []string
	for k, v := range in {
		if _, ok := s.Properties[k]; !ok {
			unknown = append(unknown, k)
			continue
		}
		// An explicit null is a mistake, not an omission: passing it for a
		// required argument would otherwise reach the CLI as a missing one.
		if v == nil {
			return fmt.Errorf("argument %q must not be null; leave it out instead", k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		known := make([]string, 0, len(s.Properties))
		for k := range s.Properties {
			known = append(known, k)
		}
		sort.Strings(known)
		return fmt.Errorf("unknown argument %s. Accepted: %s", strings.Join(quoteAll(unknown), ", "), strings.Join(known, ", "))
	}
	for _, r := range s.Required {
		if _, ok := in[r]; !ok {
			return fmt.Errorf("argument %q is required", r)
		}
	}
	return nil
}

func quoteAll(ss []string) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = strconv.Quote(s)
	}
	return out
}
