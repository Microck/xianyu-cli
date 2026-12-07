package xianyu

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// fakeAccount is an Account that holds a cookie header in memory. It replaces
// the Galleton daemon in unit tests, where the daemon itself is exercised by
// the cli harness.
type fakeAccount struct {
	mu     sync.Mutex
	cookie string
	// served, when set, answers the request instead of the test's header
	// routing; it lets a test assert on the request the client built.
	served func(url string, header http.Header, body []byte) (int, http.Header, []byte)
	userID string
}

func (f *fakeAccount) Send(_ context.Context, method, rawURL string, header http.Header, body []byte) (int, http.Header, []byte, error) {
	// No lock here: a test's handler may call setCookie while the request is
	// in flight, and holding the mutex would deadlock it.
	status, h, respBody := f.served(rawURL, header, body)
	return status, h, respBody, nil
}

func (f *fakeAccount) CookieHeader(_ context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cookie, nil
}

func (f *fakeAccount) Renew(context.Context) error { return nil }

func (f *fakeAccount) UserID() string { return f.userID }

func (f *fakeAccount) setCookie(c string) {
	f.mu.Lock()
	f.cookie = c
	f.mu.Unlock()
}

func readAll(r *http.Request) ([]byte, error) {
	return io.ReadAll(r.Body)
}

func readBody(resp *http.Response) []byte {
	if resp == nil {
		return nil
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return raw
}

func urlQueryEscape(s string) string { return url.QueryEscape(s) }

func TestCallSendsSignedDataAndDecodes(t *testing.T) {
	var gotQuery, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		raw, _ := readAll(r)
		gotBody = string(raw)
		_, _ = w.Write([]byte(`{"ret":["SUCCESS::调用成功"],"data":{"itemDO":{"itemId":"42","title":"hello","soldPrice":"12.34"}}}`))
	}))
	defer srv.Close()
	c := New()
	c.Base = srv.URL
	acct := &fakeAccount{cookie: "_m_h5_tk=token_123; unb=7; cookie2=x"}
	c.Account = acct
	acct.served = func(url string, header http.Header, body []byte) (int, http.Header, []byte) {
		resp, _ := http.Post(srv.URL+strings.TrimPrefix(url, srv.URL), header.Get("Content-Type"), strings.NewReader(string(body)))
		raw := readBody(resp)
		return resp.StatusCode, resp.Header, raw
	}
	it, _, err := c.Item(context.Background(), "42")
	if err != nil {
		t.Fatal(err)
	}
	if it.ID != "42" || it.Title != "hello" || it.Price != 12.34 {
		t.Fatalf("item = %+v", it)
	}
	if !strings.Contains(gotQuery, "sign=") || !strings.Contains(gotQuery, "appKey=34839810") {
		t.Errorf("query missing sign/appKey: %s", gotQuery)
	}
	// The body must be `data=<escaped json>`; the exact bytes are what the
	// signature covers.
	want := "data=" + urlQueryEscape(`{"itemId":"42"}`)
	if gotBody != want {
		t.Fatalf("body = %q, want %q", gotBody, want)
	}
}

func TestCallRetriesOnceOnTokenExpired(t *testing.T) {
	calls := 0
	c := New()
	c.Base = "http://example.invalid"
	acct := &fakeAccount{cookie: "_m_h5_tk=old_1; unb=7"}
	acct.served = func(url string, header http.Header, body []byte) (int, http.Header, []byte) {
		calls++
		if calls == 1 {
			acct.setCookie("_m_h5_tk=new_2; unb=7")
			return 200, nil, []byte(`{"ret":["FAIL_SYS_TOKEN_EXOIRED::令牌过期"]}`)
		}
		if !strings.Contains(url, "sign=") {
			t.Error("no sign on the retry")
		}
		return 200, nil, []byte(`{"ret":["SUCCESS::调用成功"],"data":{"title":"ok"}}`)
	}
	c.Account = acct
	var out struct{ Title string }
	if err := c.call(context.Background(), request{endpoint: EPHomeFeed, data: "{}"}, &out); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || out.Title != "ok" {
		t.Fatalf("calls=%d out=%+v", calls, out)
	}
}

func TestCallGivesUpAfterSecondTokenError(t *testing.T) {
	calls := 0
	c := New()
	acct := &fakeAccount{cookie: "_m_h5_tk=t_1"}
	acct.served = func(url string, header http.Header, body []byte) (int, http.Header, []byte) {
		calls++
		return 200, nil, []byte(`{"ret":["FAIL_SYS_TOKEN_EMPTY::令牌为空"]}`)
	}
	c.Account = acct
	err := c.call(context.Background(), request{endpoint: EPHomeFeed, data: "{}"}, nil)
	if calls != 2 {
		t.Fatalf("calls = %d, want exactly 2", calls)
	}
	var xe *Error
	if !errors.As(err, &xe) || xe.Kind != KindAuth {
		t.Fatalf("err = %v, want KindAuth", err)
	}
}

