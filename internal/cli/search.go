package cli

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Microck/xianyu-cli/internal/output"
	"github.com/Microck/xianyu-cli/internal/rates"
	"github.com/Microck/xianyu-cli/internal/xianyu"
)

// searchFlags are the flags `search` takes.
type searchFlags struct {
	priceFrom float64
	priceTo   float64
	order     string
	personal  bool
	freeShip  bool
	days      int
	page      int
	pages     int
	limit     int
}

// maxSearchPages bounds how many pages one command may fetch. Every page is
// one more request to the most defended endpoint goofish has.
const maxSearchPages = 5

func (a *App) bindSearchFlags(cmd *cobra.Command, f *searchFlags) {
	cmd.Flags().Float64Var(&f.priceFrom, "price-from", 0, "minimum price in yuan")
	cmd.Flags().Float64Var(&f.priceTo, "price-to", 0, "maximum price in yuan")
	cmd.Flags().StringVar(&f.order, "order", "", "order: "+strings.Join(xianyu.Orders, ", "))
	cmd.Flags().BoolVar(&f.personal, "personal", false, "only private sellers (quickFilter:filterPersonal)")
	cmd.Flags().BoolVar(&f.freeShip, "free-shipping", false, "only listings that post for free")
	cmd.Flags().IntVar(&f.days, "days", 0, "only listings from the last N days")
	cmd.Flags().IntVar(&f.page, "page", 1, "first result page")
	cmd.Flags().IntVar(&f.pages, "pages", 1, fmt.Sprintf("how many pages to fetch (max %d)", maxSearchPages))
	cmd.Flags().IntVar(&f.limit, "limit", 0, "stop after this many items (0 = whole pages)")
	_ = cmd.RegisterFlagCompletionFunc("order", cobra.FixedCompletions(xianyu.Orders, cobra.ShellCompDirectiveNoFileComp))
}

// toQuery validates the flags into one search request.
func (f searchFlags) toQuery(keyword string) (xianyu.SearchQuery, error) {
	q := xianyu.SearchQuery{
		Keyword:      strings.TrimSpace(keyword),
		PriceMin:     f.priceFrom,
		PriceMax:     f.priceTo,
		Sort:         f.order,
		Personal:     f.personal,
		FreeShipping: f.freeShip,
		PublishDays:  f.days,
		Page:         f.page,
		PerPage:      30,
	}
	if q.Keyword == "" {
		return q, output.Usagef("a search needs some text: xianyu search \"iphone 15\"")
	}
	if f.priceFrom < 0 || f.priceTo < 0 {
		return q, output.Usagef("prices cannot be negative")
	}
	if f.priceTo > 0 && f.priceFrom > f.priceTo {
		return q, output.Usagef("--price-from %v is above --price-to %v", f.priceFrom, f.priceTo)
	}
	if f.days < 0 {
		return q, output.Usagef("--days cannot be negative")
	}
	if f.page < 1 {
		return q, output.Usagef("--page starts at 1")
	}
	if f.pages < 1 {
		return q, output.Usagef("--pages must be at least 1")
	}
	if f.pages > maxSearchPages {
		return q, output.Usagef("--pages is at most %d: every page is one more request to goofish's most defended endpoint, and bursts get the account blocked. Narrow the search or use --page to continue later", maxSearchPages)
	}
	return q, nil
}

// itemsView is a search page as the command prints it: {items, page, total,
// per_page, query}, with a pretty table of the same rows. In jsonl the page
// streams its items, so `--format jsonl` is one listing per line.
type itemsView struct {
	xianyu.SearchPage
	// Rate is the conversion the prices were rendered with; omitted when they
	// stay in yuan.
	Rate *xianyu.Rate `json:"rate,omitempty"`
}

// StreamItems makes `--format jsonl` one item per line, as README promises.
func (v itemsView) StreamItems() []any {
	if len(v.Items) == 0 {
		return nil
	}
	out := make([]any, len(v.Items))
	for i, it := range v.Items {
		out[i] = it
	}
	return out
}

func (v itemsView) Pretty(w io.Writer, color bool) {
	rows := make([][]string, 0, len(v.Items))
	for _, it := range v.Items {
		rows = append(rows, []string{
			it.ID,
			priceCell(it),
			output.Truncate(it.Location, 10),
			output.Truncate(specCell(it), 24),
			output.Truncate(it.Title, 40),
			output.Dim(it.URL, color),
		})
	}
	output.Table(w, color, []string{"ID", "PRICE", "PLACE", "SPEC", "TITLE", "URL"}, rows)
	if v.Total > 0 {
		fmt.Fprintln(w, output.Dim(fmt.Sprintf("%d results reported; page %d fetched%s", v.Total, v.Page, moreHint(v.SearchPage)), color))
	} else {
		fmt.Fprintln(w, output.Dim(fmt.Sprintf("page %d fetched%s", v.Page, moreHint(v.SearchPage)), color))
	}
	rateHint(w, color, v.Rate)
}

