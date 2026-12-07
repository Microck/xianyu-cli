package cli_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Microck/xianyu-cli/internal/cli"
)

// fakeRates serves the ECB shape Frankfurter uses and counts calls, so a
// cache hit is proven by the counter rather than by a field.
type fakeRates struct {
	srv   *httptest.Server
	mu    sync.Mutex
	calls int
	fail  bool
}

func newFakeRates(t *testing.T) *fakeRates {
	t.Helper()
	f := &fakeRates{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.calls++
		fail := f.fail
		f.mu.Unlock()
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"amount":1.0,"base":"CNY","date":"2026-12-04",
			"rates":{"EUR":0.13879,"GBP":0.11577,"JPY":24.143,"KRW":197.86,"USD":0.14991}}`))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeRates) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// useRates points the CLI at the fake service for the rest of the test.
func (h *harness) useRates() *fakeRates {
	f := newFakeRates(h.t)
	restore := cli.UseRatesEndpoint(f.srv.URL, f.srv.Client())
	h.t.Cleanup(restore)
	return f
}

// TestSearchConvertsPrices pins the user-visible contract: the yuan fields are
// untouched, a converted field sits next to them, and one rate block describes
// the conversion for the whole response.
func TestSearchConvertsPrices(t *testing.T) {
	h := newHarness(t)
	rates := h.useRates()
	h.login()

	r := h.must("", "search", "iphone", "--currency", "EUR")
	var page struct {
		Items []struct {
			Price          float64 `json:"price"`
			Currency       string  `json:"currency"`
			PriceConverted *struct {
				Amount   float64 `json:"amount"`
				Currency string  `json:"currency"`
			} `json:"price_converted"`
		} `json:"items"`
		Rate *struct {
			Currency string  `json:"currency"`
			Rate     float64 `json:"rate"`
			Date     string  `json:"date"`
			Source   string  `json:"source"`
		} `json:"rate"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &page); err != nil {
		t.Fatalf("%v\n%s", err, r.stdout)
	}
	if len(page.Items) != 1 {
		t.Fatalf("items = %d", len(page.Items))
	}
	it := page.Items[0]
	if it.Price != 2599 || it.Currency != "CNY" {
		t.Errorf("the yuan fields changed: %+v", it)
	}
	// 2599 * 0.13879 = 360.72 (to the cent).
	if it.PriceConverted == nil || it.PriceConverted.Amount != 360.72 || it.PriceConverted.Currency != "EUR" {
		t.Errorf("price_converted = %+v, want 360.72 EUR", it.PriceConverted)
	}
	if page.Rate == nil || page.Rate.Currency != "EUR" || page.Rate.Date != "2026-12-04" || page.Rate.Source != "fresh" {
		t.Errorf("rate = %+v", page.Rate)
	}
	if rates.count() != 1 {
		t.Errorf("rate fetches = %d, want 1", rates.count())
	}
}

// TestCurrencyDefaultsToCNYAndStaysOffline keeps the default cheap: no flag, no
// conversion, no request.
func TestCurrencyDefaultsToCNYAndStaysOffline(t *testing.T) {
	h := newHarness(t)
	rates := h.useRates()
	h.login()

	r := h.must("", "search", "iphone")
	if strings.Contains(r.stdout, "price_converted") || strings.Contains(r.stdout, `"rate"`) {
		t.Errorf("a CNY search converted prices:\n%s", r.stdout)
	}
	if rates.count() != 0 {
		t.Errorf("rate fetches = %d, want 0", rates.count())
	}
}

// TestConfigCurrencyIsTheDefault pins `config set currency` as the default the
// flag overrides. One fetched table holds every currency, so a second code costs
// no second request.
func TestConfigCurrencyIsTheDefault(t *testing.T) {
	h := newHarness(t)
	rates := h.useRates()
	h.login()
	h.must("", "config", "set", "currency", "JPY")

	r := h.must("", "search", "iphone")
	if !strings.Contains(r.stdout, `"currency": "JPY"`) {
		t.Errorf("the config currency did not apply:\n%s", r.stdout)
	}
	// The flag still wins over the config.
	r = h.must("", "search", "iphone", "--currency", "EUR")
	if !strings.Contains(r.stdout, `"currency": "EUR"`) {
		t.Errorf("--currency did not override the config:\n%s", r.stdout)
	}
	if rates.count() != 1 {
		t.Errorf("rate fetches = %d, want 1: one table holds every currency", rates.count())
	}
}

// TestConvertedPriceIsCached pins that the second command reuses the cached
// rate instead of asking again.
func TestConvertedPriceIsCached(t *testing.T) {
	h := newHarness(t)
	rates := h.useRates()
	h.login()
	h.must("", "search", "iphone", "--currency", "EUR")
	h.must("", "search", "iphone", "--currency", "EUR")
	if rates.count() != 1 {
		t.Errorf("rate fetches = %d, want 1: the cache is inside its 12h life", rates.count())
	}
}

