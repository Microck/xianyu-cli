package xianyu

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// Item fetches one listing's detail: the price of record (soldPrice), the
// structured spec lines, and the seller block.
func (c *Client) Item(ctx context.Context, id string) (Item, *Seller, error) {
	payload := `{"itemId":` + quote(id) + `}`
	var raw detailResponse
	if err := c.call(ctx, request{endpoint: EPItemDetail, data: payload}, &raw); err != nil {
		return Item{}, nil, err
	}
	it, seller, err := raw.parse(id)
	if err != nil {
		return Item{}, nil, err
	}
	return it, seller, nil
}

type detailResponse struct {
	ItemDO struct {
		ItemID    json.RawMessage `json:"itemId"`
		Title     string          `json:"title"`
		Desc      string          `json:"desc"`
		SoldPrice price           `json:"soldPrice"`
		OriPrice  price           `json:"oriPrice"`
		// OriginalPrice is the key live detail answers actually carry; oriPrice
		// is the older spelling a few answers still use. Reading only oriPrice
		// left every listing's original price at zero.
		OriginalPrice price           `json:"originalPrice"`
		ItemStatus    json.RawMessage `json:"itemStatus"`
		StatusStr     string          `json:"itemStatusStr"`
		Quantity      json.RawMessage `json:"quantity"`
		WantCnt       json.RawMessage `json:"wantCnt"`
		BrowseCnt     json.RawMessage `json:"browseCnt"`
		CollectCnt    json.RawMessage `json:"collectCnt"`
		DefaultPrice  bool            `json:"defaultPrice"`
		GmtCreate     json.RawMessage `json:"gmtCreate"`
		// TransportFee is what delivery costs, as the site renders it
		// ("0.00" for 包邮, "12.00" otherwise).
		TransportFee json.RawMessage `json:"transportFee"`
		// CommonTags repeats the free-shipping badge as a tag ("包邮"). The
		// fee is the fact; the tag is only how the page words it, so it is
		// read as a fallback.
		CommonTags []struct {
			Text string `json:"text"`
		} `json:"commonTags"`
		VideoPlayInfo *struct {
			PlayURL  string `json:"playUrl"`
			URL      string `json:"url"`
			Width    int    `json:"widthSize"`
			Height   int    `json:"heightSize"`
			VideoID  int64  `json:"videoId"`
			MtsVideo int64  `json:"mtsVid"`
		} `json:"videoPlayInfo"`
		// AppraiseInfo is present exactly when the listing goes through
		// 验货宝 (the inspection service); its title is the badge wording.
		AppraiseInfo struct {
			ServiceDetailTitle string `json:"serviceDetailTitle"`
		} `json:"appraiseInfo"`
		ImageInfos []struct {
			URL    string `json:"url"`
			Width  int    `json:"widthSize"`
			Height int    `json:"heightSize"`
		} `json:"imageInfos"`
		ItemLabelExtList []struct {
			PropertyText string `json:"propertyText"`
			ValueText    string `json:"valueText"`
		} `json:"itemLabelExtList"`
	} `json:"itemDO"`
	SellerDO struct {
		SellerID    json.RawMessage `json:"sellerId"`
		Nick        string          `json:"nick"`
		UniqueName  string          `json:"uniqueName"`
		City        string          `json:"city"`
		PublishCity string          `json:"publishCity"`
		ItemCount   json.RawMessage `json:"itemCount"`
		ReplyRatio  json.RawMessage `json:"replyRatio24h"`
		NewGoodRate json.RawMessage `json:"newGoodRatioRate"`
		ZhimaAuth   bool            `json:"zhimaAuth"`
		// IdentityTags is an array of objects ({text, iconUrl, link}), not
		// strings; only text is shown.
		IdentityTags []struct {
			Text string `json:"text"`
		} `json:"identityTags"`
		LevelTags []struct {
			Text string `json:"text"`
		} `json:"levelTags"`
		CreditTag struct {
			TrackParams struct {
				SellerLevel string `json:"sellerLevel"`
			} `json:"trackParams"`
		} `json:"idleFishCreditTag"`
	} `json:"sellerDO"`
}

