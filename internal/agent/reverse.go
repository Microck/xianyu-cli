package agent

import (
	"fmt"
	"net/url"
	"strings"
)

// query reads a link's parameters, including the ones inside a hash route. The
// single-page agents (sugargoo, fishgoo) put the item in
// /#/product?productLink=..., so a plain u.Query() sees nothing.
func query(u *url.URL) url.Values {
	q := u.Query()
	if i := strings.Index(u.Fragment, "?"); i >= 0 {
		if frag, err := url.ParseQuery(u.Fragment[i+1:]); err == nil {
			for k, v := range frag {
				if _, ok := q[k]; !ok {
					q[k] = v
				}
			}
		}
	}
	return q
}

// agentFor names the agent that owns a link, by host. Several agents share a
// host with a subdomain (kakobuy on item2), so the match is on the registrable
// part rather than on an exact hostname.
func agentFor(u *url.URL) (Agent, bool) {
	site, err := url.Parse(u.Scheme + "://" + u.Host)
	if err != nil {
		return Agent{}, false
	}
	host := strings.ToLower(site.Hostname())
	for _, a := range Agents {
		want, err := url.Parse(a.Site)
		if err != nil {
			continue
		}
		registered := registrable(want.Hostname())
		if host == registered || strings.HasSuffix(host, "."+registered) {
			return a, true
		}
	}
	return Agent{}, false
}

// registrable keeps the last two labels, which is what a set of agents on one
// domain (www.x.com, item2.x.com) have in common. It is not a public-suffix
// implementation: every agent host here is a plain .com or .cn name.
func registrable(host string) string {
	parts := strings.Split(strings.ToLower(host), ".")
	if len(parts) <= 2 {
		return strings.Join(parts, ".")
	}
	return strings.Join(parts[len(parts)-2:], ".")
}

// Reverse reads the Goofish item back out of an agent link. A link is read three
// ways, most exact first: the Goofish URL a template wrapped (so a rewritten
// template still reverses), the agent's own platform code and id, and finally a
// bare Goofish URL found anywhere in the link.
func (a Agent) Reverse(u *url.URL) (Item, error) {
	// The wrapped URL is the whole answer when the template carries one.
	q := query(u)
	for _, key := range []string{"url", "productLink", "productUrl", "goodsUrl", "link"} {
		if v := q.Get(key); v != "" {
			if it, err := Parse(v); err == nil {
				return it, nil
			}
			if id := idFromURL(mustParse(v)); id != "" {
				return Item{ID: id, URL: goofishURL(id)}, nil
			}
		}
	}
	// The agent's own shape: a platform parameter plus an id. Every agent that
	// takes an id spells Xianyu as xianyu, so the code is the test, not a
	// per-agent table.
	platform := ""
	for _, key := range []string{"platform", "shop_type", "shoptype", "source", "type"} {
		if v := q.Get(key); v != "" {
			platform = strings.ToLower(v)
			break
		}
	}
	if isXianyuCode(platform) {
		if id := idFromURL(u); id != "" {
			return Item{ID: id, URL: goofishURL(id)}, nil
		}
	}
	// Path-shaped links (oopbuy /product/xianyu/ID, the older cssbuy
	// /item-xianyu-ID.html) name their platform in a path segment.
	if seg, id := pathPlatformAndID(u); isXianyuCode(seg) && id != "" {
		return Item{ID: id, URL: goofishURL(id)}, nil
	}
	// A link that names no platform but wraps a Goofish URL still counts, and a
	// link that names a different marketplace must not be read as Xianyu.
	if platform != "" && !isXianyuCode(platform) {
		return Item{}, fmt.Errorf("%s is a %s link, not a Xianyu one", a.Name, platform)
	}
	if seg, _ := pathPlatformAndID(u); seg != "" && !isXianyuCode(seg) && isPlatformCode(seg) {
		return Item{}, fmt.Errorf("%s is a %s link, not a Xianyu one", a.Name, seg)
	}
	return Item{}, fmt.Errorf("no Xianyu item found in this %s link", a.Name)
}

// isXianyuCode accepts every spelling the agents use for the marketplace.
func isXianyuCode(code string) bool {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "xianyu", "goofish", "xy", "gf", "idle":
		return true
	}
	return false
}

// isPlatformCode names the other marketplaces, so a Taobao link is refused
// rather than read as a Goofish id.
func isPlatformCode(code string) bool {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "taobao", "tb", "tmall", "tm", "weidian", "wd", "micro", "1688", "ali_1688", "alibaba", "al", "albb", "jd":
		return true
	}
	return false
}

// pathPlatformAndID reads a platform segment and an id from a path such as
// /product/xianyu/1045 or /item-xianyu-1045.html.
func pathPlatformAndID(u *url.URL) (platform, id string) {
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	for i, seg := range segs {
		low := strings.ToLower(seg)
		if isXianyuCode(low) || isPlatformCode(low) {
			if i+1 < len(segs) {
				next := strings.TrimSuffix(segs[i+1], ".html")
				if validID(next) == nil {
					return low, next
				}
			}
		}
		// The joined form: item-xianyu-1045171414271.html
		parts := strings.Split(low, "-")
		for j, part := range parts {
			if isXianyuCode(part) || isPlatformCode(part) {
				if j+1 < len(parts) {
					next := strings.TrimSuffix(parts[j+1], ".html")
					if validID(next) == nil {
						return part, next
					}
				}
			}
		}
	}
	return "", ""
}

func mustParse(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil {
		return &url.URL{}
	}
	return u
}

// Reverse converts any agent link back to its Goofish item. It makes no request.
func Reverse(arg string) (Item, Agent, error) {
	u, err := parseURL(strings.TrimSpace(arg))
	if err != nil {
		return Item{}, Agent{}, err
	}
	if isShortLink(u) {
		return Item{}, Agent{}, fmt.Errorf("%s is a short link, not an agent link", u.Host)
	}
	a, ok := agentFor(u)
	if !ok {
		return Item{}, Agent{}, fmt.Errorf("%s is not an agent link. Agents: %s", u.Host, strings.Join(IDs(), ", "))
	}
	it, err := a.Reverse(u)
	if err != nil {
		return Item{}, a, err
	}
	return it, a, nil
}
