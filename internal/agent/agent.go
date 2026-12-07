// Package agent turns a Goofish item into a shopping-agent link, and turns a
// shopping-agent link back into the Goofish item.
//
// The conversion is pure string work: no session, no cookie, no mtop call. Only
// a short link (m.tb.cn and friends) needs the network, and that request is a
// plain redirect follow with no credentials.
//
// Every template was read from the agent's own site, not from a third party's
// converter, and carries no referral code. A row with a note is one whose
// Xianyu support is unconfirmed; the note says which check failed, in the words
// a reader of the output sees.
package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// shortLinkTimeout bounds the redirect follow. A share link answers in well
// under a second; a host that does not answer must not hold the command.
const shortLinkTimeout = 10 * time.Second

// goofishURL is the canonical item URL every template receives.
func goofishURL(id string) string { return "https://www.goofish.com/item?id=" + url.QueryEscape(id) }

// Item is one Goofish listing: the numeric id and the canonical URL.
type Item struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

// Agent is one shopping agent and its Xianyu link template. A template holds
// {url} (the escaped Goofish URL) or {id} (the numeric id); nothing else.
type Agent struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Site string `json:"site"`
	// Template is the link the agent takes, with its placeholder.
	Template string `json:"template"`
	// Note is shown to the reader under the link, and says in plain words that
	// this row's support for Xianyu is not confirmed. Empty means confirmed.
	Note string `json:"note,omitempty"`
}

// Agents is every agent that takes a Xianyu item, in a stable order: the
// confirmed rows first, then the ones that could not be confirmed here.
var Agents = []Agent{
	{
		ID: "acbuy", Name: "ACBuy", Site: "https://www.acbuy.com",
		Template: "https://www.acbuy.com/product?url={url}",
	},
	{
		ID: "kakobuy", Name: "KakoBuy", Site: "https://www.kakobuy.com",
		Template: "https://item2.kakobuy.com/item/details?url={url}",
	},
	{
		ID: "orientdig", Name: "OrientDig", Site: "https://orientdig.com",
		Template: "https://orientdig.com/product?id={id}&platform=XIANYU",
	},
	{
		ID: "sugargoo", Name: "Sugargoo", Site: "https://www.sugargoo.com",
		Template: "https://www.sugargoo.com/#/products?productLink={url}",
	},
	{
		ID: "oopbuy", Name: "OopBuy", Site: "https://www.oopbuy.com",
		Template: "https://www.oopbuy.com/product/xianyu/{id}",
	},
	{
		ID: "superbuy", Name: "Superbuy", Site: "https://www.superbuy.com",
		Template: "https://www.superbuy.com/en/page/buy/?from=search-input&url={url}",
		Note:     "unverified: Superbuy did not confirm the link for a Xianyu item",
	},
	{
		ID: "cssbuy", Name: "CSSBuy", Site: "https://www.cssbuy.com",
		Template: "https://www.cssbuy.com/shop/goodsDetail?type=xianyu&id={id}",
		Note:     "unverified: CSSBuy lists Xianyu as an item type but did not confirm the link",
	},
	{
		ID: "itaobuy", Name: "iTaoBuy", Site: "https://www.itaobuy.com",
		Template: "https://www.itaobuy.com/product-detail?url={url}",
		Note:     "unverified: the page loads the same for any URL, so the link is untested",
	},
	{
		ID: "loongbuy", Name: "LoongBuy", Site: "https://www.loongbuy.com",
		Template: "https://www.loongbuy.com/product-details?url={url}",
		Note:     "unverified: the site answered the check with a bot check",
	},
	{
		ID: "hubbuycn", Name: "HubbuyCN", Site: "https://www.hubbuycn.com",
		Template: "https://www.hubbuycn.com/product/item?url={url}",
		Note:     "unverified: the site answered a Xianyu item with not found",
	},
	{
		ID: "lolobuy", Name: "LoloBuy", Site: "https://www.lolobuy.com",
		Template: "https://www.lolobuy.com/productDetail/0?url={url}",
		Note:     "unverified: the page loads the same for any URL, so the link is untested",
	},
	{
		ID: "fishgoo", Name: "Fishgoo", Site: "https://www.fishgoo.com",
		Template: "https://www.fishgoo.com/#/product?productLink={url}",
		Note:     "unverified: the page loads the same for any URL, so the link is untested",
	},
	{
		ID: "eastmallbuy", Name: "EastMallBuy", Site: "https://eastmallbuy.com",
		Template: "https://eastmallbuy.com/index/item/index.html?searchlang=en&url={url}",
		Note:     "unverified: the page loads the same for any URL, so the link is untested",
	},
	{
		ID: "joyagoo", Name: "JoyaGoo", Site: "https://joyagoo.com",
		Template: "https://joyagoo.com/product?id={id}&platform=XIANYU",
		Note:     "unverified: the platform code copies the spelling other agents use",
	},
}

