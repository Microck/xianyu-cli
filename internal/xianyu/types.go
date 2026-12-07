package xianyu

import (
	"bytes"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// The types in this file are the CLI's stable output contract. Goofish's raw
// shapes (the rich-text price arrays of search results, the itemDO/sellerDO
// pair of the detail call) are normalized into these once, in this package.

// Item is a listing. Search results fill the summary fields; the detail call
// fills everything it shows.
type Item struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Description is the seller's own text, detail only.
	Description string `json:"description,omitempty"`
	// Price is the amount in yuan (soldPrice on detail, the rendered price on
	// search). Zero means the item is negotiable or the page had no number.
	Price float64 `json:"price"`
	// Currency is always CNY: Goofish does not price in anything else.
	Currency string `json:"currency"`
	// PriceText is the price exactly as the page renders it ("¥2,700").
	PriceText     string  `json:"price_text,omitempty"`
	OriginalPrice float64 `json:"original_price,omitempty"`
	// PriceConverted and OriginalPriceConverted sit next to the yuan fields and
	// never replace them. They are set only when --currency (or the config's
	// currency) asks for another currency; the amount is already rounded for
	// it. The rate that produced them is on the response (see `rate` in the
	// JSON output).
	PriceConverted         *Converted `json:"price_converted,omitempty"`
	OriginalPriceConverted *Converted `json:"original_price_converted,omitempty"`
	// Status is the listing state as the page words it ("在卖", "已售出").
	Status string `json:"status,omitempty"`
	// Condition, Brand and the other spec lines come from the structured
	// itemLabelExtList on detail, or the fish tags on search. Model and
	// Storage are split out because they are the two spec lines people filter
	// on most.
	Condition string      `json:"condition,omitempty"`
	Brand     string      `json:"brand,omitempty"`
	Model     string      `json:"model,omitempty"`
	Storage   string      `json:"storage,omitempty"`
	Labels    []ItemLabel `json:"labels,omitempty"`
	// SellerID is the numeric goofish account id, the `userId` that `user
	// show` and `user items` take. Detail and the listing pages carry it;
	// search does not, so search rows leave it empty.
	SellerID string `json:"seller_id,omitempty"`
	// SellerRef is the opaque, encrypted seller handle a search answer uses in
	// place of the id. It is not a userId and no command accepts it; it is
	// here only so a caller can tell two sellers apart.
	SellerRef string    `json:"seller_ref,omitempty"`
	Seller    string    `json:"seller,omitempty"`
	Location  string    `json:"location,omitempty"`
	Images    []string  `json:"images,omitempty"`
	Wants     int       `json:"wants,omitempty"`
	Views     int       `json:"views,omitempty"`
	Collected int       `json:"collected,omitempty"`
	Sold      bool      `json:"sold,omitempty"`
	CreatedAt time.Time `json:"created_at,omitzero"`
	// Uploaded is the listing age as search words it ("3天前发布").
	Uploaded string `json:"uploaded,omitempty"`
	// DroppedAt is when search last saw a price cut ("25分钟前降价"); empty
	// when the price never moved.
	DroppedAt string `json:"dropped_at,omitempty"`
	// PriceDrop is the cut as the page words it ("累计降价15%", "累计降价40元").
	PriceDrop string `json:"price_drop,omitempty"`
	URL       string `json:"url"`
}

// ItemLabel is one spec line: the page's property name and its value.
type ItemLabel struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Converted is one price in another currency, next to the yuan amount it came
// from. Amount is already rounded for the currency (two decimals, or a whole
// number for JPY and its peers).
type Converted struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}

// Rate is the conversion a response's prices were rendered with. It appears
// once per response, at the top level, so a caller reads the rate and the date
// it belongs to without repeating them on every row.
type Rate struct {
	Currency string  `json:"currency"`
	Rate     float64 `json:"rate"`
	// Date is the reference day the rate belongs to ("2026-12-04").
	Date string `json:"date"`
	// Source is fresh (fetched now), cache (still valid) or stale_cache (past
	// its 12 h life, used because the fetch failed; the CLI says so on stderr).
	Source string `json:"source"`
}

