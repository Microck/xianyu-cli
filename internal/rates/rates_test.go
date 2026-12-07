package rates

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeRates is a stand-in for api.frankfurter.dev that speaks its real shape
// and counts the calls, so a cache hit is proven by zero calls, not by a field.
type fakeRates struct {
	srv   *httptest.Server
	calls int
	// fail makes every answer a 500.
	fail bool
	// body overrides the JSON answer; empty means the sample table.
	body string
}

func newFakeRates(t *testing.T) *fakeRates {
	t.Helper()
	f := &fakeRates{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls++
		if f.fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if f.body != "" {
			_, _ = w.Write([]byte(f.body))
			return
		}
		_, _ = w.Write([]byte(`{"amount":1.0,"base":"CNY","date":"2026-12-04",
			"rates":{"EUR":0.13879,"GBP":0.11577,"JPY":24.143,"KRW":197.86,"USD":0.14991}}`))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// stateDir is a disposable state dir, so no test touches a real cache.
func stateDir(t *testing.T) string {
	t.Helper()
	return t.TempDir()
}

func resolve(t *testing.T, dir, url, code string, now func() time.Time) (Result, error) {
	t.Helper()
	return Resolve(context.Background(), Options{StateDir: dir, Currency: code, URL: url, Now: now})
}

func TestResolveFetchesAndConverts(t *testing.T) {
	f := newFakeRates(t)
	dir := stateDir(t)
	res, err := resolve(t, dir, f.srv.URL, "EUR", nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Rate != 0.13879 || res.Date != "2026-12-04" || res.Source != Fresh {
		t.Fatalf("conversion = %+v", res.Conversion)
	}
	// 299 yuan at the ECB's rate, rounded to cents.
	got := res.Convert(299)
	if got == nil || got.Amount != 41.5 || got.Currency != "EUR" {
		t.Fatalf("299 CNY = %+v, want 41.50 EUR", got)
	}
	// The table landed in the state dir for the next invocation.
	if _, err := os.Stat(filepath.Join(dir, CacheFile)); err != nil {
		t.Fatalf("no cache written: %v", err)
	}
}

func TestResolveUsesFreshCacheWithoutNetwork(t *testing.T) {
	f := newFakeRates(t)
	dir := stateDir(t)
	clock := time.Now()
	now := func() time.Time { return clock }
	if _, err := resolve(t, dir, f.srv.URL, "USD", now); err != nil {
		t.Fatal(err)
	}
	// Two hours later the cache is still good, so the server is not asked again.
	clock = clock.Add(2 * time.Hour)
	res, err := resolve(t, dir, f.srv.URL, "USD", now)
	if err != nil {
		t.Fatal(err)
	}
	if f.calls != 1 {
		t.Errorf("calls = %d, want 1: a fresh cache must not refetch", f.calls)
	}
	if res.Source != Cached {
		t.Errorf("source = %q, want cache", res.Source)
	}
}

func TestResolveRefetchesAfterExpiry(t *testing.T) {
	f := newFakeRates(t)
	dir := stateDir(t)
	clock := time.Now()
	now := func() time.Time { return clock }
	if _, err := resolve(t, dir, f.srv.URL, "GBP", now); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(TTL + time.Minute)
	res, err := resolve(t, dir, f.srv.URL, "GBP", now)
	if err != nil {
		t.Fatal(err)
	}
	if f.calls != 2 {
		t.Errorf("calls = %d, want 2: an expired cache refetches", f.calls)
	}
	if res.Source != Fresh {
		t.Errorf("source = %q, want fresh", res.Source)
	}
}

// TestResolveFallsBackToStaleCache pins the promise that a dead network never
// leaves a user with unconverted prices and no word about it.
func TestResolveFallsBackToStaleCache(t *testing.T) {
	f := newFakeRates(t)
	dir := stateDir(t)
	clock := time.Now()
	now := func() time.Time { return clock }
	if _, err := resolve(t, dir, f.srv.URL, "EUR", now); err != nil {
		t.Fatal(err)
	}
	f.fail = true
	clock = clock.Add(TTL + time.Hour)
	res, err := resolve(t, dir, f.srv.URL, "EUR", now)
	if err != nil {
		t.Fatalf("a stale cache must be used: %v", err)
	}
	if res.Source != Stale {
		t.Errorf("source = %q, want stale_cache", res.Source)
	}
	if res.Notice == "" || !strings.Contains(res.Notice, "cached") || !strings.Contains(res.Notice, "2026-12-04") {
		t.Errorf("notice = %q, want the cache date and the reason", res.Notice)
	}
	if res.Convert(100) == nil {
		t.Error("a stale rate must still convert")
	}
}

// TestResolveFailsWithNoCache keeps the hard edge: no rate and no cache is an
// error, never a silent unconverted price.
func TestResolveFailsWithNoCache(t *testing.T) {
	f := newFakeRates(t)
	f.fail = true
	_, err := resolve(t, stateDir(t), f.srv.URL, "EUR", nil)
	if err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("err = %v, want the fetch failure", err)
	}
}

func TestResolveRejectsAnUnknownCurrency(t *testing.T) {
	f := newFakeRates(t)
	_, err := resolve(t, stateDir(t), f.srv.URL, "XYZ", nil)
	if err == nil || !strings.Contains(err.Error(), "no XYZ") {
		t.Fatalf("err = %v, want an unknown-currency refusal", err)
	}
}

func TestResolveRejectsAnEmptyAnswer(t *testing.T) {
	f := newFakeRates(t)
	f.body = `{"amount":1,"base":"CNY","date":"2026-12-04","rates":{}}`
	if _, err := resolve(t, stateDir(t), f.srv.URL, "EUR", nil); err == nil {
		t.Fatal("an empty rate table must not resolve")
	}
}

func TestResolveCNYIsIdentity(t *testing.T) {
	// The base currency must not even look for a rate: no cache, no network.
	res, err := Resolve(context.Background(), Options{StateDir: stateDir(t), Currency: "CNY", URL: "http://127.0.0.1:1/"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Rate != 1 || res.Convert(299) != nil {
		t.Errorf("CNY resolved to %+v and converted a price; both should be a no-op", res.Conversion)
	}
}

func TestRoundFollowsTheCurrency(t *testing.T) {
	cases := []struct {
		amount   float64
		currency string
		want     float64
	}{
		{41.5075, "EUR", 41.51},
		{41.5049, "EUR", 41.5},
		{6300.9, "JPY", 6301},
		{1234.4, "KRW", 1234},
	}
	for _, tc := range cases {
		if got := Round(tc.amount, tc.currency); got != tc.want {
			t.Errorf("Round(%v, %s) = %v, want %v", tc.amount, tc.currency, got, tc.want)
		}
	}
}

func TestMoneyFormat(t *testing.T) {
	cases := []struct {
		m    Money
		want string
	}{
		{Money{Amount: 38.2, Currency: "EUR"}, "€38.20"},
		{Money{Amount: 6300, Currency: "JPY"}, "JP¥6,300"},
		{Money{Amount: 1234.5, Currency: "USD"}, "$1,234.50"},
		{Money{Amount: 1234567, Currency: "KRW"}, "₩1,234,567"},
		{Money{}, ""},
	}
	for _, tc := range cases {
		if got := tc.m.Format(); got != tc.want {
			t.Errorf("Format(%+v) = %q, want %q", tc.m, got, tc.want)
		}
	}
}

func TestValidate(t *testing.T) {
	if got, err := Validate(" eur "); err != nil || got != "EUR" {
		t.Fatalf("Validate = %q, %v", got, err)
	}
	for _, bad := range []string{"EURO", "E", "E1R"} {
		if _, err := Validate(bad); err == nil {
			t.Errorf("Validate(%q) accepted it", bad)
		}
	}
	// Empty means "no conversion", not an error.
	if got, err := Validate(""); err != nil || got != "" {
		t.Errorf("Validate(\"\") = %q, %v", got, err)
	}
}

// TestCacheIsPrivate keeps the state file out of other users' reach, like the
// rest of the state dir.
func TestCacheIsPrivate(t *testing.T) {
	f := newFakeRates(t)
	dir := stateDir(t)
	if _, err := resolve(t, dir, f.srv.URL, "EUR", nil); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, CacheFile))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		t.Errorf("cache mode = %v, want no group or other access", perm)
	}
}

// TestCachedTableRoundTrips proves the cache file is the same table the fetch
// produced, including the instant that drives expiry.
func TestCachedTableRoundTrips(t *testing.T) {
	dir := stateDir(t)
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	table := Table{Base: "CNY", Date: "2026-12-04", Rates: map[string]float64{"EUR": 0.13879}, FetchedAt: now}
	if err := writeCache(filepath.Join(dir, CacheFile), table); err != nil {
		t.Fatal(err)
	}
	got, err := readCache(filepath.Join(dir, CacheFile))
	if err != nil {
		t.Fatal(err)
	}
	if !got.FetchedAt.Equal(now) || got.Rates["EUR"] != 0.13879 || got.Date != "2026-12-04" {
		t.Errorf("cache = %+v", got)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, CacheFile))
	var generic map[string]any
	if err := json.Unmarshal(raw, &generic); err != nil {
		t.Errorf("the cache is not json: %v", err)
	}
}
