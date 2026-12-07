// Package rates converts yuan prices into one other currency with the
// European Central Bank's reference rates, served keyless by Frankfurter.
//
// This is the only host the CLI contacts that is not Goofish, and it never goes
// through the session engine: rates are public data with no account attached.
// A copy lands in the state dir so a network failure cannot leave a user with
// prices they cannot read.
package rates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Microck/xianyu-cli/internal/config"
)

// Base is the currency Goofish prices in. Rates are always fetched against it,
// so every converted amount is one multiplication.
const Base = "CNY"

// URL is Frankfurter's latest-rates endpoint: ECB reference rates, no key, no
// account, JSON.
const URL = "https://api.frankfurter.dev/v1/latest?base=" + Base

// TTL is how long a cached rate file stays good. The ECB publishes once per
// working day, so half a day is comfortably inside one publication.
const TTL = 12 * time.Hour

// CacheFile is the file name under the CLI's state dir.
const CacheFile = "rates.json"

// Table is one day's rates: how many units of each currency one Base unit buys.
type Table struct {
	Base      string             `json:"base"`
	Date      string             `json:"date"`
	Rates     map[string]float64 `json:"rates"`
	FetchedAt time.Time          `json:"fetched_at"`
}

// Source says where the table the CLI used came from, for the stderr notice and
// the JSON envelope.
type Source string

const (
	// Fresh is a table fetched by this invocation.
	Fresh Source = "fresh"
	// Cached is a table inside its TTL, reused without a network call.
	Cached Source = "cache"
	// Stale is a table past its TTL, used because the fetch failed.
	Stale Source = "stale_cache"
)

// Conversion is one resolved rate, ready to apply to every price in a response.
type Conversion struct {
	Currency string  `json:"currency"`
	Rate     float64 `json:"rate"`
	// Date is the reference day the rate belongs to, as the source spells it.
	Date string `json:"date"`
	// Source is fresh, cache or stale_cache.
	Source Source `json:"source"`
}

// Money is a converted amount. Amount is already rounded for the currency, so
// a renderer never has to round again.
type Money struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}

// zeroDecimal lists the currencies whose smallest unit is the unit itself, so a
// price in them is rounded to a whole number.
var zeroDecimal = map[string]bool{"JPY": true, "KRW": true, "ISK": true, "VND": true, "CLP": true}

// symbols are the short forms pretty output uses. JPY gets JP¥ because a bare ¥
// next to a yuan price reads as the same currency.
var symbols = map[string]string{
	"AUD": "A$", "BRL": "R$", "CAD": "C$", "CHF": "CHF ", "CNY": "¥", "CZK": "Kč",
	"DKK": "kr", "EUR": "€", "GBP": "£", "HKD": "HK$", "HUF": "Ft", "IDR": "Rp",
	"ILS": "₪", "INR": "₹", "ISK": "kr", "JPY": "JP¥", "KRW": "₩", "MXN": "MX$",
	"MYR": "RM", "NOK": "kr", "NZD": "NZ$", "PHP": "₱", "PLN": "zł", "RON": "lei",
	"SEK": "kr", "SGD": "S$", "THB": "฿", "TRY": "₺", "USD": "$", "ZAR": "R",
}

// Symbol is the currency's short form, or its code and a space when the CLI
// has no symbol for it.
func Symbol(code string) string {
	if s, ok := symbols[code]; ok {
		return s
	}
	return code + " "
}

// Format renders one Money the way pretty output shows it: "€38.20", "JP¥6,300".
func (m Money) Format() string {
	if m.Currency == "" {
		return ""
	}
	return Symbol(m.Currency) + groupDigits(m.Amount, zeroDecimal[m.Currency])
}

// Codes are the currencies the ECB publishes, for shell completion only. A code
// missing here still works: the rate table, not this list, decides.
var Codes = []string{
	"AUD", "BRL", "CAD", "CHF", "CNY", "CZK", "DKK", "EUR", "GBP", "HKD",
	"HUF", "IDR", "ILS", "INR", "ISK", "JPY", "KRW", "MXN", "MYR", "NOK",
	"NZD", "PHP", "PLN", "RON", "SEK", "SGD", "THB", "TRY", "USD", "ZAR",
}

// Validate normalizes a currency code the caller typed. It checks the shape
// only: whether the code exists is known from the rate table, not from a local
// list that would need a release to follow the ECB.
func Validate(code string) (string, error) {
	c := strings.ToUpper(strings.TrimSpace(code))
	if c == "" {
		return "", nil
	}
	if len(c) != 3 {
		return "", fmt.Errorf("%q is not a three-letter currency code like EUR", code)
	}
	for _, r := range c {
		if r < 'A' || r > 'Z' {
			return "", fmt.Errorf("%q is not a three-letter currency code like EUR", code)
		}
	}
	return c, nil
}

// Options is one lookup.
type Options struct {
	// StateDir holds the cache file.
	StateDir string
	// Currency is the target code, already normalized.
	Currency string
	// Client fetches the rates; nil uses a short-timeout default.
	Client *http.Client
	// URL overrides the endpoint, for tests and for a mirror.
	URL string
	// Now is the clock, for tests.
	Now func() time.Time
}

// Result is a resolved conversion plus the table it came from.
type Result struct {
	Conversion
	// Notice explains a stale cache on stderr; empty otherwise.
	Notice string
}

