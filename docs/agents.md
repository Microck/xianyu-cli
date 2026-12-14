# Agent links

`xianyu agent` turns a listing into a shopping-agent link, so the agent can buy
the item for you. It also reads an agent link back into the listing.

The conversion is local: an item id and a URL template. It needs no session, no
cookie and no mtop call, so it works before you log in, during a cooldown, and
from a machine that has never signed in.

## Guest browsing

```bash
xianyu search "Alpha M65" --guest --limit 5 --format pretty
xianyu item 1105114618463 --guest
```

The CLI starts Chrome or Chromium with a fresh temporary profile. Search
reads the first batch of Xianyu cards on Hubbuy, including the item id from
each card's destination. Pass that id to `item --guest` to read the title,
price and available photos on Fishgoo. A price of zero means unknown.
The sites can translate titles and take up to a minute to show results.

### Manual browsing

Open the [guest browser](https://xianyu.micr.dev/guest-browse.html) or open
[`guest-browse.html`](../docs-site/public/guest-browse.html) from a checkout.
Search on Hubbuy, click a Xianyu result and copy the new tab's address.
Paste it into the helper and choose **View**. If Hubbuy asks you to sign in,
the address can still contain the item id in its `redirect` parameter.

The page reads the id locally and opens Fishgoo with a clean Goofish item
URL. You can also paste a Goofish item URL or a numeric id. If you already
have the id, `xianyu agent 1098963057846 --agent fishgoo` prints the same link.
Coverage and prices depend on the two sites.

## Convert an item

Run the command with an item id, a Goofish URL, a retired `2.taobao.com` URL, or
an `m.tb.cn` share link:

```bash
xianyu agent 1045171414271
xianyu agent https://www.goofish.com/item?id=1045171414271 --agent superbuy
xianyu agent https://m.tb.cn/h.5abcDEF --agent kakobuy,acbuy
xianyu agent 1045171414271 --agent sugargoo,oopbuy --format pretty
```

With no `--agent`, the command prints every agent. A row whose Xianyu support
could not be confirmed carries a note under its link, and the note opens
`unverified:` so a link is never presented as certain when it is not.

A share link is the one case that touches the network. The command follows its
redirects once, with no cookie and no session, to learn the item id.

Set a default so the bare command is one link:

```bash
xianyu config set default_agent superbuy
xianyu agent 1045171414271
```

The same name works on `item`, which then adds an `agent_links` array to its
output:

```bash
xianyu item 1045171414271 --agent superbuy,acbuy --format pretty
```

## Read a link back

```bash
xianyu agent --reverse "https://www.acbuy.com/product?url=https%3A%2F%2Fwww.goofish.com%2Fitem%3Fid%3D1045171414271"
```

The result holds the item id, the canonical Goofish URL, and the agent the link
belongs to. A link for another marketplace, such as a Taobao or Weidian item on
the same agent site, is refused rather than read as a Goofish id.

## Reference

A row with a `note` is unverified. The agent's site did not answer a Xianyu item
in a way that proved the link works, and the note says which check failed. A row
without a note answered a Xianyu item directly.

| agent | template | note |
|---|---|---|
| `acbuy` | `https://www.acbuy.com/product?url={url}` | |
| `kakobuy` | `https://item2.kakobuy.com/item/details?url={url}` | |
| `orientdig` | `https://orientdig.com/product?id={id}&platform=XIANYU` | |
| `sugargoo` | `https://www.sugargoo.com/#/products?productLink={url}` | |
| `oopbuy` | `https://www.oopbuy.com/product/xianyu/{id}` | |
| `fishgoo` | `https://www.fishgoo.com/#/product?productLink={url}` | |
| `superbuy` | `https://www.superbuy.com/en/page/buy/?from=search-input&url={url}` | unverified: Superbuy did not confirm the link for a Xianyu item |
| `cssbuy` | `https://www.cssbuy.com/shop/goodsDetail?type=xianyu&id={id}` | unverified: CSSBuy lists Xianyu as an item type but did not confirm the link |
| `itaobuy` | `https://www.itaobuy.com/product-detail?url={url}` | unverified: the page loads the same for any URL, so the link is untested |
| `loongbuy` | `https://www.loongbuy.com/product-details?url={url}` | unverified: the site answered the check with a bot check |
| `hubbuycn` | `https://www.hubbuycn.com/product/item?url={url}` | unverified: the site answered a Xianyu item with not found |
| `lolobuy` | `https://www.lolobuy.com/productDetail/0?url={url}` | unverified: the page loads the same for any URL, so the link is untested |
| `eastmallbuy` | `https://eastmallbuy.com/index/item/index.html?searchlang=en&url={url}` | unverified: the page loads the same for any URL, so the link is untested |
| `joyagoo` | `https://joyagoo.com/product?id={id}&platform=XIANYU` | unverified: the platform code copies the spelling other agents use |

`{url}` is the canonical item URL, escaped. `{id}` is the numeric id.

## Clean links

A generated link carries no referral, affiliate, invite or promo code, and no
tracking payload. The command builds the parameters it needs and nothing else.
When you paste a link another site generated, the reverse direction ignores the
extra parameters, so a link that does carry a code still reads back correctly.

## Related

- [commands.md](commands.md) documents the flags.
- [cli-spec.md](cli-spec.md) is the interface contract.
