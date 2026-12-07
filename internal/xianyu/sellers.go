package xianyu

import (
	"context"
	"encoding/json"
)

// Seller fetches a public user page header. Goofish has no single profile
// call: the head block carries the credit wording and location, and the
// listings come from the item list with the user's id. A public lookup answers
// for the id that was asked for whatever the block says, so the returned id is
// filled in from the request when the answer carries none.
func (c *Client) Seller(ctx context.Context, id string) (*Seller, error) {
	var raw headResponse
	payload := `{"userId":` + quote(id) + `}`
	if err := c.call(ctx, request{endpoint: EPUserHead, data: payload}, &raw); err != nil {
		return nil, err
	}
	s := raw.parse()
	if s.ID == "" {
		s.ID = id
		s.URL = personalURL(id)
	}
	return s, nil
}

type headResponse struct {
	BaseInfo struct {
		// KCUserID is the numeric account id the head call answered for. It
		// validates that the response belongs to the user that was asked for;
		// a SUCCESS answer without it names no account at all.
		KCUserID json.RawMessage `json:"kcUserId"`
	} `json:"baseInfo"`
	Module struct {
		Base struct {
			DisplayName string `json:"displayName"`
			Nick        string `json:"nick"`
			City        string `json:"city"`
			IPLocation  string `json:"ipLocation"`
			// YlzTags is where the real responses put the credit badges
			// ({text, code, type, attributes}), not module.ylzTags.
			YlzTags []struct {
				Text string `json:"text"`
				Tag  string `json:"tag"`
			} `json:"ylzTags"`
		} `json:"base"`
		YlzTags []struct {
			Text string `json:"text"`
			Tag  string `json:"tag"`
		} `json:"ylzTags"`
		// Tabs.item.number is the listing count ("7" in the fixture). The
		// flat module.itemCount this used to read does not exist, so `user
		// show` reported no listings for every user.
		Tabs struct {
			Item struct {
				Number json.RawMessage `json:"number"`
			} `json:"item"`
		} `json:"tabs"`
		ItemCount json.RawMessage `json:"itemCount"`
	} `json:"module"`
}

// parse reads the header block. The real answer nests the same fields under
// several keys depending on the page the request came from, so the reader
// takes whatever the block offers and leaves the rest empty rather than
// failing: a profile with no tags is still a profile.
//
// The id is the answer's own kcUserId and nothing else, so a caller that needs
// proof the login works can tell an answer about the session's account from one
// that names nobody.
func (r headResponse) parse() *Seller {
	s := &Seller{
		ID:   stringFromJSON(r.BaseInfo.KCUserID),
		Nick: firstNonEmpty(r.Module.Base.DisplayName, r.Module.Base.Nick),
		City: firstNonEmpty(r.Module.Base.City, r.Module.Base.IPLocation),
		// The count lives at module.tabs.item.number; module.itemCount is
		// kept as a fallback for the older shape.
		Items: intFromJSON(firstRaw(r.Module.Tabs.Item.Number, r.Module.ItemCount)),
	}
	for _, tag := range append(r.Module.Base.YlzTags, r.Module.YlzTags...) {
		if text := firstNonEmpty(tag.Text, tag.Tag); text != "" {
			s.Tags = append(s.Tags, text)
		}
	}
	if s.ID != "" {
		s.URL = personalURL(s.ID)
	}
	return s
}

// personalURL is the public profile page for a user id.
func personalURL(id string) string { return "https://www.goofish.com/personal?userId=" + id }

// firstRaw returns the first non-empty raw message.
func firstRaw(values ...json.RawMessage) json.RawMessage {
	for _, v := range values {
		if len(v) > 0 && string(v) != "null" {
			return v
		}
	}
	return nil
}

// SellerItems lists a user's live listings, one page at a time.
func (c *Client) SellerItems(ctx context.Context, userID string, page, perPage int) (*Seller, error) {
	if page <= 0 {
		page = 1
	}
	if perPage <= 0 {
		perPage = 20
	}
	payload, err := json.Marshal(map[string]any{
		"needGroupInfo": true,
		"pageNumber":    page,
		"userId":        userID,
		"pageSize":      perPage,
	})
	if err != nil {
		return nil, err
	}
	var raw listResponse
	if err := c.call(ctx, request{endpoint: EPMyItems, data: string(payload)}, &raw); err != nil {
		return nil, err
	}
	s, err := raw.parse()
	if err != nil {
		return nil, err
	}
	s.ID = userID
	s.Page, s.NextPage = page, raw.NextPage.next(page)
	return s, nil
}

// Favorites lists the account's favorited items, one page at a time.
func (c *Client) Favorites(ctx context.Context, page, perPage int) (SearchPage, error) {
	if page <= 0 {
		page = 1
	}
	if perPage <= 0 {
		perPage = 20
	}
	payload, err := json.Marshal(map[string]any{
		"pageNumber":  page,
		"rowsPerPage": perPage,
		"type":        "DEFAULT",
	})
	if err != nil {
		return SearchPage{}, err
	}
	var raw favoritesResponse
	if err := c.call(ctx, request{endpoint: EPFavorites, data: string(payload)}, &raw); err != nil {
		return SearchPage{}, err
	}
	out := SearchPage{Page: page, PerPage: perPage, Total: raw.TotalCount}
	out.Items = raw.items()
	if raw.NextPage {
		out.NextPage = page + 1
	}
	return out, nil
}

