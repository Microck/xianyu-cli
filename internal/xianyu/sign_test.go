package xianyu

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestSignVector pins the signer to the reference vector from the research
// appendix. The guest path cannot prove the signature against the server
// (session checks preempt it), so this vector is the only offline proof.
func TestSignVector(t *testing.T) {
	got := Sign("1796590474597", "0fab1e6eb84f45f5c9fc38efdc9c12ff", `{"itemId":"1045171414271"}`)
	const want = "f595951013c0597bd8be1ca8c77aeb36"
	if got != want {
		t.Fatalf("Sign() = %s, want %s", got, want)
	}
}

func TestTokenFromCookieHeader(t *testing.T) {
	cases := map[string]string{
		"_m_h5_tk=524b72a6eec_1796598; cookie2=x": "524b72a6eec",
		"foo=1; _m_h5_tk=abc_1":                   "abc",
		"cookie2=x":                               "",
		"":                                        "",
	}
	for header, want := range cases {
		if got := TokenFromCookieHeader(header); got != want {
			t.Errorf("TokenFromCookieHeader(%q) = %q, want %q", header, got, want)
		}
	}
}

func TestCookieValue(t *testing.T) {
	header := "unb=2200000000001; tracknick=%E5%B0%8F%E7%8E%8B; cookie2=abc"
	if got := CookieValue(header, "unb"); got != "2200000000001" {
		t.Errorf("unb = %q", got)
	}
	if got := CookieValue(header, "cookie2"); got != "abc" {
		t.Errorf("cookie2 = %q", got)
	}
	if got := CookieValue(header, "missing"); got != "" {
		t.Errorf("missing = %q", got)
	}
}

// TestPayloadFilters checks the search payload grammar the site documents:
// priceRange before quickFilter, joined with semicolons, and fromFilter set
// whenever a filter or sort applies.
func TestPayloadFilters(t *testing.T) {
	q := SearchQuery{Keyword: "iphone 15", PriceMin: 2000, PriceMax: 3000, Conditions: []string{"filterPersonal", "filterFreePostage"}, PublishDays: 7, Page: 2}
	raw, err := q.Payload()
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatal(err)
	}
	filter := body["propValueStr"].(map[string]any)["searchFilter"].(string)
	want := "priceRange:2000,3000;publishDays:7;quickFilter:filterPersonal,filterFreePostage"
	if filter != want {
		t.Fatalf("searchFilter = %q, want %q", filter, want)
	}
	if body["fromFilter"] != true {
		t.Error("fromFilter must be true when a filter applies")
	}
	if body["pageNumber"] != float64(2) || body["rowsPerPage"] != float64(30) {
		t.Errorf("page/rows = %v/%v", body["pageNumber"], body["rowsPerPage"])
	}
}

func TestPayloadOpenEndedPrice(t *testing.T) {
	q := SearchQuery{Keyword: "x", PriceMax: 100}
	raw, _ := q.Payload()
	var body map[string]any
	_ = json.Unmarshal([]byte(raw), &body)
	filter := body["propValueStr"].(map[string]any)["searchFilter"].(string)
	if filter != "priceRange:undefined,100" {
		t.Fatalf("filter = %q", filter)
	}
}

func TestPayloadSort(t *testing.T) {
	for sort, want := range map[string][2]string{
		"newest":            {"create", "desc"},
		"price_low_to_high": {"price", "asc"},
		"price_high_to_low": {"price", "desc"},
		"price_drop":        {"reduce", "desc"},
		"credit":            {"credit", "credit_desc"},
		"":                  {"", ""},
		"relevance":         {"", ""},
	} {
		raw, err := (SearchQuery{Keyword: "x", Sort: sort}).Payload()
		if err != nil {
			t.Fatalf("Sort %q: %v", sort, err)
		}
		var body map[string]any
		_ = json.Unmarshal([]byte(raw), &body)
		if body["sortField"] != want[0] || body["sortValue"] != want[1] {
			t.Errorf("Sort %q gave %v/%v, want %v", sort, body["sortField"], body["sortValue"], want)
		}
	}
}

// TestPayloadEveryQuickFilter pins the checkboxes the CLI ships, in the order
// the live search page lists them, so a filter cannot be renamed into one the
// endpoint ignores. Only filters with a live proof are here; the grammar still
// carries any quickFilter the endpoint accepts.
func TestPayloadEveryQuickFilter(t *testing.T) {
	want := []string{
		"filterPersonal", "filterAppraise", "filterFreePostage",
		"filterHighLevelYxpSeller", "filterNew", "inspectedPhone", "filterOneKeyResell",
	}
	if len(QuickFilters) != len(want) {
		t.Fatalf("QuickFilters has %d entries, want the site's %d", len(QuickFilters), len(want))
	}
	for i, qf := range QuickFilters {
		if qf.Value != want[i] {
			t.Errorf("QuickFilters[%d] = %q, want %q", i, qf.Value, want[i])
		}
	}
	raw, err := (SearchQuery{Keyword: "x", Conditions: want}).Payload()
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(raw), &body)
	got := body["propValueStr"].(map[string]any)["searchFilter"].(string)
	if want := "quickFilter:" + strings.Join(want, ","); got != want {
		t.Errorf("searchFilter = %q, want %q", got, want)
	}
}

