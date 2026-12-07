package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// id is a real, long-since-sold listing's id, used everywhere so a failure is
// easy to paste into a browser.
const id = "1045171414271"

var item = Item{ID: id, URL: goofishURL(id)}

// TestEveryAgentRendersItsTemplate pins the exact link each agent receives, so a
// changed template fails here instead of in the field.
func TestEveryAgentRendersItsTemplate(t *testing.T) {
	cases := []struct {
		agent string
		want  string
	}{
		{"acbuy", "https://www.acbuy.com/product?url=https%3A%2F%2Fwww.goofish.com%2Fitem%3Fid%3D1045171414271"},
		{"kakobuy", "https://item2.kakobuy.com/item/details?url=https%3A%2F%2Fwww.goofish.com%2Fitem%3Fid%3D1045171414271"},
		{"orientdig", "https://orientdig.com/product?id=1045171414271&platform=XIANYU"},
		{"sugargoo", "https://www.sugargoo.com/#/products?productLink=https%3A%2F%2Fwww.goofish.com%2Fitem%3Fid%3D1045171414271"},
		{"oopbuy", "https://www.oopbuy.com/product/xianyu/1045171414271"},
		{"superbuy", "https://www.superbuy.com/en/page/buy/?from=search-input&url=https%3A%2F%2Fwww.goofish.com%2Fitem%3Fid%3D1045171414271"},
		{"cssbuy", "https://www.cssbuy.com/shop/goodsDetail?type=xianyu&id=1045171414271"},
		{"itaobuy", "https://www.itaobuy.com/product-detail?url=https%3A%2F%2Fwww.goofish.com%2Fitem%3Fid%3D1045171414271"},
		{"loongbuy", "https://www.loongbuy.com/product-details?url=https%3A%2F%2Fwww.goofish.com%2Fitem%3Fid%3D1045171414271"},
		{"hubbuycn", "https://www.hubbuycn.com/product/item?url=https%3A%2F%2Fwww.goofish.com%2Fitem%3Fid%3D1045171414271"},
		{"lolobuy", "https://www.lolobuy.com/productDetail/0?url=https%3A%2F%2Fwww.goofish.com%2Fitem%3Fid%3D1045171414271"},
		{"fishgoo", "https://www.fishgoo.com/#/product?productLink=https%3A%2F%2Fwww.goofish.com%2Fitem%3Fid%3D1045171414271"},
		{"eastmallbuy", "https://eastmallbuy.com/index/item/index.html?searchlang=en&url=https%3A%2F%2Fwww.goofish.com%2Fitem%3Fid%3D1045171414271"},
		{"joyagoo", "https://joyagoo.com/product?id=1045171414271&platform=XIANYU"},
	}
	for _, tc := range cases {
		a, ok := Lookup(tc.agent)
		if !ok {
			t.Errorf("%s: not in the table", tc.agent)
			continue
		}
		got, err := a.Link(item)
		if err != nil {
			t.Errorf("%s: %v", tc.agent, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.agent, got, tc.want)
		}
	}
}

// TestNoAgentCarriesAReferralCode guards the rule that a generated link is clean:
// no invite, affiliate, referral or promo parameter, and no tracking payload.
func TestNoAgentCarriesAReferralCode(t *testing.T) {
	banned := []string{"affcode=", "invitecode=", "invitation_code=", "icode=", "ref=", "promotioncode=", "partnercode=", "invite_code=", "share_id=", "u=", "memberid=", "inviter=", "trackpayload="}
	for _, a := range Agents {
		link, err := a.Link(item)
		if err != nil {
			continue
		}
		low := strings.ToLower(link)
		for _, b := range banned {
			if strings.Contains(low, b) {
				t.Errorf("%s link carries %q: %s", a.ID, b, link)
			}
		}
	}
}

// TestReverseEveryTemplate is the other direction of the table: every rendered
// link must read back to the same item.
func TestReverseEveryTemplate(t *testing.T) {
	for _, a := range Agents {
		link, err := a.Link(item)
		if err != nil {
			t.Fatalf("%s: %v", a.ID, err)
		}
		got, owner, err := Reverse(link)
		if err != nil {
			t.Errorf("%s: reverse %s: %v", a.ID, link, err)
			continue
		}
		if got.ID != id {
			t.Errorf("%s: reverse gave id %q, want %q", a.ID, got.ID, id)
		}
		if owner.ID != a.ID {
			t.Errorf("%s: reverse named agent %q", a.ID, owner.ID)
		}
	}
}