func TestCallSessionExpiredIsAuthNoRetry(t *testing.T) {
	calls := 0
	c := New()
	acct := &fakeAccount{cookie: "_m_h5_tk=t_1"}
	acct.served = func(string, http.Header, []byte) (int, http.Header, []byte) {
		calls++
		return 200, nil, []byte(`{"ret":["FAIL_SYS_SESSION_EXPIRED::Session过期"]}`)
	}
	c.Account = acct
	err := c.call(context.Background(), request{endpoint: EPSearch, data: "{}"}, nil)
	if calls != 1 {
		t.Fatalf("session expiry must not retry; calls = %d", calls)
	}
	var xe *Error
	if !errors.As(err, &xe) || xe.Kind != KindAuth {
		t.Fatalf("err = %v, want KindAuth", err)
	}
	if !strings.Contains(xe.Msg, "auth login") {
		t.Errorf("message should point at auth login: %s", xe.Msg)
	}
}

func TestCallRGV587IsBlockedNoRetry(t *testing.T) {
	calls := 0
	c := New()
	acct := &fakeAccount{cookie: "_m_h5_tk=t_1"}
	acct.served = func(string, http.Header, []byte) (int, http.Header, []byte) {
		calls++
		return 200, nil, []byte(`{"ret":["RGV587_ERROR::SM::哎哟喂,被挤爆啦,请稍后重试!"]}`)
	}
	c.Account = acct
	err := c.call(context.Background(), request{endpoint: EPSearch, data: "{}"}, nil)
	if calls != 1 {
		t.Fatalf("a risk-control block must never retry; calls = %d", calls)
	}
	var xe *Error
	if !errors.As(err, &xe) || xe.Kind != KindBlocked {
		t.Fatalf("err = %v, want KindBlocked", err)
	}
	if xe.Kind.ExitCode() != 5 {
		t.Errorf("exit code = %d, want 5", xe.Kind.ExitCode())
	}
}

func TestCallUserValidateIsBlocked(t *testing.T) {
	c := New()
	acct := &fakeAccount{cookie: "_m_h5_tk=t_1"}
	acct.served = func(string, http.Header, []byte) (int, http.Header, []byte) {
		return 200, nil, []byte(`{"ret":["FAIL_SYS_USER_VALIDATE::请拖动滑块"]}`)
	}
	c.Account = acct
	err := c.call(context.Background(), request{endpoint: EPSearch, data: "{}"}, nil)
	var xe *Error
	if !errors.As(err, &xe) || xe.Kind != KindBlocked {
		t.Fatalf("err = %v, want KindBlocked", err)
	}
	if !strings.Contains(xe.Msg, "slider") {
		t.Errorf("message should tell the user to clear the slider: %s", xe.Msg)
	}
}

func TestCallHTMLWallIsBlocked(t *testing.T) {
	c := New()
	acct := &fakeAccount{cookie: "_m_h5_tk=t_1"}
	acct.served = func(string, http.Header, []byte) (int, http.Header, []byte) {
		return 200, nil, []byte(`<!doctype html><html><script src="https://g.alicdn.com/baxia/x5sec.js"></script></html>`)
	}
	c.Account = acct
	err := c.call(context.Background(), request{endpoint: EPSearch, data: "{}"}, nil)
	var xe *Error
	if !errors.As(err, &xe) || xe.Kind != KindBlocked {
		t.Fatalf("err = %v, want KindBlocked", err)
	}
}

func TestCallNeedsSession(t *testing.T) {
	c := New()
	err := c.call(context.Background(), request{endpoint: EPSearch, data: "{}"}, nil)
	var xe *Error
	if !errors.As(err, &xe) || xe.Kind != KindAuth {
		t.Fatalf("err = %v, want KindAuth", err)
	}
}