// lookup finds an agent by its id, ignoring case.
func lookup(id string) (Agent, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, a := range Agents {
		if a.ID == id {
			return a, true
		}
	}
	return Agent{}, false
}

// Lookup exposes the table for callers that name an agent (the config key and
// the MCP tool both validate against it).
func Lookup(id string) (Agent, bool) { return lookup(id) }

// IDs lists every agent id in table order.
func IDs() []string {
	out := make([]string, len(Agents))
	for i, a := range Agents {
		out[i] = a.ID
	}
	return out
}

// Link is one agent's link for an item, the shape `agent` and `item` print.
type Link struct {
	Agent string `json:"agent"`
	Name  string `json:"name"`
	URL   string `json:"url"`
	// Note is a short user-facing hint ("unverified: ...") for a row whose
	// Xianyu support is not confirmed, empty otherwise. It is shown under the
	// link in pretty output and kept in JSON so a caller can be warned too.
	Note string `json:"note,omitempty"`
}

// Links builds the links for the named agents in the order given, or every
// agent in table order when names is empty.
func Links(names []string, it Item) ([]Link, error) {
	out := make([]Link, 0, len(Agents))
	add := func(a Agent) error {
		link, err := a.Link(it)
		if err != nil {
			return err
		}
		out = append(out, Link{Agent: a.ID, Name: a.Name, URL: link, Note: a.Note})
		return nil
	}
	if len(names) == 0 {
		for _, a := range Agents {
			if err := add(a); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	for _, name := range names {
		a, ok := lookup(name)
		if !ok {
			return nil, fmt.Errorf("%q is not an agent. Agents: %s", name, strings.Join(IDs(), ", "))
		}
		if err := add(a); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Link builds one agent's link for an item.
func (a Agent) Link(it Item) (string, error) {
	// A link needs a run of digits, not the parse-time length floor: the caller
	// already holds an id another command accepted, and the marketplace does
	// not promise an id length.
	if !digitsOnly(it.ID) {
		return "", fmt.Errorf("%q is not a goofish item id (digits only)", it.ID)
	}
	out := strings.ReplaceAll(a.Template, "{url}", url.QueryEscape(goofishURL(it.ID)))
	out = strings.ReplaceAll(out, "{id}", url.QueryEscape(it.ID))
	// A template that still holds a placeholder is a bug in the table, not in
	// the caller's input.
	if strings.ContainsAny(out, "{}") {
		return "", fmt.Errorf("agent %s: template %q has an unknown placeholder", a.ID, a.Template)
	}
	return out, nil
}

// validID accepts a Goofish item id as a user types one: digits only, at least
// six of them. The floor is what tells an id from a word, so `agent iphone 15`
// is a usage error rather than a search for an id called "iphone".
func validID(id string) error {
	if id == "" {
		return errors.New("an item id is required")
	}
	if len(id) < 6 {
		return fmt.Errorf("%q is too short for a goofish item id", id)
	}
	if !digitsOnly(id) {
		return fmt.Errorf("%q is not a goofish item id (digits only)", id)
	}
	return nil
}

// digitsOnly reports whether id is a non-empty run of digits.
func digitsOnly(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// shortHosts are the link shorteners Goofish and Taobao share; a link on one of
// them needs one redirect follow before it names an item.
var shortHosts = []string{"m.tb.cn", "e.tb.cn", "tb.cn", "qr.taobao.com", "s.click.taobao.com"}

func isShortLink(u *url.URL) bool {
	h := strings.ToLower(u.Hostname())
	for _, s := range shortHosts {
		if h == s || strings.HasSuffix(h, "."+s) {
			return true
		}
	}
	return false
}

// idFromURL reads an item id from any URL shape Goofish or Taobao uses:
// goofish.com/item?id=, 2.taobao.com/item.htm?id=, the /item/123 form, and the
// mobile share pages that carry the id in a query.
func idFromURL(u *url.URL) string {
	q := u.Query()
	for _, key := range []string{"id", "itemId", "item_id", "itemID"} {
		if v := q.Get(key); v != "" {
			if validID(v) == nil {
				return v
			}
		}
	}
	// /item/1045171414271 and /item/1045171414271.htm
	for _, seg := range strings.Split(strings.Trim(u.Path, "/"), "/") {
		seg = strings.TrimSuffix(seg, ".htm")
		if validID(seg) == nil {
			return seg
		}
	}
	return ""
}

// hosts that own a Goofish item, including the retired 2.taobao.com shape.
func isGoofishHost(h string) bool {
	h = strings.ToLower(h)
	switch {
	case h == "goofish.com", strings.HasSuffix(h, ".goofish.com"):
		return true
	case h == "2.taobao.com":
		return true
	case h == "xianyu.com", strings.HasSuffix(h, ".xianyu.com"):
		return true
	}
	return false
}

// Parse reads an item from a bare id or any Goofish URL. It does no network, so
// a short link is rejected here with the hint to use Resolve.
func Parse(arg string) (Item, error) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return Item{}, errors.New("an item is required: an id, a goofish url, or an agent link")
	}
	if validID(arg) == nil {
		return Item{ID: arg, URL: goofishURL(arg)}, nil
	}
	u, err := parseURL(arg)
	if err != nil {
		return Item{}, err
	}
	if isShortLink(u) {
		return Item{}, fmt.Errorf("%s is a short link; resolving it needs a request", u.Host)
	}
	// An agent link is a shape Parse also accepts, so `agent --reverse` and
	// `agent <link>` agree about what a link is.
	if a, ok := agentFor(u); ok {
		if it, err := a.Reverse(u); err == nil {
			return it, nil
		}
	}
	if !isGoofishHost(u.Hostname()) {
		// Taobao's item host also serves Xianyu's retired links, which
		// isGoofishHost already covers through 2.taobao.com.
		return Item{}, fmt.Errorf("%s is not a goofish link", u.Host)
	}
	id := idFromURL(u)
	if id == "" {
		return Item{}, fmt.Errorf("%s holds no item id", arg)
	}
	return Item{ID: id, URL: goofishURL(id)}, nil
}

// parseURL accepts a URL with or without its scheme, so a pasted
// "www.goofish.com/item?id=1" works.
func parseURL(arg string) (*url.URL, error) {
	if strings.Contains(arg, "://") {
		return url.Parse(arg)
	}
	u, err := url.Parse("https://" + arg)
	if err != nil {
		return nil, fmt.Errorf("%q is not a url", arg)
	}
	return u, nil
}

// Resolve reads an item from an id, a URL, or a short link. Only a short link
// makes a request, and that request carries no cookie and no session: it follows
// redirects to read the Location the shortener returns.
func Resolve(ctx context.Context, client *http.Client, arg string) (Item, error) {
	it, err := Parse(arg)
	if err == nil {
		return it, nil
	}
	u, uerr := parseURL(strings.TrimSpace(arg))
	if uerr != nil || !isShortLink(u) {
		return Item{}, err
	}
	target, err := follow(ctx, client, u.String())
	if err != nil {
		return Item{}, err
	}
	final, err := url.Parse(target)
	if err != nil {
		return Item{}, fmt.Errorf("the short link resolved to %q, which is not a url", target)
	}
	id := idFromURL(final)
	if id == "" {
		// The shortener can land on an interstitial that holds the real URL in
		// a query parameter rather than in the path.
		for _, key := range []string{"url", "redirect", "target"} {
			if v := final.Query().Get(key); v != "" {
				if inner, err := Parse(v); err == nil {
					return inner, nil
				}
			}
		}
		return Item{}, fmt.Errorf("the short link resolved to %s, which holds no item id", final.Host)
	}
	return Item{ID: id, URL: goofishURL(id)}, nil
}

// follow returns the final URL of a redirect chain without reading a body. The
// request is a plain GET with no cookie, since m.tb.cn answers a HEAD with the
// same Location but some hops do not.
func follow(ctx context.Context, client *http.Client, raw string) (string, error) {
	if client == nil {
		client = &http.Client{
			Timeout:       shortLinkTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return nil },
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "xianyu-cli")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("the short link could not be resolved: %w", err)
	}
	defer resp.Body.Close()
	// Drain a little so the connection can be reused, but never the whole page:
	// the body is irrelevant and can be megabytes.
	_, _ = io.CopyN(io.Discard, resp.Body, 4096)
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("the short link answered %s", resp.Status)
	}
	return resp.Request.URL.String(), nil
}
