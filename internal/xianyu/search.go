package xianyu

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// Search runs one page of a keyword search. Callers pace pages through the
// gate; this never paginates on its own.
func (c *Client) Search(ctx context.Context, q SearchQuery) (SearchPage, error) {
	payload, err := q.Payload()
	if err != nil {
		return SearchPage{}, err
	}
	var raw searchResponse
	if err := c.call(ctx, request{endpoint: EPSearch, data: payload}, &raw); err != nil {
		return SearchPage{}, err
	}
	page := q.Page
	if page <= 0 {
		page = 1
	}
	perPage := q.PerPage
	if perPage <= 0 {
		perPage = 30
	}
	out := SearchPage{Page: page, PerPage: perPage, Query: q.Keyword}
	out.Items, out.Total, out.NextPage = raw.items(page)
	return out, nil
}

// searchResponse is the part of the search answer the CLI reads. Everything
// below resultList is kept raw so a schema change is visible rather than
// silently producing empty rows.
type searchResponse struct {
	ResultList []struct {
		Data struct {
			Item struct {
				Main map[string]json.RawMessage `json:"main"`
			} `json:"item"`
		} `json:"data"`
	} `json:"resultList"`
	ResultInfo struct {
		// HasNextPage sits at the top of resultInfo; searchResControlFields
		// repeats it as `nextPage`. Either is enough to know a next page
		// exists.
		HasNextPage            bool `json:"hasNextPage"`
		SearchResControlFields struct {
			HasItems      *bool `json:"hasItems"`
			NumFound      int   `json:"numFound"`
			Similar       bool  `json:"similar"`
			ItemsDataGone bool  `json:"srpFeedsItemsDataEmpty"`
			NextPage      bool  `json:"nextPage"`
		} `json:"searchResControlFields"`
	} `json:"resultInfo"`
}

// items normalizes every result row. A row without an id or title is skipped:
// the anti-bot layer sometimes fills resultList with decoration. page is the
// page that was fetched, so the returned next page is page+1.
func (r searchResponse) items(page int) ([]Item, int, int) {
	items := make([]Item, 0, len(r.ResultList))
	for _, row := range r.ResultList {
		main := row.Data.Item.Main
		if main == nil {
			continue
		}
		it, ok := parseSearchItem(main)
		if !ok {
			continue
		}
		items = append(items, it)
	}
	total := r.ResultInfo.SearchResControlFields.NumFound
	next := 0
	if r.ResultInfo.HasNextPage || r.ResultInfo.SearchResControlFields.NextPage {
		next = page + 1
	}
	return items, total, next
}

// The `r1`..`r4` groups are badge rows, not kinds of fact: the same row holds
// the condition, the brand and the publish age (all in r2), and the price drop
// shares r3 with the wants count. Reading the group as the tag's name put
// "少量磕碰划痕" under "published" and "累计降价40%" under "wants". The tag's
// `labelId` is what fixes its meaning, so that is what names it here.
const (
	// The facts below have a field of their own on Item; the switch in
	// parseSearchItem sends them there.
	tagCondition = "成色"
	tagBrand     = "品牌"
	tagStorage   = "存储容量"
	tagModel     = "型号"
	tagRepair    = "拆修和功能"
	tagVersion   = "版本"
	tagPublished = "发布时间"
	tagDroppedAt = "降价时间"
	tagPriceDrop = "降价"
	tagWants     = "想要"
	// These have no field of their own, so they stay labels.
	tagCredit      = "credit"
	tagSellerBadge = "seller_badge"
	tagOldPrice    = "old_price"
	// tagUnknown is the name for a tag the CLI cannot identify. It keeps the
	// text, but never guesses a meaning: a wrong label is worse than a
	// generic one.
	tagUnknown = "tag"
)

// The image badges that do carry a fact: the site prints them as pictures, so
// the `content` is a key rather than the label text. The keys are the live
// ones (freeShippingIcon, 验货宝, 严选); each has a field on Item, and the
// rest stay out of the labels so a camel-case key never reads as a tag.
const (
	badgeFreeShipping = "freeShippingIcon"
	badgeAppraised    = "验货宝"
	badgeCurated      = "严选"
)