func TestSearchParsesResultList(t *testing.T) {
	body := `{"ret":["SUCCESS::调用成功"],"data":{"resultList":[{"data":{"item":{"main":{
		"exContent":{"itemId":"1001","title":"iPhone 15","area":"杭州","userNickName":"seller1",
			"price":[{"type":"sign","text":"¥"},{"type":"integer","text":"2"},{"type":"integer","text":"700"}],
			"originalPrice":"¥3,999","detailParams":{"soldPrice":"2599.00"},
			"fishTags":{"r2":{"tagList":[{"data":{"content":"95新","propertyText":"成色","type":"text","labelId":"36"}}]},"r3":{"tagList":[{"data":{"content":"12人想要","type":"text","labelId":"9"}}]}}},
		"clickParam":{"args":{"seller_id":"77","wantNum":"12"}}}}}}],
		"resultInfo":{"searchResControlFields":{"hasItems":true,"numFound":1234}}}}`
	c := New()
	acct := &fakeAccount{cookie: "_m_h5_tk=t_1"}
	acct.served = func(string, http.Header, []byte) (int, http.Header, []byte) {
		return 200, nil, []byte(body)
	}
	c.Account = acct
	page, err := c.Search(context.Background(), SearchQuery{Keyword: "iphone", Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1234 || len(page.Items) != 1 {
		t.Fatalf("page = %+v", page)
	}
	it := page.Items[0]
	if it.ID != "1001" || it.Title != "iPhone 15" || it.Price != 2599 {
		t.Errorf("item = %+v", it)
	}
	if it.Condition != "95新" || it.SellerRef != "77" || it.Wants != 12 {
		t.Errorf("item facts = %+v", it)
	}
	if it.OriginalPrice != 3999 {
		t.Errorf("original price = %v", it.OriginalPrice)
	}
	if it.URL != "https://www.goofish.com/item?id=1001" {
		t.Errorf("url = %s", it.URL)
	}
}

func TestSearchSkipsEmptyRows(t *testing.T) {
	body := `{"ret":["SUCCESS::调用成功"],"data":{"resultList":[{"data":{"item":{"main":{"exContent":{}}}}}]}}`
	c := New()
	acct := &fakeAccount{cookie: "_m_h5_tk=t_1"}
	acct.served = func(string, http.Header, []byte) (int, http.Header, []byte) { return 200, nil, []byte(body) }
	c.Account = acct
	page, err := c.Search(context.Background(), SearchQuery{Keyword: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 0 {
		t.Fatalf("items = %+v, want none", page.Items)
	}
}

func TestItemRejectsWrongId(t *testing.T) {
	body := `{"ret":["SUCCESS::调用成功"],"data":{"itemDO":{"itemId":"99","title":"x"}}}`
	c := New()
	acct := &fakeAccount{cookie: "_m_h5_tk=t_1"}
	acct.served = func(string, http.Header, []byte) (int, http.Header, []byte) { return 200, nil, []byte(body) }
	c.Account = acct
	_, _, err := c.Item(context.Background(), "42")
	var xe *Error
	if !errors.As(err, &xe) || xe.Kind != KindAPIChanged {
		t.Fatalf("err = %v, want KindAPIChanged", err)
	}
}

func TestItemDetailParsesLabelsAndSeller(t *testing.T) {
	body := `{"ret":["SUCCESS::调用成功"],"data":{
		"itemDO":{"itemId":"42","title":"iPhone","desc":"good","soldPrice":2599,"oriPrice":"3999",
			"itemStatusStr":"在卖","wantCnt":3,"browseCnt":100,"collectCnt":9,"gmtCreate":1735689600000,
			"itemLabelExtList":[{"propertyText":"成色","valueText":"95新"},{"propertyText":"存储容量","valueText":"256GB"}],
			"imageInfos":[{"url":"https://img/1.jpg"}]},
		"sellerDO":{"sellerId":"77","nick":"小王","publishCity":"杭州","itemCount":12,"replyRatio24h":"95"}}}`
	c := New()
	acct := &fakeAccount{cookie: "_m_h5_tk=t_1"}
	acct.served = func(string, http.Header, []byte) (int, http.Header, []byte) { return 200, nil, []byte(body) }
	c.Account = acct
	it, s, err := c.Item(context.Background(), "42")
	if err != nil {
		t.Fatal(err)
	}
	if it.Condition != "95新" || it.Status != "在卖" || it.Wants != 3 || it.Views != 100 {
		t.Errorf("item = %+v", it)
	}
	if len(it.Labels) != 2 || it.Labels[1].Value != "256GB" {
		t.Errorf("labels = %+v", it.Labels)
	}
	if it.CreatedAt.IsZero() {
		t.Error("created_at not parsed")
	}
	if s.ID != "77" || s.Nick != "小王" || s.City != "杭州" || s.Items != 12 || s.ReplyRatio != 95 {
		t.Errorf("seller = %+v", s)
	}
}

func TestMeNeedsUnb(t *testing.T) {
	c := New()
	acct := &fakeAccount{cookie: "_m_h5_tk=t_1"}
	c.Account = acct
	_, err := c.Me(context.Background())
	var xe *Error
	if !errors.As(err, &xe) || xe.Kind != KindAuth {
		t.Fatalf("err = %v, want KindAuth", err)
	}
}