// listResponse is the own-listings answer: cardList rows with cardData.
//
// cardList and totalCount are kept raw because the gateway drops the list
// entirely when it has nothing to report: an account with no listings answers
// {"itemTopicList":[],"nextPage":false,"totalCount":0,...} with no cardList
// key at all. Reading that as a schema change made `me listings` fail with
// exit 7 on a perfectly good empty page. An absent list next to a totalCount
// is an empty page; only an answer with neither key is a real break.
type listResponse struct {
	CardList   json.RawMessage `json:"cardList"`
	TotalCount json.RawMessage `json:"totalCount"`
	NextPage   nextPageFlag    `json:"nextPage"`
}

// listRow is one cardList entry.
type listRow struct {
	CardData struct {
		ID         json.RawMessage `json:"id"`
		Title      string          `json:"title"`
		ItemID     json.RawMessage `json:"itemId"`
		ItemStatus int             `json:"itemStatus"`
		PicInfo    struct {
			PicURL string `json:"picUrl"`
		} `json:"picInfo"`
		PriceInfo struct {
			Price string `json:"price"`
			Pre   string `json:"preText"`
		} `json:"priceInfo"`
	} `json:"cardData"`
}

// nextPageFlag is the listing answer's nextPage. The live field is a bool
// (`"nextPage":false` on a one-page answer); a numeric page is also read,
// because that is the shape the favourite list documents.
type nextPageFlag struct {
	More bool
	Page int
}

func (f *nextPageFlag) UnmarshalJSON(raw []byte) error {
	var flag bool
	if json.Unmarshal(raw, &flag) == nil {
		*f = nextPageFlag{More: flag}
		return nil
	}
	var page int
	if json.Unmarshal(raw, &page) == nil {
		*f = nextPageFlag{More: page > 0, Page: page}
		return nil
	}
	// An unknown shape leaves the flag unset: a page with rows still lists
	// them, and the caller simply cannot offer a next page.
	return nil
}

// next returns the page number to advertise, or 0 when there is no next page.
func (f nextPageFlag) next(page int) int {
	if !f.More {
		return 0
	}
	if f.Page > 0 {
		return f.Page
	}
	return page + 1
}

// parse normalizes the listing list. An absent cardList is an empty page when
// the answer counted the listings (`totalCount` present, 0 for a new account);
// an answer that carries neither key is a schema break, not an empty page.
func (r listResponse) parse() (*Seller, error) {
	if len(r.CardList) == 0 && len(r.TotalCount) == 0 {
		return nil, &Error{
			Kind:     KindAPIChanged,
			Endpoint: "POST " + EPMyItems.String(),
			Msg:      "goofish returned a response the cli does not understand",
		}
	}
	var rows []listRow
	if len(r.CardList) > 0 {
		if err := json.Unmarshal(r.CardList, &rows); err != nil {
			return nil, &Error{Kind: KindAPIChanged, Endpoint: "POST " + EPMyItems.String(), Msg: "goofish returned a response the cli does not understand"}
		}
	}
	s := &Seller{Items: intFromJSON(r.TotalCount)}
	for _, row := range rows {
		d := row.CardData
		id := firstNonEmpty(stringFromJSON(d.ID), stringFromJSON(d.ItemID))
		if id == "" || d.Title == "" {
			continue
		}
		it := Item{ID: id, Title: d.Title, Currency: "CNY", URL: urlFor(id)}
		it.Price, it.PriceText = priceString(d.PriceInfo.Price)
		if d.PicInfo.PicURL != "" {
			it.Images = []string{d.PicInfo.PicURL}
		}
		if d.ItemStatus != 0 {
			it.Status = "delisted"
		}
		s.Lists = append(s.Lists, it)
	}
	return s, nil
}

// favoritesResponse is the favourited-items answer. The real envelope is
// {items: FavorItem[], nextPage: bool, totalCount: int}; this used to read a
// `list` key that no live response carries, so `me favorites` always printed
// an empty array with no error.
type favoritesResponse struct {
	Items []struct {
		ID            json.RawMessage `json:"id"`
		LongItemID    json.RawMessage `json:"longItemId"`
		Title         string          `json:"title"`
		Price         price           `json:"price"`
		OriginalPrice price           `json:"originalPrice"`
		PicURL        string          `json:"picUrl"`
	} `json:"items"`
	NextPage   bool `json:"nextPage"`
	TotalCount int  `json:"totalCount"`
}

func (r favoritesResponse) items() []Item {
	out := make([]Item, 0, len(r.Items))
	for _, row := range r.Items {
		id := firstNonEmpty(stringFromJSON(row.LongItemID), stringFromJSON(row.ID))
		if id == "" || row.Title == "" {
			continue
		}
		it := Item{ID: id, Title: row.Title, Currency: "CNY", URL: urlFor(id)}
		it.Price, it.PriceText = row.Price.amount, row.Price.text
		if row.OriginalPrice.amount > 0 {
			it.OriginalPrice = row.OriginalPrice.amount
		}
		if row.PicURL != "" {
			it.Images = []string{row.PicURL}
		}
		out = append(out, it)
	}
	return out
}