// rateHint prints the rate behind a table of converted prices, so the reader
// knows the day it belongs to. Nothing is printed without a conversion.
func rateHint(w io.Writer, color bool, r *xianyu.Rate) {
	if r == nil {
		return
	}
	fmt.Fprintln(w, output.Dim(fmt.Sprintf("prices in %s at 1 CNY = %v %s (%s)", r.Currency, r.Rate, r.Currency, r.Date), color))
}

// moreHint advertises the next page only when the server said there is one.
// It used to fire whenever the page had rows, so the last page of a search
// always promised another, empty one.
func moreHint(p xianyu.SearchPage) string {
	if p.NextPage <= 0 {
		return ""
	}
	return fmt.Sprintf("; more: --page %d", p.NextPage)
}

// priceCell is the PRICE column: the yuan price and, when a conversion was
// asked for, the converted amount next to it in parentheses: "¥299 (€41.50)".
func priceCell(it xianyu.Item) string {
	yuan := "¥" + strconv.FormatFloat(it.Price, 'f', -1, 64)
	if it.Price <= 0 {
		yuan = it.PriceText
		if yuan == "" {
			yuan = "?"
		}
	}
	if it.PriceConverted != nil {
		return yuan + " (" + money(*it.PriceConverted) + ")"
	}
	return yuan
}

// money renders one converted amount with its currency's symbol.
func money(c xianyu.Converted) string {
	return rates.Money{Amount: c.Amount, Currency: c.Currency}.Format()
}

// specCell is the one-line spec summary a table row has room for: condition,
// storage and model joined with dots, in the order a buyer scans them.
func specCell(it xianyu.Item) string {
	var bits []string
	for _, s := range []string{it.Condition, it.Storage, it.Model, it.Brand} {
		if s != "" {
			bits = append(bits, s)
		}
	}
	return strings.Join(bits, " · ")
}

func (a *App) searchCmd() *cobra.Command {
	var f searchFlags
	cmd := &cobra.Command{
		Use:   "search [text...]",
		Short: "Search goofish listings",
		Long: `Search goofish listings by keyword, with the filters the API supports.

Prices are in yuan. --personal and --free-shipping map to the site's
quickFilter fragments, --days to publishDays, and --order to the sort field
(newest is create/desc, the price orders are price/asc and price/desc).

A search needs a logged-in session: goofish refuses signed guest searches with
RGV587 from datacenter addresses and returns nothing useful for guests in
general.

Each row is what the search page shows, not the detail page: condition, brand,
model and storage come from its badges, uploaded is the publish age, dropped_at
and price_drop are the price cuts, and wants is the want count. seller_id is
empty on search, which sends only an opaque seller_ref, so "user show" needs an
id from "item" instead.

Examples:
  xianyu search "iphone 15" --price-to 3000 --order newest --format pretty
  xianyu search 机械键盘 --price-from 200 --personal --limit 10
  xianyu search 相机 --pages 2 --order price_low_to_high`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.requireSession(); err != nil {
				return err
			}
			q, err := f.toQuery(strings.Join(args, " "))
			if err != nil {
				return err
			}
			var items []xianyu.Item
			// The result set is described by the first page: its total match
			// count and its position. Later pages only add rows, and the last
			// page's `next_page` is what decides whether more exist.
			total, first, nextPage := 0, q.Page, 0
			for i := 0; i < f.pages; i++ {
				pageQuery := q
				pageQuery.Page = q.Page + i
				sp, err := a.Client.Search(cmd.Context(), pageQuery)
				if err != nil {
					return err
				}
				if i == 0 {
					total, first = sp.Total, sp.Page
				}
				items = append(items, sp.Items...)
				nextPage = sp.NextPage
				if f.limit > 0 && len(items) >= f.limit {
					break
				}
				if sp.NextPage == 0 {
					break
				}
			}
			if f.limit > 0 && len(items) > f.limit {
				items = items[:f.limit]
			}
			page0 := xianyu.SearchPage{Items: items, Page: first, Total: total, PerPage: q.PerPage, NextPage: nextPage, Query: q.Keyword}
			if err := a.convertItems(cmd.Context(), page0.Items); err != nil {
				return err
			}
			rate, err := a.rate(cmd.Context())
			if err != nil {
				return err
			}
			return a.Printer.Print(itemsView{SearchPage: page0, Rate: rate})
		},
	}
	a.bindSearchFlags(cmd, &f)
	return cmd
}