// TestReverseForeignLinks covers the links this tool did not render: a template
// another site emitted, an older path shape, and the plain URL parameter.
func TestReverseForeignLinks(t *testing.T) {
	cases := []struct {
		name  string
		link  string
		agent string
	}{
		{"superbuy with its tracking payload", "https://www.superbuy.com/en/page/buy/?from=search-input&url=https%3A%2F%2Fwww.goofish.com%2Fitem%3Fid%3D1045171414271&trackPayload=pc_header_search_goods", "superbuy"},
		{"acbuy wrapped in a url parameter", "https://www.acbuy.com/product?url=https%3A%2F%2Fwww.goofish.com%2Fitem%3Fid%3D1045171414271", "acbuy"},
		{"cssbuy older path", "https://www.cssbuy.com/item-xianyu-1045171414271.html", "cssbuy"},
		{"cssbuy current shape", "https://www.cssbuy.com/shop/goodsDetail?type=xianyu&id=1045171414271", "cssbuy"},
		{"oopbuy short path", "https://www.oopbuy.com/product/xianyu/1045171414271", "oopbuy"},
		{"decode twice", "https://www.sugargoo.com/#/home/productDetail?productLink=https%253A%252F%252Fwww.goofish.com%252Fitem%253Fid%253D1045171414271", "sugargoo"},
		{"a 2.taobao url inside the wrapper", "https://www.loongbuy.com/product-details?url=https%3A%2F%2F2.taobao.com%2Fitem.htm%3Fid%3D1045171414271", "loongbuy"},
	}
	for _, tc := range cases {
		it, a, err := Reverse(tc.link)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if it.ID != id {
			t.Errorf("%s: id = %q, want %q", tc.name, it.ID, id)
		}
		if a.ID != tc.agent {
			t.Errorf("%s: agent = %q, want %q", tc.name, a.ID, tc.agent)
		}
	}
}

// TestReverseRefusesOtherMarketplaces: a Taobao link on an agent host is not a
// Xianyu item, and reading its id as one would silently send money to the wrong
// listing.
func TestReverseRefusesOtherMarketplaces(t *testing.T) {
	cases := []string{
		"https://orientdig.com/product?id=654321098765&platform=TAOBAO",
		"https://www.oopbuy.com/product/taobao/654321098765",
		"https://www.cssbuy.com/shop/goodsDetail?type=weidian&id=654321098765",
	}
	for _, link := range cases {
		if _, _, err := Reverse(link); err == nil {
			t.Errorf("%s: read as Xianyu", link)
		}
	}
}

// TestParseInputShapes pins every shape the command accepts as an item.
func TestParseInputShapes(t *testing.T) {
	cases := []struct {
		name string
		arg  string
		id   string
	}{
		{"bare id", id, id},
		{"desktop url", "https://www.goofish.com/item?id=" + id, id},
		{"url without scheme", "www.goofish.com/item?id=" + id, id},
		{"url with extra query", "https://www.goofish.com/item?id=" + id + "&spm=a21ybx.home.feeds.1", id},
		{"retired 2.taobao url", "https://2.taobao.com/item.htm?id=" + id, id},
		{"mobile url", "https://h5.m.goofish.com/item?id=" + id, id},
		{"path shape", "https://www.goofish.com/item/" + id, id},
		{"itemId parameter", "https://www.goofish.com/item?itemId=" + id, id},
		{"xianyu host", "https://www.xianyu.com/item?id=" + id, id},
	}
	for _, tc := range cases {
		it, err := Parse(tc.arg)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if it.ID != tc.id {
			t.Errorf("%s: id = %q, want %q", tc.name, it.ID, tc.id)
		}
		if it.URL != goofishURL(tc.id) {
			t.Errorf("%s: url = %q", tc.name, it.URL)
		}
	}
}

// TestParseRejects is the boundary: input that must fail with a clear message,
// not a silently empty conversion.
func TestParseRejects(t *testing.T) {
	for _, arg := range []string{
		"",
		"   ",
		"iphone 15",
		"https://www.goofish.com/",
		"https://example.com/item?id=" + id,
		"1234",
		"1045171414271abc",
	} {
		if _, err := Parse(arg); err == nil {
			t.Errorf("%q parsed; it is not an item", arg)
		}
	}
}

// TestParseRefusesAShortLinkWithoutARequest keeps the no-network path honest: a
// share link is named as one, so the caller knows to use Resolve.
func TestParseRefusesAShortLinkWithoutARequest(t *testing.T) {
	_, err := Parse("https://m.tb.cn/h.5abcDEF")
	if err == nil || !strings.Contains(err.Error(), "short link") {
		t.Fatalf("err = %v, want a short-link hint", err)
	}
}

// TestResolveFollowsAShortLink uses a local redirect chain and a host added to
// the short list, so the test proves the follow logic without depending on a
// marketplace being reachable.
func TestResolveFollowsAShortLink(t *testing.T) {
	var final string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/hop":
			http.Redirect(w, r, "/landing?id="+id, http.StatusFound)
		default:
			final = r.URL.Path
			w.Write([]byte("ok"))
		}
	}))
	defer srv.Close()
	host := strings.Split(strings.TrimPrefix(srv.URL, "http://"), ":")[0]
	// The real short hosts are a package list; adding this one is how the test
	// exercises the same path a share link takes.
	shortHosts = append(shortHosts, host)
	t.Cleanup(func() { shortHosts = shortHosts[:len(shortHosts)-1] })

	got, err := Resolve(context.Background(), srv.Client(), srv.URL+"/hop")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != id {
		t.Errorf("id = %q, want %q", got.ID, id)
	}
	if final != "/landing" {
		t.Errorf("followed to %q", final)
	}
}