// fishTagRoles maps a labelId to the fact it carries, using the label ids the
// live search answers send. The id is the only reliable identity: 750 holds
// seller service wording ("回复超快", "百分百好评", "发货极快") and 919 holds
// the credit wording ("卖家信用极好"), so they are not the same fact. No
// group fallback: r2 also holds spec tags such as 271 ("有线"), and naming one
// by its row was what put a connection type in `uploaded`.
var fishTagRoles = map[string]string{
	"9":  tagWants,
	"34": tagStorage,
	"35": tagRepair,
	// 350 words the same fact as 35 ("功能完好无维修" vs "无任何维修").
	"350": tagRepair,
	"36":  tagCondition,
	"37":  tagVersion,
	"38":  tagBrand,
	"41":  tagOldPrice,
	"361": tagModel,
	"749": tagPriceDrop,
	"750": tagSellerBadge,
	"752": tagPublished,
	"756": tagDroppedAt,
	"919": tagCredit,
}

// fishTagRole names one tag. A propertyText or propertyName, when an answer
// carries one, is the page's own name for the fact and wins over everything
// else. Content patterns catch the rows whose meaning is unambiguous in the
// words ("4人想要", "3小时前发布", "累计降价15%") but whose labelId is new.
// Anything else is `tag`: a neutral label, never a guess at a semantic field.
func fishTagRole(labelID, content, property string) string {
	if property != "" {
		return property
	}
	if role, ok := fishTagRoles[labelID]; ok {
		return role
	}
	switch {
	case strings.Contains(content, "人想要"):
		return tagWants
	case strings.Contains(content, "累计降价"):
		return tagPriceDrop
	case strings.HasSuffix(content, "降价"):
		return tagDroppedAt
	case strings.Contains(content, "前发布") || strings.Contains(content, "刚刚发布"):
		return tagPublished
	case strings.Contains(content, "信用"):
		return tagCredit
	}
	return tagUnknown
}

// wantsFromTag reads the count out of "26人想要", the row that actually says
// how many people want the item. clickParam.args.wantNum is a stale "0" on the
// same answer, so the tag wins whenever it is there.
func wantsFromTag(content string) (int, bool) {
	digits, _, ok := strings.Cut(content, "人想要")
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(digits))
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// searchItem is the exContent wire shape: the listing's facts as the search
// page renders them. It is named and typed rather than decoded into `any`, so a
// field that changes shape is visible here.
type searchItem struct {
	ItemID       id     `json:"itemId"`
	Title        string `json:"title"`
	Price        price  `json:"price"`
	OriginalText string `json:"originalPrice"`
	Area         string `json:"area"`
	Nick         string `json:"userNickName"`
	PicURL       string `json:"picUrl"`
	// ShowVideoIcon says the row has a video; the search page does not say
	// which one, so `video` stays nil here and only detail fills it.
	ShowVideoIcon bool `json:"showVideoIcon"`
	Detail        struct {
		SoldPrice price  `json:"soldPrice"`
		UserNick  string `json:"userNick"`
		IsVideo   string `json:"isVideo"`
	} `json:"detailParams"`
	FishTags map[string]struct {
		TagList []struct {
			Data struct {
				Content string `json:"content"`
				Type    string `json:"type"`
				// LabelID is the one stable identity of a tag row; the group
				// (r1..r4) is only which badge line it prints on.
				LabelID string `json:"labelId"`
				// Real tag entries carry no propertyName or propertyText.
				// Both are kept because an answer that names a property gives
				// the tag its real name.
				PropertyName string `json:"propertyName"`
				PropertyText string `json:"propertyText"`
			} `json:"data"`
		} `json:"tagList"`
	} `json:"fishTags"`
}

