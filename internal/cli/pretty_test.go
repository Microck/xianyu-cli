package cli

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/Microck/xianyu-cli/internal/agent"
	"github.com/Microck/xianyu-cli/internal/output"
	"github.com/Microck/xianyu-cli/internal/throttle"
	"github.com/Microck/xianyu-cli/internal/xianyu"
)

// valueStarts returns, for every line of a two-column table, the display cell
// where the value column begins. Lines with no gap are skipped, which keeps a
// wrapped note out of the check.
func valueStarts(t *testing.T, out string) []int {
	t.Helper()
	var starts []int
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		i := strings.Index(line, "  ")
		if i < 0 {
			continue
		}
		rest := line[i:]
		lead := len(rest) - len(strings.TrimLeft(rest, " "))
		starts = append(starts, output.Width(line[:i+lead]))
	}
	return starts
}

// TestItemPrettySharesOneValueColumn pins the demo-GIF bug: the Chinese spec
// labels (two cells per hanzi) and the latin keys (`id`, `agent superbuy`) ended
// their values in different columns.
func TestItemPrettySharesOneValueColumn(t *testing.T) {
	v := itemView{
		Item: xianyu.Item{
			ID:     "1107376368098",
			Title:  "惠普GK400F键盘",
			Price:  70,
			Status: "在卖",
			Seller: "五味子_",
			Views:  8,
			Labels: []xianyu.ItemLabel{{Name: "分类", Value: "键盘"}, {Name: "功能状态", Value: "功能完好无维修"}, {Name: "是否无线", Value: "有线"}, {Name: "键盘类型", Value: "机械键盘"}},
			URL:    "https://www.goofish.com/item?id=1107376368098",
		},
		AgentLinks: []agent.Link{
			{Agent: "superbuy", Name: "Superbuy", URL: "https://www.superbuy.com/en/page/buy/?url=x", Note: "unverified: Superbuy did not confirm the link for a Xianyu item"},
			{Agent: "acbuy", Name: "ACBuy", URL: "https://www.acbuy.com/product?url=x"},
		},
	}
	var buf bytes.Buffer
	v.Pretty(&buf, false)
	out := buf.String()

	starts := valueStarts(t, out)
	if len(starts) < 10 {
		t.Fatalf("too few rows parsed:\n%s", out)
	}
	want := starts[0]
	for i, got := range starts {
		if got != want {
			t.Errorf("row %d value starts at cell %d, row 0 at %d\n%s", i, got, want, out)
		}
	}
}

// TestAgentPrettyNoteIsUserFacing pins the wording the demo showed: the note
// told the reader about "this host" and "the agent's own bundle", which is a
// research note, not a user-facing hint.
func TestAgentPrettyNoteIsUserFacing(t *testing.T) {
	links, err := agent.Links([]string{"superbuy", "cssbuy"}, agent.Item{ID: "1045171414271"})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	agentView{ID: "1045171414271", URL: "https://www.goofish.com/item?id=1045171414271", Links: links}.Pretty(&buf, false)
	out := buf.String()
	for _, internal := range []string{"this host", "the agent's own bundle", "bot check", "bogus URL", "script shell"} {
		if strings.Contains(out, internal) {
			t.Errorf("pretty note keeps an internal phrase %q:\n%s", internal, out)
		}
	}
	if !strings.Contains(out, "unverified") {
		t.Errorf("pretty note does not say unverified:\n%s", out)
	}
	// Every note the table can print must open with the same word, so a reader
	// scans the column rather than reading each line.
	for _, l := range links {
		if !strings.HasPrefix(l.Note, "unverified:") {
			t.Errorf("%s note = %q", l.Agent, l.Note)
		}
	}
}

// TestItemsPrettyAlignsCJKState keeps the listing table straight when a state
// is Chinese ("已售出") and another is the latin default ("live").
func TestItemsPrettyAlignsCJKState(t *testing.T) {
	items := []xianyu.Item{
		{ID: "1098273851711", Price: 26.99, Status: "在卖", Title: "二手机械键盘达尔优"},
		{ID: "918461540893", Price: 40, Title: "捡漏 包邮真机械键盘"},
		{ID: "1043900280659", Price: 43, Status: "已售出", Title: "达尔优Ck520"},
	}
	var buf bytes.Buffer
	itemsPretty(&buf, false, items)
	out := buf.String()
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("lines = %v", out)
	}
	// Every title starts at the same cell, whatever the state before it.
	titleCol := func(line string) int {
		for _, probe := range []string{"TITLE", "二手机械", "捡漏", "达尔优Ck520"} {
			if i := strings.Index(line, probe); i >= 0 {
				return output.Width(line[:i])
			}
		}
		return -1
	}
	first := titleCol(lines[0])
	for i, l := range lines[1:] {
		if got := titleCol(l); got != first {
			t.Errorf("row %d title starts at %d, header at %d\n%s", i, got, first, out)
		}
	}
}

// TestSingleColumnRenderersShareOneValueColumn covers the table the other
// commands print: cooldown, doctor, an auth status, a profile list and a
// seller. They all render through output.Table, and a Chinese key or value in
// any of them used to push the value column right.
func TestSingleColumnRenderersShareOneValueColumn(t *testing.T) {
	now := time.Now()
	views := map[string]interface {
		Pretty(io.Writer, bool)
	}{
		"cooldown": cooldownView{Status: throttle.Status{
			Host: "h5api.m.goofish.com", Blocked: true, BlockedAt: &now, BlockedUntil: &now,
			Remaining: "2h59m", Cause: "RGV587_ERROR::SM", RequestInterval: "2s", File: "/tmp/x.json",
		}},
		"doctor": doctorReport{OK: true, Checks: []doctorCheck{
			{Name: "config", OK: true, Detail: "/home/u/config.toml"},
			{Name: "proxy", OK: true, Detail: "none (direct connection)"},
			{Name: "cooldown", OK: false, Detail: "goofish blocked requests; no requests until 明天 12:00"},
			{Name: "session", OK: true, Detail: "logged in as 小王 (2200000000001)"},
		}},
		"auth": authStatus{Profile: "default", LoggedIn: true, Account: "小王", UserID: "2200000000001", Source: "galleton", UpdatedAt: &now},
		"profile": profileList{
			{Name: "default", Account: "小王", UserID: "2200000000001", Default: true, UpdatedAt: now},
			{Name: "second", Account: "b", UserID: "2", UpdatedAt: now},
		},
		"seller": userView{Seller: xianyu.Seller{ID: "77", Nick: "五味子_", City: "深圳", Items: 12, ReplyRatio: 95, Zhima: true, Tags: []string{"卖家信用极好"}, URL: "https://www.goofish.com/personal?userId=77"}},
	}
	for name, v := range views {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			v.Pretty(&buf, false)
			starts := valueStarts(t, buf.String())
			if len(starts) < 2 {
				t.Skip("one column only")
			}
			for i, got := range starts {
				if got != starts[0] {
					t.Errorf("row %d value starts at cell %d, row 0 at %d\n%s", i, got, starts[0], buf.String())
				}
			}
		})
	}
}
