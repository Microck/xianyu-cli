package cli

import (
	"context"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/Microck/xianyu-cli/internal/agent"
	"github.com/Microck/xianyu-cli/internal/output"
	"github.com/Microck/xianyu-cli/internal/xianyu"
)

// Hubbuy cards have no href. Collect the destination of each card click
// synchronously so a search doesn't open a tab per listing.
const hubbuyCards = `limit => {
 const cards = document.querySelectorAll('div.group[tabindex="0"]:has(img[src$="/xianyu_icon.png"])')
 if (!cards.length) return false
 const open = window.open
 try {
  const items = Array.from(cards).slice(0, limit || cards.length).map(card => {
   let id = ''
   window.open = href => {
    const target = new URL(href, location.href)
    if (target.origin === location.origin)
     id = target.pathname.match(/^\/en\/product\/7\/(\d+)\/?$/)?.[1] || ''
    return null
   }
   card.click()
   return {
    id,
    title: card.querySelector('[style*="line-clamp"]')?.textContent || '',
    price: card.querySelector('h2')?.textContent || '',
    images: [card.querySelector('img:not([src$="/xianyu_icon.png"])')?.src || '']
   }
  })
  return {items, count: cards.length}
 } finally { window.open = open }
}`

const fishgooDetail = `() => {
 const title = document.querySelector('.product-title-section .goods-name')
 const price = document.querySelector('.price-main')?.textContent
 const link = title?.querySelector('a.original-link')
 if (!link || !price) return false
 return {count: 1, items: [{
  id: new URL(link.href).searchParams.get('id'),
  title: title.firstChild.textContent,
  price,
  images: Array.from(document.querySelectorAll('.thumbnail-list img'), img => img.src)
 }]}
}`

type guestCard struct {
	ID     string   `json:"id"`
	Title  string   `json:"title"`
	Price  string   `json:"price"`
	Images []string `json:"images"`
}

func (c guestCard) item() (xianyu.Item, error) {
	ref, err := agent.Parse(c.ID)
	title := strings.Join(strings.Fields(c.Title), " ")
	if err != nil || ref.ID != c.ID || title == "" {
		return xianyu.Item{}, &xianyu.Error{Kind: xianyu.KindAPIChanged, Msg: "guest listing is missing its item id or title"}
	}
	it := xianyu.Item{ID: ref.ID, URL: ref.URL, Title: title, Currency: "CNY"}
	if text, ok := strings.CutPrefix(strings.TrimSpace(c.Price), "￥"); ok {
		if price, err := strconv.ParseFloat(strings.ReplaceAll(text, ",", ""), 64); err == nil && price > 0 {
			it.Price = price
		}
	}
	for _, image := range c.Images {
		if strings.HasPrefix(image, "https://") {
			it.Images = append(it.Images, image)
		}
	}
	return it, nil
}

func readGuest(ctx context.Context, address, extract string, limit int) (xianyu.SearchPage, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	// Some Linux images ship a Chromium launcher without the browser.
	// Prefer installed Chrome over that launcher when both are on PATH.
	var opts []chromedp.ExecAllocatorOption
	if chrome, err := exec.LookPath("google-chrome"); err == nil {
		opts = append(opts, chromedp.ExecPath(chrome))
	}
	ctx, closeBrowser := chromedp.NewContext(ctx, chromedp.WithAllocatorOptions(opts...))
	defer closeBrowser()
	if err := chromedp.Do(ctx, chromedp.Navigate(address)); err != nil {
		return xianyu.SearchPage{}, &xianyu.Error{Kind: xianyu.KindNetwork, Msg: "could not open the guest page. Check Chrome or Chromium and your connection"}
	}
	type batch struct {
		Count int         `json:"count"`
		Items []guestCard `json:"items"`
	}
	cards, err := chromedp.Run(ctx, chromedp.PollFunction[batch](extract,
		chromedp.WithPollingArgs(limit),
		chromedp.WithPollingInterval(500*time.Millisecond),
		chromedp.WithPollingTimeout(75*time.Second),
	))
	if err != nil || len(cards.Items) == 0 {
		return xianyu.SearchPage{}, &xianyu.Error{Kind: xianyu.KindNetwork, Msg: "the guest page did not return any confirmed listings"}
	}
	items := make([]xianyu.Item, len(cards.Items))
	for i, card := range cards.Items {
		items[i], err = card.item()
		if err != nil {
			return xianyu.SearchPage{}, err
		}
	}
	return xianyu.SearchPage{Items: items, Page: 1, PerPage: cards.Count}, nil
}

func guestSearch(ctx context.Context, q xianyu.SearchQuery, f searchFlags) (xianyu.SearchPage, error) {
	if f.page != 1 || f.pages != 1 || f.priceFrom != 0 || f.priceTo != 0 || f.order != "" || f.region != "" || f.days != 0 || len(q.Conditions) > 0 || f.limit < 0 {
		return xianyu.SearchPage{}, output.Usagef("guest search supports only a keyword and a non-negative --limit")
	}
	return readGuest(ctx, "https://www.hubbuy.com/en/products?keyword="+url.QueryEscape(q.Keyword)+"&channel=7", hubbuyCards, f.limit)
}

func guestItem(ctx context.Context, id string) (xianyu.Item, error) {
	ref, err := agent.Parse(id)
	if err != nil {
		return xianyu.Item{}, output.Usagef("invalid guest item id")
	}
	links, err := agent.Links([]string{"fishgoo"}, ref)
	if err != nil {
		return xianyu.Item{}, err
	}
	page, err := readGuest(ctx, links[0].URL, fishgooDetail, 1)
	if err != nil {
		return xianyu.Item{}, err
	}
	if page.Items[0].ID != id {
		return xianyu.Item{}, &xianyu.Error{Kind: xianyu.KindAPIChanged, Msg: "Fishgoo returned a different item id"}
	}
	return page.Items[0], nil
}