// Resolve returns the rate from Base into opts.Currency, from the cache when it
// is fresh, from the network when it is not, and from an expired cache only
// when the network fails.
func Resolve(ctx context.Context, opts Options) (Result, error) {
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	url := URL
	if opts.URL != "" {
		url = opts.URL
	}
	cachePath := filepath.Join(opts.StateDir, CacheFile)
	cached, cacheErr := readCache(cachePath)

	if strings.EqualFold(opts.Currency, Base) {
		// The base currency needs no rate and no network call, even with no
		// cache: CNY is what the prices already are.
		date := ""
		if cacheErr == nil {
			date = cached.Date
		}
		return Result{Conversion: Conversion{Currency: Base, Rate: 1, Date: date, Source: Cached}}, nil
	}

	if cacheErr == nil && now().Sub(cached.FetchedAt) < TTL {
		return resultFrom(cached, opts.Currency, Cached)
	}
	fetched, err := fetch(ctx, opts.Client, url, now())
	if err == nil {
		// A cache that cannot be written still serves this invocation; the
		// next one fetches again.
		_ = writeCache(cachePath, fetched)
		return resultFrom(fetched, opts.Currency, Fresh)
	}
	if cacheErr == nil {
		res, rerr := resultFrom(cached, opts.Currency, Stale)
		if rerr == nil {
			res.Notice = fmt.Sprintf("using cached exchange rates from %s (%s old), the fetch failed: %v",
				cached.Date, now().Sub(cached.FetchedAt).Round(time.Minute), err)
			return res, nil
		}
	}
	return Result{}, fmt.Errorf("could not fetch exchange rates and no cached rates are usable: %w", err)
}

// resultFrom picks one currency out of a table.
func resultFrom(t Table, code string, source Source) (Result, error) {
	if strings.EqualFold(code, Base) {
		return Result{Conversion: Conversion{Currency: Base, Rate: 1, Date: t.Date, Source: source}}, nil
	}
	rate, ok := t.Rates[code]
	if !ok || rate <= 0 {
		return Result{}, fmt.Errorf("the reference rates have no %s (they cover %s)", code, strings.Join(keys(t.Rates), ", "))
	}
	return Result{Conversion: Conversion{Currency: code, Rate: rate, Date: t.Date, Source: source}}, nil
}

// Convert turns one yuan amount into the conversion's currency, rounded for it.
func (c Conversion) Convert(amount float64) *Money {
	if c.Currency == "" || c.Currency == Base || amount == 0 {
		return nil
	}
	return &Money{Amount: Round(amount*c.Rate, c.Currency), Currency: c.Currency}
}

// Round rounds an amount to the currency's own precision: whole units for JPY
// and its peers, two decimals everywhere else.
func Round(amount float64, currency string) float64 {
	if zeroDecimal[strings.ToUpper(currency)] {
		return math.Round(amount)
	}
	// Integer cents, so 0.1+0.2 style drift never reaches the output.
	return float64(math.Round(amount*100)) / 100
}

// ratesResponse is Frankfurter's shape.
type ratesResponse struct {
	Amount float64            `json:"amount"`
	Base   string             `json:"base"`
	Date   string             `json:"date"`
	Rates  map[string]float64 `json:"rates"`
}

// fetch reads one table. A non-2xx answer or a body without rates is an error,
// never an empty table: an empty table would convert every price to zero.
func fetch(ctx context.Context, client *http.Client, url string, now time.Time) (Table, error) {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Table{}, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return Table{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Table{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Table{}, fmt.Errorf("the rate service answered HTTP %d", resp.StatusCode)
	}
	var raw ratesResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return Table{}, fmt.Errorf("the rate service answered something that is not rates: %w", err)
	}
	if len(raw.Rates) == 0 {
		return Table{}, errors.New("the rate service answered with no rates")
	}
	table := Table{Base: raw.Base, Date: raw.Date, Rates: raw.Rates, FetchedAt: now}
	if table.Base == "" {
		table.Base = Base
	}
	return table, nil
}

// readCache loads the cached table. A missing file is an error the caller
// treats as "no cache"; so is a file the CLI cannot read.
func readCache(path string) (Table, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Table{}, err
	}
	var t Table
	if err := json.Unmarshal(raw, &t); err != nil {
		return Table{}, err
	}
	if len(t.Rates) == 0 || t.FetchedAt.IsZero() {
		return Table{}, errors.New("the cached rates are empty")
	}
	return t, nil
}

func writeCache(path string, t Table) error {
	raw, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteAtomic(path, raw, 0o600)
}

// groupDigits renders an amount with thousands separators and the currency's
// precision: 6300 -> "6,300", 38.2 -> "38.20".
func groupDigits(amount float64, whole bool) string {
	decimals := 2
	if whole {
		decimals = 0
	}
	text := fmt.Sprintf("%.*f", decimals, amount)
	neg := strings.HasPrefix(text, "-")
	text = strings.TrimPrefix(text, "-")
	intPart, frac, _ := strings.Cut(text, ".")
	var b strings.Builder
	for i, r := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	out := b.String()
	if frac != "" {
		out += "." + frac
	}
	if neg {
		out = "-" + out
	}
	return out
}

func keys(m map[string]float64) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