// Seller is the seller block of an item, or the subject of `user show`.
type Seller struct {
	ID    string `json:"id"`
	Nick  string `json:"nick,omitempty"`
	City  string `json:"city,omitempty"`
	Items int    `json:"items,omitempty"`
	// ReplyRatio is the 24 h reply rate as a percentage, zero when unknown.
	ReplyRatio float64 `json:"reply_ratio,omitempty"`
	// GoodRate is the share of good reviews as a percentage.
	GoodRate float64  `json:"good_rate,omitempty"`
	Zhima    bool     `json:"zhima,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	Level    string   `json:"level,omitempty"`
	Lists    []Item   `json:"listings,omitempty"`
	Page     int      `json:"page,omitempty"`
	NextPage int      `json:"next_page,omitempty"`
	URL      string   `json:"url,omitempty"`
}

// SearchQuery is one search request, mapped onto the mtop payload.
type SearchQuery struct {
	Keyword  string
	PriceMin float64
	PriceMax float64
	// Sort is create-desc (newest), price-asc or price-desc; empty is
	// Goofish's own relevance.
	Sort string
	// Personal keeps only private sellers; FreeShipping only listings that
	// post for free. Both are quickFilter fragments.
	Personal     bool
	FreeShipping bool
	// PublishDays keeps only listings from the last N days.
	PublishDays int
	Page        int
	PerPage     int
}

// Orders are the sort choices the search payload understands.
var Orders = []string{"relevance", "newest", "price_low_to_high", "price_high_to_low"}

// Payload renders the query into the mtop search body. The shape is the one
// the web app sends; fromFilter is true whenever anything but a bare keyword
// is set, and priceRange precedes quickFilter inside searchFilter.
func (q SearchQuery) Payload() (string, error) {
	var filters []string
	if q.PriceMin > 0 || q.PriceMax > 0 {
		low, high := "undefined", "undefined"
		if q.PriceMin > 0 {
			low = trimFloat(q.PriceMin)
		}
		if q.PriceMax > 0 {
			high = trimFloat(q.PriceMax)
		}
		filters = append(filters, "priceRange:"+low+","+high)
	}
	if q.PublishDays > 0 {
		filters = append(filters, "publishDays:"+strconv.Itoa(q.PublishDays))
	}
	var quick []string
	if q.Personal {
		quick = append(quick, "filterPersonal")
	}
	if q.FreeShipping {
		quick = append(quick, "filterFreePostage")
	}
	if len(quick) > 0 {
		filters = append(filters, "quickFilter:"+strings.Join(quick, ","))
	}
	var sortField, sortValue string
	switch q.Sort {
	case "newest":
		sortField, sortValue = "create", "desc"
	case "price_low_to_high":
		sortField, sortValue = "price", "asc"
	case "price_high_to_low":
		sortField, sortValue = "price", "desc"
	case "", "relevance":
	default:
		return "", Usage("--order must be one of %s", strings.Join(Orders, ", "))
	}
	page, rows := q.Page, q.PerPage
	if page <= 0 {
		page = 1
	}
	if rows <= 0 {
		rows = 30
	}
	body := searchBody{
		PageNumber:        page,
		Keyword:           q.Keyword,
		FromFilter:        len(filters) > 0 || sortField != "",
		RowsPerPage:       rows,
		SearchReqFromPage: "pcSearch",
		PropValueStr:      searchProp{SearchFilter: strings.Join(filters, ";")},
		ExtraFilterValue:  "{}",
		UserPositionJSON:  "{}",
		SortField:         sortField,
		SortValue:         sortValue,
		CustomDistance:    "",
		GPS:               "",
		CustomGPS:         "",
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

type searchBody struct {
	PageNumber        int        `json:"pageNumber"`
	Keyword           string     `json:"keyword"`
	FromFilter        bool       `json:"fromFilter"`
	RowsPerPage       int        `json:"rowsPerPage"`
	SearchReqFromPage string     `json:"searchReqFromPage"`
	PropValueStr      searchProp `json:"propValueStr"`
	ExtraFilterValue  string     `json:"extraFilterValue"`
	UserPositionJSON  string     `json:"userPositionJson"`
	SortField         string     `json:"sortField"`
	SortValue         string     `json:"sortValue"`
	CustomDistance    string     `json:"customDistance"`
	GPS               string     `json:"gps"`
	CustomGPS         string     `json:"customGps"`
}

type searchProp struct {
	SearchFilter string `json:"searchFilter"`
}

func trimFloat(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// SearchPage is one page of results plus what the server reported about the
// whole match.
type SearchPage struct {
	Items []Item `json:"items"`
	Page  int    `json:"page"`
	// Total is the server's own match count, 0 when it did not say.
	Total    int    `json:"total"`
	PerPage  int    `json:"per_page"`
	NextPage int    `json:"next_page,omitempty"`
	Query    string `json:"query"`
}

// price is one price field as goofish renders it. The mtop answers use every
// shape: a plain number, a rendered string ("¥2,700"), and the rich-text array
// ([{sign,¥},{integer,2},{text,},{integer,700}]). One type decodes all of them,
// so no caller has to guess which one a field carries.
type price struct {
	amount float64
	text   string
}

// UnmarshalJSON reads any of the three shapes. Anything else leaves the price
// unset rather than failing the row: a page whose price field changed shape is
// still a readable page.
func (p *price) UnmarshalJSON(raw []byte) error {
	*p = price{}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if raw[0] == '[' {
		return p.fromRuns(raw)
	}
	if raw[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return nil
		}
		p.amount, p.text = priceString(s)
		return nil
	}
	var n json.Number
	if json.Unmarshal(raw, &n) != nil {
		return nil
	}
	f, err := n.Float64()
	if err != nil {
		return nil
	}
	p.amount, p.text = f, "¥"+trimFloat(f)
	return nil
}

// fromRuns reads the rich-text array: every run's text, and the digits of the
// integer and decimal runs joined into the amount.
func (p *price) fromRuns(raw []byte) error {
	var runs []struct {
		Text string `json:"text"`
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &runs) != nil {
		return nil
	}
	var shown, digits strings.Builder
	for _, run := range runs {
		shown.WriteString(run.Text)
		if run.Type == "integer" || run.Type == "decimal" {
			digits.WriteString(run.Text)
		}
	}
	p.text = shown.String()
	if digits.Len() > 0 {
		if f, err := strconv.ParseFloat(digits.String(), 64); err == nil {
			p.amount = f
		}
	}
	return nil
}

// priceString parses a rendered price ("¥2,700", or a bare "2799" from the
// listing and favourite pages) into an amount, and returns the display text
// with the currency sign, so every command words a price the same way.
func priceString(s string) (float64, string) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return 0, ""
	}
	cleaned := strings.NewReplacer("¥", "", "￥", "", ",", "", " ", "").Replace(trimmed)
	if cleaned == "" {
		return 0, trimmed
	}
	f, err := strconv.ParseFloat(cleaned, 64)
	if err != nil {
		return 0, trimmed
	}
	return f, withYuan(trimmed, f)
}

// urlFor builds the public page of an item.
func urlFor(id string) string { return "https://www.goofish.com/item?id=" + url.QueryEscape(id) }