// TestStaleCacheIsUsedAndAnnounced pins the fallback promise: a dead rate
// service never leaves prices unconverted, and never does it silently.
func TestStaleCacheIsUsedAndAnnounced(t *testing.T) {
	h := newHarness(t)
	rates := h.useRates()
	h.login()
	h.must("", "search", "iphone", "--currency", "EUR")

	// Backdate the cache past its 12h life and break the service.
	cache := filepath.Join(h.home, "state", "xianyu-cli", "rates.json")
	raw, err := os.ReadFile(cache)
	if err != nil {
		t.Fatal(err)
	}
	var table map[string]any
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	table["fetched_at"] = "2026-12-01T00:00:00Z"
	edited, _ := json.Marshal(table)
	if err := os.WriteFile(cache, edited, 0o600); err != nil {
		t.Fatal(err)
	}
	rates.mu.Lock()
	rates.fail = true
	rates.mu.Unlock()

	r := h.must("", "search", "iphone", "--currency", "EUR")
	if !strings.Contains(r.stdout, `"source": "stale_cache"`) {
		t.Errorf("the response does not say the rates are stale:\n%s", r.stdout)
	}
	if !strings.Contains(r.stderr, "cached exchange rates") {
		t.Errorf("stderr does not explain the stale cache: %q", r.stderr)
	}
}

// TestNoRateAndNoCacheFails pins the hard edge: with nothing to convert by, the
// command exits with a network error instead of printing yuan as if it were
// euros.
func TestNoRateAndNoCacheFails(t *testing.T) {
	h := newHarness(t)
	rates := h.useRates()
	rates.mu.Lock()
	rates.fail = true
	rates.mu.Unlock()
	h.login()

	r := h.run("", "search", "iphone", "--currency", "EUR")
	if r.code != 6 {
		t.Fatalf("exit = %d, want 6 (network)\nstdout: %s\nstderr: %s", r.code, r.stdout, r.stderr)
	}
	if !strings.Contains(r.stderr, "could not convert") && !strings.Contains(r.stderr, "could not fetch exchange rates") {
		t.Errorf("stderr = %q", r.stderr)
	}
}

// TestBadCurrencyIsUsage keeps a typo a usage error, not a network call.
func TestBadCurrencyIsUsage(t *testing.T) {
	h := newHarness(t)
	rates := h.useRates()
	h.login()
	r := h.run("", "search", "iphone", "--currency", "EURO")
	if r.code != 2 {
		t.Fatalf("exit = %d, want 2\n%s", r.code, r.stderr)
	}
	if rates.count() != 0 {
		t.Errorf("a bad code made a request")
	}
}

// TestPrettyShowsBothCurrencies pins the human rendering: the yuan price first,
// the converted amount beside it.
func TestPrettyShowsBothCurrencies(t *testing.T) {
	h := newHarness(t)
	h.useRates()
	h.login()
	r := h.must("", "search", "iphone", "--currency", "EUR", "--format", "pretty")
	if !strings.Contains(r.stdout, "¥2599 (€360.72)") {
		t.Errorf("pretty output does not show both prices:\n%s", r.stdout)
	}
	if !strings.Contains(r.stdout, "prices in EUR at 1 CNY = 0.13879 EUR (2026-12-04)") {
		t.Errorf("pretty output does not name the rate:\n%s", r.stdout)
	}
}

// TestItemConvertsItsPrice covers the single-object command.
func TestItemConvertsItsPrice(t *testing.T) {
	h := newHarness(t)
	h.useRates()
	h.login()
	h.fake.detail = true
	r := h.must("", "item", "42", "--currency", "EUR", "--format", "pretty")
	// 2599 * 0.13879 = 360.72.
	if !strings.Contains(r.stdout, "¥2599 (€360.72)") {
		t.Errorf("item pretty = \n%s", r.stdout)
	}
}

// TestListingPagesConvert keeps the shape one shape across every list command.
func TestListingPagesConvert(t *testing.T) {
	h := newHarness(t)
	h.useRates()
	h.login()
	h.fake.listings = true
	r := h.must("", "me", "listings", "--currency", "EUR")
	var page struct {
		Listings []struct {
			Price          float64 `json:"price"`
			PriceConverted *struct {
				Amount float64 `json:"amount"`
			} `json:"price_converted"`
		} `json:"listings"`
		Rate *struct{ Currency string } `json:"rate"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &page); err != nil {
		t.Fatalf("%v\n%s", err, r.stdout)
	}
	if len(page.Listings) != 1 || page.Listings[0].PriceConverted == nil {
		t.Fatalf("listing = %+v", page.Listings)
	}
	// 1200 * 0.13879 = 166.55.
	if got := page.Listings[0].PriceConverted.Amount; got != 166.55 {
		t.Errorf("converted = %v, want 166.55", got)
	}
	if page.Rate == nil || page.Rate.Currency != "EUR" {
		t.Errorf("rate = %+v", page.Rate)
	}
}