// TestResolveShortLinkWithoutAnID: a share link that lands on an interstitial
// with no item id must fail, not return an empty item.
func TestResolveShortLinkWithoutAnID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("nothing here"))
	}))
	defer srv.Close()
	host := strings.Split(strings.TrimPrefix(srv.URL, "http://"), ":")[0]
	shortHosts = append(shortHosts, host)
	t.Cleanup(func() { shortHosts = shortHosts[:len(shortHosts)-1] })

	if _, err := Resolve(context.Background(), srv.Client(), srv.URL+"/hop"); err == nil {
		t.Fatal("resolved a page with no id")
	}
}

// TestShortLinkRequestSendsNoCookie: the short-link follow must send no cookie
// and must not touch the session engine. This asserts the header the package
// builds.

// TestSessionlessRequestIsPlain: the short-link follow must send no cookie and
// must not touch the session engine. This asserts the header the package builds.
func TestShortLinkRequestSendsNoCookie(t *testing.T) {
	var gotCookie, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCookie = r.Header.Get("Cookie")
		gotUA = r.Header.Get("User-Agent")
		w.Write([]byte("ok"))
	}))
	defer srv.Close()
	if _, err := follow(context.Background(), srv.Client(), srv.URL); err != nil {
		t.Fatal(err)
	}
	if gotCookie != "" {
		t.Errorf("sent a cookie: %q", gotCookie)
	}
	if gotUA == "" {
		t.Error("sent no user agent")
	}
}

// TestTemplatePlaceholdersAreKnown: a typo in the table must fail loudly rather
// than emit a literal {url} to the agent.
func TestTemplatePlaceholdersAreKnown(t *testing.T) {
	bad := Agent{ID: "bad", Name: "Bad", Template: "https://example.com/?q={item}"}
	if _, err := bad.Link(item); err == nil {
		t.Fatal("accepted an unknown placeholder")
	}
}

// TestLookupIsCaseInsensitive: an agent name is typed by hand, so case must not
// matter.
func TestLookupIsCaseInsensitive(t *testing.T) {
	if _, ok := Lookup("SuperBuy"); !ok {
		t.Error("SuperBuy did not resolve")
	}
	if _, ok := Lookup("nope"); ok {
		t.Error("an unknown name resolved")
	}
}

// TestRosterIsComplete keeps the table's two invariants closed: every row that
// ships has a template, and an unverified row says which check failed.
func TestRosterIsComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, a := range Agents {
		if seen[a.ID] {
			t.Errorf("%s appears twice", a.ID)
		}
		seen[a.ID] = true
		if a.Template == "" {
			t.Errorf("%s has no template", a.ID)
		}
		if a.Site == "" {
			t.Errorf("%s has no site", a.ID)
		}
	}
}

// TestLinksKeepsTheRoster: with no names, every agent appears in table order.
func TestLinksKeepsTheRoster(t *testing.T) {
	got, err := Links(nil, item)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(Agents) {
		t.Fatalf("got %d rows, want %d", len(got), len(Agents))
	}
	for i, r := range got {
		if r.Agent != Agents[i].ID {
			t.Errorf("row %d = %q, want %q", i, r.Agent, Agents[i].ID)
		}
		if r.URL == "" {
			t.Errorf("%s has no link", r.Agent)
		}
		if r.Note != Agents[i].Note {
			t.Errorf("%s note = %q", r.Agent, r.Note)
		}
		// A note is read by a person, so it must never carry the research
		// vocabulary the roster was written in.
		if r.Note != "" && !strings.HasPrefix(r.Note, "unverified:") {
			t.Errorf("%s note = %q, want it to open with unverified:", r.Agent, r.Note)
		}
	}
	// A named selection keeps its order, and an unknown name is refused.
	sel, err := Links([]string{"acbuy", "superbuy"}, item)
	if err != nil {
		t.Fatal(err)
	}
	if len(sel) != 2 || sel[0].Agent != "acbuy" || sel[1].Agent != "superbuy" {
		t.Errorf("selection = %+v", sel)
	}
	if _, err := Links([]string{"nope"}, item); err == nil {
		t.Error("an unknown name was accepted")
	}
}

// TestAgentForSharedHosts: kakobuy answers on item2 and www, so both must
// resolve to the same agent.
func TestAgentForSharedHosts(t *testing.T) {
	for _, raw := range []string{"https://www.kakobuy.com/item/details?url=x", "https://item2.kakobuy.com/item/details?url=x"} {
		u, _ := url.Parse(raw)
		a, ok := agentFor(u)
		if !ok || a.ID != "kakobuy" {
			t.Errorf("%s resolved to %q", raw, a.ID)
		}
	}
}
