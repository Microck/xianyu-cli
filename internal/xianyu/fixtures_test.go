package xianyu

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// The fixtures under testdata are real captured mtop answers, taken verbatim
// from a working client's test suite. They are the only offline proof that a
// parser reads what goofish actually sends: the hand-written bodies in
// mtop_test.go follow the research notes, and those notes were wrong about
// identityTags, the seller rates, the fish tag keys and the head envelope.

// fixtureData decodes a captured answer's `data` envelope into out.
func fixtureData(t *testing.T, name string, out any) {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		Ret  []string        `json:"ret"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(env.Ret) == 0 || env.Ret[0] == "" {
		t.Fatalf("%s has no ret", name)
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		t.Fatalf("%s: decoding data: %v", name, err)
	}
}

// TestDetailReadsDeliveryQuantityVideoAndAppraisal covers the fields a buyer
// checks before anything else and the detail call had dropped: the delivery
// fee ("0.00" is 包邮, not a missing value), the quantity, the listing's own
// video, and the 验货宝 badge.
func TestDetailReadsDeliveryQuantityVideoAndAppraisal(t *testing.T) {
	var raw detailResponse
	fixtureData(t, "detail_item.json", &raw)
	it, _, err := raw.parse("1100289833931")
	if err != nil {
		t.Fatal(err)
	}
	if it.ShippingFee == nil || *it.ShippingFee != 0 {
		t.Errorf("shipping_fee = %v, want the real transportFee 0.00", it.ShippingFee)
	}
	if !it.FreeShipping {
		t.Error("free_shipping = false, want true when the fee is 0.00")
	}
	if it.Quantity != 1 {
		t.Errorf("quantity = %d, want the answer's 1", it.Quantity)
	}
	if it.Video == nil {
		t.Fatal("video missing: the fixture carries a videoPlayInfo with a playUrl")
	}
	if !strings.HasPrefix(it.Video.PlayURL, "http") || it.Video.PlayURL == "" {
		t.Errorf("video.play_url = %q", it.Video.PlayURL)
	}
	if it.Video.Cover == "" {
		t.Error("video.cover is empty; videoPlayInfo.url is the still")
	}
	if !it.HasVideo {
		t.Error("has_video = false next to a video block")
	}
	// appraiseInfo.serviceDetailTitle is the badge wording, and its presence is
	// what makes a listing 验货宝.
	if !it.Appraised {
		t.Error("appraised = false, want true for an answer with appraiseInfo")
	}
}

// TestDetailWithoutVideoOrAppraisalStaysEmpty is the other half: an answer with
// neither must not invent one.
func TestDetailWithoutVideoOrAppraisalStaysEmpty(t *testing.T) {
	var raw detailResponse
	body := `{"itemDO":{"itemId":"1","title":"t","soldPrice":"10","transportFee":"12.00","quantity":3,"videoPlayInfo":null,"appraiseInfo":{}},` +
		`"sellerDO":{"sellerId":"2","nick":"n"}}`
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatal(err)
	}
	it, _, err := raw.parse("1")
	if err != nil {
		t.Fatal(err)
	}
	if it.ShippingFee == nil || *it.ShippingFee != 12 {
		t.Errorf("shipping_fee = %v, want 12", it.ShippingFee)
	}
	if it.FreeShipping {
		t.Error("free_shipping = true on a 12 yuan fee")
	}
	if it.Video != nil || it.HasVideo {
		t.Errorf("video = %+v, has_video = %v, want both empty", it.Video, it.HasVideo)
	}
	if it.Appraised {
		t.Error("appraised = true with an empty appraiseInfo")
	}
	if it.Quantity != 3 {
		t.Errorf("quantity = %d, want 3", it.Quantity)
	}
}

// TestMissingTransportFeeIsDistinguishable pins why the fee is a pointer: a
// listing that says nothing about delivery and one that says 0.00 are
// different facts, and only 0.00 means 包邮.
func TestMissingTransportFeeIsDistinguishable(t *testing.T) {
	var raw detailResponse
	if err := json.Unmarshal([]byte(`{"itemDO":{"itemId":"1","title":"t","soldPrice":"10"},"sellerDO":{"sellerId":"2"}}`), &raw); err != nil {
		t.Fatal(err)
	}
	it, _, err := raw.parse("1")
	if err != nil {
		t.Fatal(err)
	}
	if it.ShippingFee != nil {
		t.Errorf("shipping_fee = %v, want nil when the answer has no transportFee", it.ShippingFee)
	}
	if it.FreeShipping {
		t.Error("free_shipping = true without a fee or a 包邮 tag")
	}
	// The 包邮 common tag alone still means free delivery.
	var tagged detailResponse
	if err := json.Unmarshal([]byte(`{"itemDO":{"itemId":"1","title":"t","soldPrice":"10","commonTags":[{"text":"包邮"}]},"sellerDO":{"sellerId":"2"}}`), &tagged); err != nil {
		t.Fatal(err)
	}
	it2, _, err := tagged.parse("1")
	if err != nil {
		t.Fatal(err)
	}
	if !it2.FreeShipping || it2.ShippingFee != nil {
		t.Errorf("tag-only answer: free_shipping = %v, fee = %v, want true with no fee", it2.FreeShipping, it2.ShippingFee)
	}
}

// TestSearchReadsTheImageBadges pins that the icon row carries facts: 包邮,
// 验货宝, 严选 and the video flag used to be discarded as decoration, so a
// search row could never say whether a listing shipped free.
func TestSearchReadsTheImageBadges(t *testing.T) {
	var raw searchResponse
	fixtureData(t, "search_page1.json", &raw)
	items, _, _ := raw.items(1)
	if len(items) != 6 {
		t.Fatalf("items = %d, want 6", len(items))
	}
	byID := make(map[string]Item, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}
	if !byID["1100289833931"].Appraised {
		t.Error("1100289833931 carries the 验货宝 icon; appraised should be true")
	}
	if !byID["1100289833931"].HasVideo {
		t.Error("1100289833931 has showVideoIcon true; has_video should be true")
	}
	if !byID["1101372540795"].FreeShipping {
		t.Error("1101372540795 carries freeShippingIcon; free_shipping should be true")
	}
	if !byID["1100289549310"].Curated {
		t.Error("1100289549310 carries the 严选 icon; curated should be true")
	}
	// A row without the icon must not claim it.
	if byID["1098240491070"].FreeShipping || byID["1098240491070"].HasVideo {
		t.Errorf("1098240491070 = %+v, want no shipping or video badge", byID["1098240491070"])
	}
	// The icon keys never leak into the labels as camel-case text.
	for _, it := range items {
		for _, l := range it.Labels {
			switch l.Value {
			case badgeFreeShipping, badgeAppraised, badgeCurated:
				t.Errorf("image badge %q leaked into labels of %s", l.Value, it.ID)
			}
		}
	}
}

// TestSearchDetailParsesTheRealFixture is the regression for the decode failure that
// broke `xianyu item`: sellerDO.identityTags is an array of objects, and
// typing it as []string made every listing with a verification badge fail with
// `json: cannot unmarshal object into ... of type string` (exit 7).
func TestDetailParsesTheRealFixture(t *testing.T) {
	var raw detailResponse
	fixtureData(t, "detail_item.json", &raw)
	it, s, err := raw.parse("1100289833931")
	if err != nil {
		t.Fatal(err)
	}
	if it.ID != "1100289833931" || it.Title == "" {
		t.Errorf("item = %+v", it)
	}
	if it.Price != 2700 {
		t.Errorf("price = %v, want the soldPrice 2700", it.Price)
	}
	// The rich spec lines are the point of the detail command.
	if it.Condition != "几乎全新" {
		t.Errorf("condition = %q, want 几乎全新 from itemLabelExtList", it.Condition)
	}
	if it.Brand != "vivo" {
		t.Errorf("brand = %q, want vivo", it.Brand)
	}
	if it.Model != "vivo X200 Pro" || it.Storage != "512GB" {
		t.Errorf("model/storage = %q/%q, want the spec lines lifted out", it.Model, it.Storage)
	}
	if len(it.Labels) < 5 {
		t.Errorf("labels = %+v, want every itemLabelExtList row", it.Labels)
	}
	if it.CreatedAt.IsZero() || it.CreatedAt.Year() != 2026 {
		t.Errorf("created_at = %v, want the gmtCreate epoch millis", it.CreatedAt)
	}
	// The seller block: rates are percentages rendered with a `%`, the tags are
	// objects, and the level hides in idleFishCreditTag.trackParams.
	if s.Nick != "陈小宝" || s.City != "苏州" {
		t.Errorf("seller = %+v", s)
	}
	if s.ReplyRatio != 91 {
		t.Errorf("reply_ratio = %v, want 91 from \"91%%\"", s.ReplyRatio)
	}
	if s.GoodRate != 100 {
		t.Errorf("good_rate = %v, want 100 from \"100%%\"", s.GoodRate)
	}
	if s.Level != "4" {
		t.Errorf("level = %q, want 4", s.Level)
	}
	if len(s.Tags) == 0 || s.Tags[0] != "实人认证已通过" {
		t.Errorf("tags = %+v, want the identityTags text", s.Tags)
	}
	if !s.Zhima {
		t.Error("zhima should be true")
	}
}

// TestDetailReadsOriginalPriceAndPlace covers two fields the detail parser
// dropped on real answers: the original price lives under `originalPrice`
// (only the older `oriPrice` spelling was read, so it was always zero), and the
// listing's place is the seller's publish city, which nothing copied into
// `location`.
func TestDetailReadsOriginalPriceAndPlace(t *testing.T) {
	var raw detailResponse
	fixtureData(t, "detail_full_fields.json", &raw)
	it, s, err := raw.parse("1100000000001")
	if err != nil {
		t.Fatal(err)
	}
	if it.Price != 2000 {
		t.Errorf("price = %v, want the soldPrice 2000", it.Price)
	}
	if it.OriginalPrice != 2899 {
		t.Errorf("original_price = %v, want 2899 from itemDO.originalPrice", it.OriginalPrice)
	}
	if it.Location != "周口" {
		t.Errorf("location = %q, want the seller's publish city", it.Location)
	}
	// The rest of the detail call still reads: the fixture is a whole answer,
	// so this also pins that none of its many unknown keys breaks the decode.
	if len(it.Images) != 7 || it.Description == "" || it.Title == "" {
		t.Errorf("item = %+v", it)
	}
	if it.Wants != 6 || it.Views != 44 || it.CreatedAt.IsZero() {
		t.Errorf("counts = %+v", it)
	}
	if s.Nick != "卖家甲" || s.Items != 91 || s.ReplyRatio != 85 {
		t.Errorf("seller = %+v", s)
	}
}

// dropped: the publish time (so created_at was always zero), the fish tag
// names (so every label had an empty name), a real next page, and the seller
// id and wants count.
func TestSearchParsesTheRealFixture(t *testing.T) {
	var raw searchResponse
	fixtureData(t, "search_page1.json", &raw)
	items, total, next := raw.items(1)
	if len(items) != 6 {
		t.Fatalf("items = %d, want the fixture's 6 rows", len(items))
	}
	if total != 12130 {
		t.Errorf("total = %d, want numFound 12130", total)
	}
	// resultInfo.hasNextPage is true in the fixture.
	if next != 2 {
		t.Errorf("next_page = %d, want 2", next)
	}
	first := items[0]
	if first.Title == "" || first.Price != 2700 {
		t.Errorf("item = %+v", first)
	}
	if first.Location != "江苏" {
		t.Errorf("location = %q", first.Location)
	}
	// search only carries the encrypted seller handle; the numeric userId
	// comes from the detail call, so SellerID stays empty here.
	if first.SellerRef != "IjeIrynpMPtcw7lOhR0FkQ==" {
		t.Errorf("seller_ref = %q", first.SellerRef)
	}
	if first.SellerID != "" {
		t.Errorf("seller_id = %q, want empty: search has no numeric userId", first.SellerID)
	}
	// publishTime is "1794709602000"; it was parsed and then never read.
	want := time.UnixMilli(1794709602000)
	if first.CreatedAt.IsZero() || !first.CreatedAt.Equal(want) {
		t.Errorf("created_at = %v, want %v from publishTime", first.CreatedAt, want)
	}
	// The r2 row is the publish age in words.
	if first.Uploaded != "刚刚发布" {
		t.Errorf("uploaded = %q, want the r2 tag", first.Uploaded)
	}
	// Real tag entries carry {content, type, labelId}: no propertyName, no
	// propertyText. Without the group name every label was {Name:"", ...}.
	for _, l := range first.Labels {
		if l.Name == "" || l.Value == "" {
			t.Errorf("label with an empty key or value: %+v (all: %+v)", l, first.Labels)
		}
	}
	if len(first.Labels) == 0 {
		t.Error("no labels parsed from fishTags")
	}
	// Image-type badges stay out of the text labels.
	for _, l := range first.Labels {
		if l.Value == "freeShippingIcon" || l.Value == "验货宝" {
			t.Errorf("an image badge leaked into the labels: %+v", l)
		}
	}
}

// TestSearchTagsTakeTheirNameFromLabelID pins the fix for the mis-named
// labels: r2 is a badge line, not a category, so condition, brand and publish
// age all sit in it. The labelId is what names a tag; the group only decides
// where it prints.
func TestSearchTagsTakeTheirNameFromLabelID(t *testing.T) {
	main := map[string]json.RawMessage{
		"exContent": json.RawMessage(`{
			"itemId":"1","title":"t",
			"fishTags":{
				"r1":{"tagList":[{"data":{"content":"freeShippingIcon","type":"img","labelId":"1"}}]},
				"r2":{"tagList":[
					{"data":{"content":"几乎全新","type":"gradientImageText","labelId":"36"}},
					{"data":{"content":"Apple/苹果","type":"gradientImageText","labelId":"38"}},
					{"data":{"content":"256GB","type":"gradientImageText","labelId":"34"}},
					{"data":{"content":"3小时前发布","type":"gradientImageText","labelId":"752"}}]},
				"r3":{"tagList":[
					{"data":{"content":"累计降价15%","type":"gradientImageText","labelId":"749"}},
					{"data":{"content":"4人想要","type":"text","labelId":"9"}}]},
				"r4":{"tagList":[{"data":{"content":"卖家信用极好","type":"text","labelId":"919"}}]}
			}}`),
	}
	it, ok := parseSearchItem(main)
	if !ok {
		t.Fatal("row was skipped")
	}
	if it.Condition != "几乎全新" {
		t.Errorf("condition = %q", it.Condition)
	}
	if it.Brand != "Apple/苹果" {
		t.Errorf("brand = %q", it.Brand)
	}
	if it.Storage != "256GB" {
		t.Errorf("storage = %q", it.Storage)
	}
	if it.Uploaded != "3小时前发布" {
		t.Errorf("uploaded = %q", it.Uploaded)
	}
	if it.PriceDrop != "累计降价15%" {
		t.Errorf("price_drop = %q", it.PriceDrop)
	}
	if it.Wants != 4 {
		t.Errorf("wants = %d, want the 4人想要 tag", it.Wants)
	}
	// Only the credit wording stays a label: everything else has a field.
	if len(it.Labels) != 1 || it.Labels[0].Name != tagCredit || it.Labels[0].Value != "卖家信用极好" {
		t.Errorf("labels = %+v, want just the credit tag", it.Labels)
	}
}

// TestSearchTagsReadTheLiveFixture is the regression for the live output that
// started this: a real page where r2 held condition, brand and storage and r3
// held both the price drop and the wants count.
func TestSearchTagsReadTheLiveFixture(t *testing.T) {
	var raw searchResponse
	fixtureData(t, "search_page_tags.json", &raw)
	items, _, _ := raw.items(1)
	if len(items) != 30 {
		t.Fatalf("items = %d, want 30", len(items))
	}
	first := items[0]
	if first.Condition != "少量磕碰划痕" {
		t.Errorf("condition = %q", first.Condition)
	}
	if first.Brand != "Apple/苹果" {
		t.Errorf("brand = %q", first.Brand)
	}
	if first.Storage != "256GB" {
		t.Errorf("storage = %q", first.Storage)
	}
	if first.PriceDrop != "累计降价40%" {
		t.Errorf("price_drop = %q", first.PriceDrop)
	}
	if first.Wants != 26 {
		t.Errorf("wants = %d, want 26", first.Wants)
	}
	if first.Uploaded != "" {
		t.Errorf("uploaded = %q, want empty: this row is a price cut, not a publish age", first.Uploaded)
	}
	// The next row is a price cut with no spec tags at all.
	second := items[1]
	if second.DroppedAt != "25分钟前降价" {
		t.Errorf("dropped_at = %q", second.DroppedAt)
	}
	if second.Uploaded != "" {
		t.Errorf("uploaded = %q", second.Uploaded)
	}
}

// TestSellerHeadParsesTheRealFixture covers the count that lives at
// module.tabs.item.number. The parser read a flat module.itemCount that no
// response carries, so `user show` reported no listings for every user.
func TestSellerHeadParsesTheRealFixture(t *testing.T) {
	var raw headResponse
	fixtureData(t, "seller_head.json", &raw)
	s := raw.parse()
	if s.ID != "1086438692" {
		t.Errorf("id = %q, want the answer's own kcUserId", s.ID)
	}
	if s.Nick != "陈小宝" {
		t.Errorf("nick = %q", s.Nick)
	}
	if s.City != "江苏省" {
		t.Errorf("city = %q", s.City)
	}
	if s.Items != 7 {
		t.Errorf("items = %d, want module.tabs.item.number (7)", s.Items)
	}
	if len(s.Tags) < 2 {
		t.Errorf("tags = %+v, want the module.base.ylzTags", s.Tags)
	}
	if s.Tags[0] != "卖家信用优秀" {
		t.Errorf("first tag = %q", s.Tags[0])
	}
}

// TestPricesCarryTheCurrencySign pins finding 3: `me favorites` printed
// price_text "2799" while search printed "¥2799". One formatter now adds the
// sign to both.
func TestPricesCarryTheCurrencySign(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"2799", "¥2799"},
		{"¥2799", "¥2799"},
		// A full-width sign is already a currency sign; it is left as printed.
		{"￥2,799", "￥2,799"},
		{"", ""},
	}
	for _, c := range cases {
		if _, got := priceString(c.in); got != c.want {
			t.Errorf("priceString(%q) text = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestFavoritesPriceTextMatchesSearch pins the same thing through the parser.
func TestFavoritesPriceTextMatchesSearch(t *testing.T) {
	const body = `{"items":[{"id":"1","title":"键盘","price":"2799","picUrl":"https://img/1.jpg"}],"totalCount":1}`
	var raw favoritesResponse
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatal(err)
	}
	items := raw.items()
	if len(items) != 1 {
		t.Fatalf("items = %d", len(items))
	}
	if items[0].PriceText != "¥2799" {
		t.Errorf("price_text = %q, want ¥2799", items[0].PriceText)
	}
}

// TestListingsPriceTextMatchesSearch is the own-listings half of the same bug.
func TestListingsPriceTextMatchesSearch(t *testing.T) {
	const body = `{"cardList":[{"cardData":{"id":"101","title":"键盘","priceInfo":{"price":"2799"}}}],"totalCount":1}`
	var raw listResponse
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatal(err)
	}
	s, err := raw.parse()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Lists) != 1 || s.Lists[0].PriceText != "¥2799" {
		t.Errorf("listings = %+v", s.Lists)
	}
}

// TestFavoritesReadsTheItemsKey pins the envelope the reference client
// documents: {items: [...], nextPage: bool, totalCount: int}. This repo read
// `list`, which no live answer has, so `me favorites` printed an empty array
// for every account with no error.
func TestFavoritesReadsTheItemsKey(t *testing.T) {
	const body = `{
		"items":[
			{"id":"1001","longItemId":1100289833931,"title":"vivo x200pro","price":"2700",
			 "originalPrice":"3999","reducePrice":"100","picUrl":"https://img/1.jpg"},
			{"id":"1002","longItemId":1100289833932,"title":"机械键盘","price":"299","picUrl":"https://img/2.jpg"}
		],
		"nextPage":true,
		"totalCount":42,
		"serverTime":"2026-11-15 10:39:35"
	}`
	var raw favoritesResponse
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatal(err)
	}
	items := raw.items()
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	// longItemId wins over id: it is the goofish item id.
	if items[0].ID != "1100289833931" {
		t.Errorf("id = %q, want longItemId", items[0].ID)
	}
	if items[0].Price != 2700 || items[0].OriginalPrice != 3999 {
		t.Errorf("prices = %v/%v", items[0].Price, items[0].OriginalPrice)
	}
	if items[0].URL != "https://www.goofish.com/item?id=1100289833931" {
		t.Errorf("url = %s", items[0].URL)
	}
	if !raw.NextPage || raw.TotalCount != 42 {
		t.Errorf("nextPage/total = %v/%d", raw.NextPage, raw.TotalCount)
	}
}

// TestParseSearchItemMalformed pins that a row without a usable exContent is
// skipped instead of producing a ghost row.
func TestParseSearchItemMalformed(t *testing.T) {
	for name, main := range map[string]map[string]json.RawMessage{
		"nil map":       nil,
		"no exContent":  {"clickParam": json.RawMessage(`{"args":{}}`)},
		"no id":         {"exContent": json.RawMessage(`{"title":"t"}`)},
		"no title":      {"exContent": json.RawMessage(`{"itemId":"1"}`)},
		"invalid json":  {"exContent": json.RawMessage(`{`)},
		"empty objects": {"exContent": json.RawMessage(`{}`)},
	} {
		if _, ok := parseSearchItem(main); ok {
			t.Errorf("%s: row should have been skipped", name)
		}
	}
}

// emptyListingAnswer is the live mtop.idle.web.xyh.item.list/1.0 data for an
// account with no listings, captured verbatim: the gateway drops cardList
// entirely instead of sending an empty array. Reading the missing list as a
// schema break made `xianyu me listings` fail with exit 7 on a good empty page.
const emptyListingAnswer = `{"itemTopicList":[],"needDecryptKeys":[],"needDecryptKeysV2":[],"nextPage":false,"serverDecryptKeys":[],"serverTime":"2026-12-07 10:04:35","topItem":{},"totalCount":0}`

// TestEmptyListingPageIsNotAnAPIChange pins that the empty own-listings answer
// parses to a seller with no listings and no next page.
func TestEmptyListingPageIsNotAnAPIChange(t *testing.T) {
	var raw listResponse
	if err := json.Unmarshal([]byte(emptyListingAnswer), &raw); err != nil {
		t.Fatal(err)
	}
	s, err := raw.parse()
	if err != nil {
		t.Fatalf("empty page = %v, want no error", err)
	}
	if len(s.Lists) != 0 {
		t.Errorf("lists = %d, want 0", len(s.Lists))
	}
	if s.Items != 0 {
		t.Errorf("items = %d, want the totalCount 0", s.Items)
	}
	if next := raw.NextPage.next(1); next != 0 {
		t.Errorf("next page = %d, want none", next)
	}
}

// TestListingAnswerWithoutListOrCountIsAnAPIChange keeps the real break
// detectable: an answer that carries neither cardList nor totalCount says
// nothing about the listings.
func TestListingAnswerWithoutListOrCountIsAnAPIChange(t *testing.T) {
	var raw listResponse
	if err := json.Unmarshal([]byte(`{"serverTime":"2026-12-07 10:04:35","nextPage":false}`), &raw); err != nil {
		t.Fatal(err)
	}
	_, err := raw.parse()
	var xe *Error
	if !errors.As(err, &xe) || xe.Kind != KindAPIChanged {
		t.Fatalf("err = %v, want KindAPIChanged", err)
	}
}

// TestListingNextPageAcceptsBoolAndNumber pins both shapes of nextPage: the
// live answer sends a bool, so typing the field as int made every listings
// page fail to decode before any row was read.
func TestListingNextPageAcceptsBoolAndNumber(t *testing.T) {
	cases := map[string]int{
		`{"cardList":[],"totalCount":0,"nextPage":false}`: 0,
		`{"cardList":[],"totalCount":9,"nextPage":true}`:  2,
		`{"cardList":[],"totalCount":9,"nextPage":4}`:     4,
		`{"cardList":[],"totalCount":9,"nextPage":"x"}`:   0,
	}
	for body, want := range cases {
		var raw listResponse
		if err := json.Unmarshal([]byte(body), &raw); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		if got := raw.NextPage.next(1); got != want {
			t.Errorf("%s: next = %d, want %d", body, got, want)
		}
	}
}

// TestSearchRenderedPriceOnly pins finding 6's bug: a row whose only price is
// the rendered array (no authoritative soldPrice) used to render as a zero
// amount and empty text, because the raw message was handed to a parser with no
// case for it.
func TestSearchRenderedPriceOnly(t *testing.T) {
	main := map[string]json.RawMessage{
		"exContent": json.RawMessage(`{
			"itemId":"1","title":"t",
			"price":[{"type":"sign","text":"¥"},{"type":"integer","text":"2"},{"type":"text","text":","},{"type":"integer","text":"700"}],
			"originalPrice":"¥3,999"}`),
	}
	it, ok := parseSearchItem(main)
	if !ok {
		t.Fatal("row was skipped")
	}
	if it.Price != 2700 || it.PriceText != "¥2,700" {
		t.Errorf("price = %v %q, want the rendered 2700", it.Price, it.PriceText)
	}
	if it.OriginalPrice != 3999 {
		t.Errorf("original price = %v", it.OriginalPrice)
	}
}

// TestSearchAuthoritativePriceWins keeps the source precedence: soldPrice is the
// price of record even when the rendered price disagrees with it.
func TestSearchAuthoritativePriceWins(t *testing.T) {
	main := map[string]json.RawMessage{
		"exContent": json.RawMessage(`{
			"itemId":"1","title":"t",
			"price":[{"type":"sign","text":"¥"},{"type":"integer","text":"1"}],
			"detailParams":{"soldPrice":"2599.00"}}`),
	}
	it, ok := parseSearchItem(main)
	if !ok {
		t.Fatal("row was skipped")
	}
	if it.Price != 2599 {
		t.Errorf("price = %v, want the soldPrice 2599", it.Price)
	}
}

// TestSearchNumericIDAndTimestamp pins that a numeric id past 2^53 keeps every
// digit and a millisecond timestamp decodes exactly.
func TestSearchNumericIDAndTimestamp(t *testing.T) {
	main := map[string]json.RawMessage{
		"exContent":  json.RawMessage(`{"itemId":1100289833931,"title":"t"}`),
		"clickParam": json.RawMessage(`{"args":{"seller_id":"77","publishTime":1794709602000}}`),
	}
	it, ok := parseSearchItem(main)
	if !ok {
		t.Fatal("row was skipped")
	}
	if it.ID != "1100289833931" {
		t.Errorf("id = %q", it.ID)
	}
	if !it.CreatedAt.Equal(time.UnixMilli(1794709602000)) {
		t.Errorf("created_at = %v", it.CreatedAt)
	}
}

// TestSearchTagsNeverGuessFromTheRow is the regression for the live mis-map on
// `search 机械键盘`: item 1101091634438 had r2 tags condition, brand and 271
// ("有线", a connection type), and the row fallback put that spec text into
// `uploaded`. A tag whose id the CLI does not know is a neutral `tag` label.
func TestSearchTagsNeverGuessFromTheRow(t *testing.T) {
	var raw searchResponse
	fixtureData(t, "search_page_keyboard.json", &raw)
	items, _, _ := raw.items(1)
	byID := make(map[string]Item, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}

	row, ok := byID["1101091634438"]
	if !ok {
		t.Fatal("fixture is missing 1101091634438")
	}
	if row.Uploaded != "" {
		t.Errorf("uploaded = %q, want empty: 有线 is a connection type, not a publish age", row.Uploaded)
	}
	if row.Condition != "轻微使用痕迹" || row.Brand != "Logitech/罗技" {
		t.Errorf("condition/brand = %q/%q", row.Condition, row.Brand)
	}
	var wired, fast *ItemLabel
	for i, l := range row.Labels {
		switch l.Value {
		case "有线":
			wired = &row.Labels[i]
		case "回复超快":
			fast = &row.Labels[i]
		}
	}
	if wired == nil || wired.Name != tagUnknown {
		t.Errorf("有线 label = %+v, want name %q", wired, tagUnknown)
	}
	// 750 is seller service wording ("回复超快"), not a credit rating.
	if fast == nil || fast.Name != tagSellerBadge {
		t.Errorf("回复超快 label = %+v, want name %q", fast, tagSellerBadge)
	}
	if row.Wants != 1 {
		t.Errorf("wants = %d, want 1", row.Wants)
	}

	service, ok := byID["1073976023739"]
	if !ok {
		t.Fatal("fixture is missing 1073976023739")
	}
	if service.Uploaded != "" {
		t.Errorf("uploaded = %q, want empty: this row carries only a wants tag and a seller badge", service.Uploaded)
	}
	if len(service.Labels) != 1 || service.Labels[0].Name != tagSellerBadge || service.Labels[0].Value != "回复超快" {
		t.Errorf("labels = %+v, want one seller_badge 回复超快", service.Labels)
	}
	if service.Wants != 710 {
		t.Errorf("wants = %d, want 710", service.Wants)
	}

	// Credit wording keeps its own name; it is the only 919 tag in the page.
	var credits int
	for _, it := range items {
		for _, l := range it.Labels {
			switch l.Name {
			case tagCredit:
				credits++
				if l.Value != "卖家信用极好" && l.Value != "卖家信用优秀" {
					t.Errorf("credit label holds non-credit text: %q", l.Value)
				}
			case tagSellerBadge:
				switch l.Value {
				case "回复超快", "百分百好评", "发货极快":
				default:
					t.Errorf("seller_badge label holds unexpected text: %q", l.Value)
				}
			}
		}
	}
	if credits == 0 {
		t.Error("no credit labels parsed: 919 tags were dropped")
	}
}

// TestSearchUploadedOnlyFromThePublishTag pins that a whole live page never
// puts a spec tag into `uploaded`: only labelId 752 (or its wording) may.
func TestSearchUploadedOnlyFromThePublishTag(t *testing.T) {
	var raw searchResponse
	fixtureData(t, "search_page_keyboard.json", &raw)
	items, _, _ := raw.items(1)
	if len(items) != 30 {
		t.Fatalf("items = %d, want 30", len(items))
	}
	for _, it := range items {
		if it.Uploaded != "" && !strings.Contains(it.Uploaded, "发布") {
			t.Errorf("item %s: uploaded = %q, which is not a publish-age tag", it.ID, it.Uploaded)
		}
	}
}

// TestSearchTagRoleNamesByID pins the role table directly, including the ids
// that must stay neutral.
func TestSearchTagRoleNamesByID(t *testing.T) {
	cases := []struct {
		labelID, content, want string
	}{
		{"752", "28分钟前发布", tagPublished},
		{"752", "17小时前发布", tagPublished},
		{"756", "25分钟前降价", tagDroppedAt},
		{"749", "累计降价15%", tagPriceDrop},
		{"9", "26人想要", tagWants},
		{"919", "卖家信用极好", tagCredit},
		{"750", "回复超快", tagSellerBadge},
		{"750", "百分百好评", tagSellerBadge},
		{"271", "有线", tagUnknown},
		{"333", "机械键盘", tagUnknown},
		{"42", "购入价2折", tagUnknown},
		{"36", "轻微使用痕迹", tagCondition},
		{"350", "功能完好无维修", tagRepair},
	}
	for _, c := range cases {
		if got := fishTagRole(c.labelID, c.content, ""); got != c.want {
			t.Errorf("fishTagRole(%q, %q) = %q, want %q", c.labelID, c.content, got, c.want)
		}
	}
	// An unknown id whose words are unmistakable is still named by the words.
	if got := fishTagRole("9999", "5分钟前发布", ""); got != tagPublished {
		t.Errorf("content fallback = %q, want %q", got, tagPublished)
	}
}
