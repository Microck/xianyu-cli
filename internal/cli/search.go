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
	// quick holds one entry per checkbox flag (--personal, --free-shipping...).
	quick  map[string]*bool
	days   int
	region string
	page   int
	pages  int
	limit  int
}

// maxSearchPages bounds how many pages one command may fetch. Every page is
// one more request to the most defended endpoint goofish has.
const maxSearchPages = 5

// publishDayChoices are the ages the site's own picker offers. The endpoint
// takes any number of days, so --days is not limited to these; they are only
// what the web page shows.
var publishDayChoices = []string{"3", "7", "14"}

func (a *App) bindSearchFlags(cmd *cobra.Command, f *searchFlags) {
	cmd.Flags().Float64Var(&f.priceFrom, "price-from", 0, "minimum price in yuan")
	cmd.Flags().Float64Var(&f.priceTo, "price-to", 0, "maximum price in yuan")
	cmd.Flags().StringVar(&f.order, "order", "", "order: "+strings.Join(xianyu.Orders, ", "))
	// One flag per checkbox the site's own filter panel offers, in the panel's
	// own order.
	f.quick = make(map[string]*bool, len(xianyu.QuickFilters))
	for _, qf := range xianyu.QuickFilters {
		on := new(bool)
		f.quick[qf.Flag] = on
		cmd.Flags().BoolVar(on, qf.Flag, false, qf.Label)
	}
	cmd.Flags().IntVar(&f.days, "days", 0, "only listings published in the last N days (the site offers "+strings.Join(publishDayChoices, ", ")+")")
	cmd.Flags().StringVar(&f.region, "region", "", "only listings from a place: PROVINCE[/CITY[/AREA]] in Chinese (浙江, 浙江/杭州)")
	cmd.Flags().IntVar(&f.page, "page", 1, "first result page")
	cmd.Flags().IntVar(&f.pages, "pages", 1, fmt.Sprintf("how many pages to fetch (max %d)", maxSearchPages))
	cmd.Flags().IntVar(&f.limit, "limit", 0, "stop after this many items (0 = whole pages)")
	_ = cmd.RegisterFlagCompletionFunc("order", cobra.FixedCompletions(xianyu.Orders, cobra.ShellCompDirectiveNoFileComp))
}

// conditions turns the set flags into the quickFilter fragments, in the site's
// own order whatever order they were given in.
func (f searchFlags) conditions() []string {
	var out []string
	for _, qf := range xianyu.QuickFilters {
		if set := f.quick[qf.Flag]; set != nil && *set {
			out = append(out, qf.Value)
		}
	}
	return out
}

// parseRegion reads PROVINCE[/CITY[/AREA]] into the place filter the payload
// takes. A slash cannot appear in a Chinese place name, so the split is safe.
func parseRegion(raw string) (xianyu.Division, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return xianyu.Division{}, nil
	}
	parts := strings.Split(raw, "/")
	if len(parts) > 3 {
		return xianyu.Division{}, output.Usagef("--region takes PROVINCE, PROVINCE/CITY or PROVINCE/CITY/AREA, got %q", raw)
	}
	var d xianyu.Division
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			return xianyu.Division{}, output.Usagef("--region has an empty part: %q", raw)
		}
		switch i {
		case 0:
			d.Province = p
		case 1:
			d.City = p
		case 2:
			d.Area = p
		}
	}
	return d, nil
}