// parseSearchItem reads one `main` block: exContent for the facts and
// clickParam.args for the seller and publish time. A row that cannot be decoded
// or names no item is skipped, never treated as a page-level break: the
// anti-bot layer sometimes fills resultList with decoration.
func parseSearchItem(main map[string]json.RawMessage) (Item, bool) {
	var ex searchItem
	rawEX, _ := main["exContent"]
	if json.Unmarshal(rawEX, &ex) != nil || ex.ItemID == "" || ex.Title == "" {
		return Item{}, false
	}
	it := Item{
		ID:       ex.ItemID.String(),
		Title:    ex.Title,
		Currency: "CNY",
		Location: ex.Area,
		Seller:   firstNonEmpty(ex.Nick, ex.Detail.UserNick),
		URL:      urlFor(ex.ItemID.String()),
	}
	// soldPrice on the row is the authoritative amount; the rendered price is
	// only a display string, so it fills in when soldPrice is absent.
	if p := ex.Detail.SoldPrice; p.amount > 0 {
		it.Price, it.PriceText = p.amount, withYuan(p.text, p.amount)
	}
	if it.Price == 0 {
		it.Price, it.PriceText = ex.Price.amount, withYuan(ex.Price.text, ex.Price.amount)
	}
	if amount, _ := priceString(ex.OriginalText); amount > 0 {
		it.OriginalPrice = amount
	}
	wantsFromTags := 0
	for _, group := range sortedKeys(ex.FishTags) {
		for _, tag := range ex.FishTags[group].TagList {
			d := tag.Data
			if d.Content == "" {
				continue
			}
			// Image badges are the site's own icon row: the content is a key,
			// not display text. The three that carry a fact go to their field
			// and stay out of the labels, because a label full of camel-case
			// keys reads as gibberish.
			if d.Type == "img" {
				switch d.Content {
				case badgeFreeShipping:
					it.FreeShipping = true
				case badgeAppraised:
					it.Appraised = true
				case badgeCurated:
					it.Curated = true
				}
				continue
			}
			name := fishTagRole(d.LabelID, d.Content, firstNonEmpty(d.PropertyText, d.PropertyName))
			// The facts that have a field of their own go there instead of
			// into the label list; keeping both would print every spec twice.
			// The rest (credit wording, an old price, an unreadable badge)
			// stay labels, because a label is all they are.
			switch name {
			case tagCondition:
				if it.Condition == "" {
					it.Condition = d.Content
				}
			case tagBrand:
				if it.Brand == "" {
					it.Brand = d.Content
				}
			case tagModel:
				if it.Model == "" {
					it.Model = d.Content
				}
			case tagStorage:
				if it.Storage == "" {
					it.Storage = d.Content
				}
			case tagPublished:
				if it.Uploaded == "" {
					it.Uploaded = d.Content
				}
			case tagDroppedAt:
				if it.DroppedAt == "" {
					it.DroppedAt = d.Content
				}
			case tagPriceDrop:
				if it.PriceDrop == "" {
					it.PriceDrop = d.Content
				}
			case tagOldPrice:
				if amount, _ := priceString(d.Content); amount > 0 && it.OriginalPrice == 0 {
					it.OriginalPrice = amount
				}
			case tagWants:
				if n, ok := wantsFromTag(d.Content); ok {
					wantsFromTags = n
				}
			default:
				it.Labels = append(it.Labels, ItemLabel{Name: name, Value: d.Content})
			}
		}
	}
	if ex.PicURL != "" {
		it.Images = []string{ex.PicURL}
	}
	// clickParam.args carries the seller handle and the publish timestamp.
	// Its `seller_id` is an encrypted handle, not the numeric userId, and its
	// `wantNum` is a stale "0" next to a tag that names the real count.
	var click struct {
		Args struct {
			SellerID  string          `json:"seller_id"`
			PublishAt json.RawMessage `json:"publishTime"`
		} `json:"args"`
	}
	if raw, ok := main["clickParam"]; ok {
		_ = json.Unmarshal(raw, &click)
	}
	// publishTime is epoch milliseconds; int64FromJSON keeps it exact.
	if millis, _ := int64FromJSON(click.Args.PublishAt); millis > 0 {
		it.CreatedAt = time.UnixMilli(millis)
	}
	it.SellerRef = click.Args.SellerID
	it.Wants = wantsFromTags
	it.HasVideo = ex.ShowVideoIcon || ex.Detail.IsVideo == "true"
	return it, true
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sortStrings(keys)
	return keys
}