// parse normalizes the detail answer. A missing itemDO is a schema break, not
// an empty item: the CLI must never print a blank page as if it were an item.
func (r detailResponse) parse(requested string) (Item, *Seller, error) {
	got := stringFromJSON(r.ItemDO.ItemID)
	if got == "" {
		return Item{}, nil, &Error{Kind: KindNotFound, Msg: "goofish returned no item for " + requested + "; it may have been removed"}
	}
	if got != requested {
		return Item{}, nil, &Error{Kind: KindAPIChanged, Msg: "goofish answered with item " + got + " for the request for " + requested}
	}
	it := Item{
		ID:          got,
		Title:       r.ItemDO.Title,
		Description: r.ItemDO.Desc,
		Currency:    "CNY",
		Status:      r.ItemDO.StatusStr,
		URL:         urlFor(got),
		Wants:       intFromJSON(r.ItemDO.WantCnt),
		Views:       intFromJSON(r.ItemDO.BrowseCnt),
		Collected:   intFromJSON(r.ItemDO.CollectCnt),
	}
	if it.Status == "" {
		if status := stringFromJSON(r.ItemDO.ItemStatus); status == "0" {
			it.Status = "for sale"
		}
	}
	if p := r.ItemDO.SoldPrice; p.amount > 0 {
		it.Price, it.PriceText = p.amount, withYuan(p.text, p.amount)
	}
	for _, p := range []price{r.ItemDO.OriginalPrice, r.ItemDO.OriPrice} {
		if p.amount > 0 && p.amount != it.Price {
			it.OriginalPrice = p.amount
			break
		}
	}
	for _, l := range r.ItemDO.ItemLabelExtList {
		if l.PropertyText == "" {
			continue
		}
		it.Labels = append(it.Labels, ItemLabel{Name: l.PropertyText, Value: l.ValueText})
		switch l.PropertyText {
		case "成色":
			it.Condition = l.ValueText
		case "品牌":
			it.Brand = l.ValueText
		case "型号":
			it.Model = l.ValueText
		case "存储容量":
			it.Storage = l.ValueText
		}
	}
	for _, img := range r.ItemDO.ImageInfos {
		if img.URL != "" {
			it.Images = append(it.Images, img.URL)
		}
	}
	// Delivery: transportFee is the amount, and 0.00 is the free-shipping
	// fact, not a missing one. The 包邮 tag fills in only when the fee field
	// is absent, so the two never disagree.
	if fee, ok := floatFromJSON(r.ItemDO.TransportFee); ok && fee >= 0 {
		it.ShippingFee = &fee
		it.FreeShipping = fee == 0
	}
	if it.ShippingFee == nil {
		for _, tag := range r.ItemDO.CommonTags {
			if tag.Text == badgeFreeShipping || tag.Text == "包邮" {
				it.FreeShipping = true
				break
			}
		}
	}
	it.Quantity = intFromJSON(r.ItemDO.Quantity)
	if v := r.ItemDO.VideoPlayInfo; v != nil && (v.PlayURL != "" || v.URL != "") {
		it.Video = &ItemVideo{PlayURL: v.PlayURL, Cover: v.URL, Width: v.Width, Height: v.Height}
		// A playUrl is the file; the picture is only a still. When the only
		// URL is the picture, it is a cover with nothing to play.
		if it.Video.PlayURL == "" {
			it.Video.PlayURL, it.Video.Cover = v.URL, ""
		}
		it.HasVideo = true
	}
	it.Appraised = r.ItemDO.AppraiseInfo.ServiceDetailTitle != ""
	if millis, _ := int64FromJSON(r.ItemDO.GmtCreate); millis > 0 {
		it.CreatedAt = time.UnixMilli(millis)
	}
	s := &Seller{
		ID:         stringFromJSON(r.SellerDO.SellerID),
		Nick:       firstNonEmpty(r.SellerDO.Nick, r.SellerDO.UniqueName),
		City:       firstNonEmpty(r.SellerDO.PublishCity, r.SellerDO.City),
		Items:      intFromJSON(r.SellerDO.ItemCount),
		ReplyRatio: percentFromJSON(r.SellerDO.ReplyRatio),
		GoodRate:   percentFromJSON(r.SellerDO.NewGoodRate),
		Zhima:      r.SellerDO.ZhimaAuth,
		Level:      r.SellerDO.CreditTag.TrackParams.SellerLevel,
	}
	for _, tag := range r.SellerDO.IdentityTags {
		if tag.Text != "" {
			s.Tags = append(s.Tags, tag.Text)
		}
	}
	for _, tag := range r.SellerDO.LevelTags {
		if tag.Text != "" {
			s.Tags = append(s.Tags, tag.Text)
		}
	}
	if s.ID != "" {
		s.URL = "https://www.goofish.com/personal?userId=" + s.ID
	}
	it.SellerID, it.Seller = s.ID, s.Nick
	// Detail has no area field of its own: the listing's place is the seller's
	// publish city ("周口"), which the search row also reports as `area`.
	it.Location = s.City
	return it, s, nil
}

// withYuan makes sure a rendered price starts with the currency sign. An empty
// text with a zero amount (a negotiable listing) stays empty rather than
// becoming a bare "¥".
func withYuan(text string, amount float64) string {
	if strings.HasPrefix(text, "¥") || strings.HasPrefix(text, "￥") {
		return text
	}
	if text == "" {
		if amount == 0 {
			return ""
		}
		text = trimFloat(amount)
	}
	return "¥" + text
}

// percentFromJSON reads a rate the API renders with a percent sign
// (`replyRatio24h` is "91%", `newGoodRatioRate` is "100%"), or a plain number.
// floatFromJSON cannot parse "91%" and returns 0, which silently dropped both
// rates on every real seller.
func percentFromJSON(raw json.RawMessage) float64 {
	if len(raw) == 0 {
		return 0
	}
	var f float64
	if json.Unmarshal(raw, &f) == nil {
		return f
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if v, err := parseFloat(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "%"))); err == nil {
			return v
		}
	}
	return 0
}