// toQuery validates the flags into one search request.
func (f searchFlags) toQuery(keyword string) (xianyu.SearchQuery, error) {
	division, err := parseRegion(f.region)
	if err != nil {
		return xianyu.SearchQuery{}, err
	}
	q := xianyu.SearchQuery{
		Keyword:     strings.TrimSpace(keyword),
		PriceMin:    f.priceFrom,
		PriceMax:    f.priceTo,
		Sort:        f.order,
		Conditions:  f.conditions(),
		PublishDays: f.days,
		Division:    division,
		Page:        f.page,
		PerPage:     30,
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
			output.Truncate(badgeCell(it), 16),
			output.Truncate(it.Title, 40),
			output.Dim(it.URL, color),
		})
	}
	output.Table(w, color, []string{"ID", "PRICE", "PLACE", "SPEC", "BADGES", "TITLE", "URL"}, rows)
	if v.Total > 0 {
		fmt.Fprintln(w, output.Dim(fmt.Sprintf("%d results reported; page %d fetched%s", v.Total, v.Page, moreHint(v.SearchPage)), color))
	} else {
		fmt.Fprintln(w, output.Dim(fmt.Sprintf("page %d fetched%s", v.Page, moreHint(v.SearchPage)), color))
	}
	rateHint(w, color, v.Rate)
}

// badgeCell is the one-line badge summary a table row has room for: the facts
// the image badges carry, then the video flag. Empty when a row has none, so
// the column stays out of the way.
func badgeCell(it xianyu.Item) string {
	var bits []string
	if it.FreeShipping {
		bits = append(bits, "包邮")
	}
	if it.Appraised {
		bits = append(bits, "验货宝")
	}
	if it.Curated {
		bits = append(bits, "严选")
	}
	if it.HasVideo {
		bits = append(bits, "video")
	}
	return strings.Join(bits, " ")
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
	var guest bool
	cmd := &cobra.Command{
		Use:   "search [text...]",
		Short: "Search goofish listings",
		Long: `Search goofish listings by keyword, with the filters the site's own
search page offers.

Prices are in yuan. The checkbox filters map one to one onto the site's
quickFilter fragments (--personal is filterPersonal, --free-shipping is
filterFreePostage, --appraised is filterAppraise, and so on), --days to
publishDays, --region to the place picker (extraFilterValue), and --order to
the sort field (newest is create/desc, the price orders are price/asc and
price/desc, price_drop is reduce/desc, credit is credit/credit_desc).

Use --guest to search Hubbuy's public Xianyu listings in a fresh Chrome or
Chromium profile. Guest search supports --limit on the first batch only.

Each row is what the search page shows, not the detail page: condition, brand,
model and storage come from its badges, uploaded is the publish age, dropped_at
and price_drop are the price cuts, wants is the want count, free_shipping,
appraised and curated are the image badges, and has_video says whether a clip
exists (the search page never says which one). seller_id is empty on search,
which sends only an opaque seller_ref, so "user show" needs an id from "item"
instead.

Examples:
  xianyu search "iphone 15" --price-to 3000 --order newest --format pretty
  xianyu search 机械键盘 --price-from 200 --personal --limit 10
  xianyu search 相机 --pages 2 --order price_low_to_high
  xianyu search 显卡 --free-shipping --days 7 --region 浙江/杭州
  xianyu search 手机 --new --appraised --curated --order credit`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !guest {
				if err := a.requireSession(); err != nil {
					return err
				}
			}
			q, err := f.toQuery(strings.Join(args, " "))
			if err != nil {
				return err
			}
			if guest {
				page, err := guestSearch(cmd.Context(), q, f)
				if err != nil {
					return err
				}
				page.Query = q.Keyword
				return a.printSearch(cmd, page)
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
			return a.printSearch(cmd, page0)
		},
	}
	cmd.Flags().BoolVar(&guest, "guest", false, "search Hubbuy without a profile (requires Chrome or Chromium)")
	a.bindSearchFlags(cmd, &f)
	return cmd
}

func (a *App) printSearch(cmd *cobra.Command, page0 xianyu.SearchPage) error {
	if err := a.convertItems(cmd.Context(), page0.Items); err != nil {
		return err
	}
	rate, err := a.rate(cmd.Context())
	if err != nil {
		return err
	}
	return a.Printer.Print(itemsView{SearchPage: page0, Rate: rate})
}