// TestPayloadRegion pins the place filter: the site sends extraFilterValue as
// a JSON string holding divisionList, and fromFilter is set.
func TestPayloadRegion(t *testing.T) {
	raw, err := (SearchQuery{Keyword: "x", Division: Division{Province: "浙江", City: "杭州", Area: "西湖区"}}).Payload()
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatal(err)
	}
	if body["fromFilter"] != true {
		t.Error("fromFilter must be true when a place filter applies")
	}
	extra, ok := body["extraFilterValue"].(string)
	if !ok {
		t.Fatalf("extraFilterValue = %v, want the JSON string the site sends", body["extraFilterValue"])
	}
	var place struct {
		DivisionList []struct {
			Province, City, Area string
		}
		ExcludeMultiPlacesSellers string
		ExtraDivision             string
	}
	if err := json.Unmarshal([]byte(extra), &place); err != nil {
		t.Fatalf("extraFilterValue is not JSON: %v (%s)", err, extra)
	}
	if len(place.DivisionList) != 1 || place.DivisionList[0].Province != "浙江" || place.DivisionList[0].City != "杭州" || place.DivisionList[0].Area != "西湖区" {
		t.Errorf("divisionList = %+v", place.DivisionList)
	}
	if place.ExcludeMultiPlacesSellers != "0" {
		t.Errorf("excludeMultiPlacesSellers = %q, want the site's \"0\"", place.ExcludeMultiPlacesSellers)
	}
	// A bare province sends only province, so the whole province matches.
	raw, _ = (SearchQuery{Keyword: "x", Division: Division{Province: "浙江"}}).Payload()
	_ = json.Unmarshal([]byte(raw), &body)
	extra = body["extraFilterValue"].(string)
	if strings.Contains(extra, `"city"`) || strings.Contains(extra, `"area"`) {
		t.Errorf("province-only filter sent %s, want no city or area key", extra)
	}
	// No place is the plain empty object, as before.
	raw, _ = (SearchQuery{Keyword: "x"}).Payload()
	_ = json.Unmarshal([]byte(raw), &body)
	if body["extraFilterValue"] != "{}" {
		t.Errorf("extraFilterValue = %v, want {}", body["extraFilterValue"])
	}
}

func TestPayloadRejectsBadOrder(t *testing.T) {
	_, err := (SearchQuery{Keyword: "x", Sort: "cheapest"}).Payload()
	if err == nil {
		t.Fatal("expected a usage error for an unknown order")
	}
	var xe *Error
	if !asError(err, &xe) || xe.Kind != KindUsage {
		t.Fatalf("expected KindUsage, got %v", err)
	}
}

func TestPayloadUnicodeIsNotEscaped(t *testing.T) {
	// The signature covers the exact bytes, and the site searches on the
	// literal characters; an escaped keyword would change the query.
	raw, err := (SearchQuery{Keyword: "相机"}).Payload()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(raw, `"keyword":"相机"`) {
		t.Errorf("unicode keyword should not be escaped: %s", raw)
	}
}

// TestPriceDecodesEveryWireShape pins the one wire type: a rendered number, a
// rendered string, and the rich-text array all decode through price, and the
// rich-text array keeps both the amount and the text the page shows.
func TestPriceDecodesEveryWireShape(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want float64
		text string
	}{
		{
			name: "rich text",
			raw:  `[{"type":"sign","text":"¥"},{"type":"integer","text":"2"},{"type":"text","text":","},{"type":"integer","text":"700"}]`,
			want: 2700, text: "¥2,700",
		},
		{
			name: "rich text with decimals",
			raw:  `[{"type":"sign","text":"¥"},{"type":"integer","text":"39"},{"type":"decimal","text":".99"}]`,
			want: 39.99, text: "¥39.99",
		},
		{name: "rendered string", raw: `"¥39.99"`, want: 39.99, text: "¥39.99"},
		{name: "number", raw: `39.9`, want: 39.9, text: "¥39.9"},
		{name: "null", raw: `null`, want: 0, text: ""},
		{name: "unknown shape", raw: `{"amount":1}`, want: 0, text: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p price
			if err := json.Unmarshal([]byte(tc.raw), &p); err != nil {
				t.Fatal(err)
			}
			if p.amount != tc.want || p.text != tc.text {
				t.Errorf("price = %v %q, want %v %q", p.amount, p.text, tc.want, tc.text)
			}
		})
	}
}

// TestIDDecodingKeepsLargeNumbersExact pins the other half of finding 6: an id
// that arrives as a JSON number used to be routed through float64, which
// changes the last digits of a goofish item id. A timestamp is the same
// problem on a machine with a 32-bit int.
func TestIDDecodingKeepsLargeNumbersExact(t *testing.T) {
	if got := stringFromJSON(json.RawMessage(`1100289833931`)); got != "1100289833931" {
		t.Errorf("numeric id = %q", got)
	}
	if got := stringFromJSON(json.RawMessage(`"1100289833931"`)); got != "1100289833931" {
		t.Errorf("string id = %q", got)
	}
	if got := stringFromJSON(json.RawMessage(`9007199254740993`)); got != "9007199254740993" {
		t.Errorf("id past 2^53 = %q", got)
	}
	if got, err := int64FromJSON(json.RawMessage(`1794709602000`)); err != nil || got != 1794709602000 {
		t.Errorf("timestamp = %d %v", got, err)
	}
	// A fractional count is a shape change, not a number to truncate.
	if _, err := int64FromJSON(json.RawMessage(`1.5`)); err == nil {
		t.Error("a fractional number should not decode as a count")
	}
}

func asError(err error, target **Error) bool {
	e, ok := err.(*Error)
	if ok {
		*target = e
	}
	return ok
}
