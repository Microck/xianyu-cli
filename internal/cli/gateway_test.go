package cli_test

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
)

// gateway is a fake mtop gateway. It records every call and answers from the
// per-test reply, so the harness checks the request the CLI actually signed
// and the shape it parses.
type gateway struct {
	url string
	srv *httptest.Server

	mu            sync.Mutex
	calls         []gatewayCall
	reply         func() (string, []string)
	detail        bool
	listings      bool
	emptyListings bool // answer the item list with the live zero-listing shape
}

// gatewayCall is one request the CLI made, with the signature parameters.
type gatewayCall struct {
	API   string
	Query map[string]string
	Data  string
}

func newGateway(t *testing.T) *gateway {
	t.Helper()
	g := &gateway{}
	g.srv = httptest.NewServer(http.HandlerFunc(g.handle))
	t.Cleanup(g.srv.Close)
	g.url = g.srv.URL
	return g
}

func (g *gateway) handle(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	form := map[string][]string{}
	_ = parseForm(string(raw), form)
	data := ""
	if v, ok := form["data"]; ok && len(v) > 0 {
		data = v[0]
	}
	query := map[string]string{}
	for k, v := range r.URL.Query() {
		if len(v) > 0 {
			query[k] = v[0]
		}
	}
	g.mu.Lock()
	g.calls = append(g.calls, gatewayCall{API: query["api"], Query: query, Data: data})
	reply := g.reply
	detail := g.detail
	listings := g.listings
	emptyListings := g.emptyListings
	api := query["api"]
	g.mu.Unlock()

	if reply != nil {
		ret, sets := reply()
		w.Header().Set("Content-Type", "application/json")
		if len(sets) > 0 {
			for _, c := range sets {
				w.Header().Add("Set-Cookie", c)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ret": []string{ret}, "data": map[string]any{}})
		return
	}
	switch {
	case api == "mtop.idle.web.xyh.item.list" && emptyListings:
		// The live answer for an account with no listings: no cardList key at
		// all, nextPage as a bool, totalCount 0.
		_, _ = w.Write([]byte(`{"ret":["SUCCESS::调用成功"],"data":{"itemTopicList":[],"needDecryptKeys":[],"needDecryptKeysV2":[],"nextPage":false,"serverDecryptKeys":[],"serverTime":"2026-12-07 10:04:35","topItem":{},"totalCount":0}}`))
	case api == "mtop.idle.web.xyh.item.list" && listings:
		_, _ = w.Write([]byte(`{"ret":["SUCCESS::调用成功"],"data":{"cardList":[{"cardData":{"id":"1001","title":"我的旧相机","itemStatus":0,"priceInfo":{"price":"1200"},"picInfo":{"picUrl":"https://img/1.jpg"}}}],"nextPage":2}}`))
	case api == "mtop.taobao.idle.pc.detail" && detail:
		_, _ = w.Write([]byte(`{"ret":["SUCCESS::调用成功"],"data":{"itemDO":{"itemId":"42","title":"iPhone","desc":"good","soldPrice":"2599","itemStatusStr":"在卖","itemLabelExtList":[{"propertyText":"成色","valueText":"95新"}]},"sellerDO":{"sellerId":"77","nick":"小王","publishCity":"杭州"}}}`))
	case api == "mtop.taobao.idlemtopsearch.pc.search":
		_, _ = w.Write([]byte(`{"ret":["SUCCESS::调用成功"],"data":{"resultList":[{"data":{"item":{"main":{"exContent":{"itemId":"1001","title":"iPhone 15","area":"杭州","detailParams":{"soldPrice":"2599"},"price":[{"type":"sign","text":"¥"},{"type":"integer","text":"2599"}]},"clickParam":{"args":{"seller_id":"77"}}}}}}],"resultInfo":{"searchResControlFields":{"hasItems":true,"numFound":42}}}}`))
	case api == "mtop.idle.web.user.page.head":
		// kcUserId is the identity the endpoint promises. A public lookup fills
		// the id in from the request; the authenticated check requires the
		// answer's own.
		_, _ = w.Write([]byte(`{"ret":["SUCCESS::调用成功"],"data":{"baseInfo":{"kcUserId":"2200000000001"},"module":{"base":{"displayName":"小王","city":"杭州"},"itemCount":"12"}}}`))
	default:
		_, _ = w.Write([]byte(`{"ret":["SUCCESS::调用成功"],"data":{}}`))
	}
}

// sign mirrors the CLI's signer, so a test can verify the signature the client
// computed against the exact body it sent.
func sign(t, token, data string) string {
	sum := md5.Sum([]byte(token + "&" + t + "&34839810&" + data))
	return hex.EncodeToString(sum[:])
}

func parseForm(raw string, out map[string][]string) error {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return err
	}
	for k, v := range values {
		out[k] = v
	}
	return nil
}
