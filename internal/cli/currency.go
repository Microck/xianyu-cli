package cli

import (
	"context"
	"fmt"
	"net/http"
	"sync"

	"github.com/Microck/xianyu-cli/internal/output"
	"github.com/Microck/xianyu-cli/internal/rates"
	"github.com/Microck/xianyu-cli/internal/xianyu"
)

// ratesURL is the endpoint rates are fetched from. Tests and a mirror replace
// it; the default is Frankfurter, which serves the ECB's reference rates with
// no key and no account.
var (
	ratesURL  = rates.URL
	ratesHTTP *http.Client
	ratesMu   sync.Mutex
)

// UseRatesEndpoint swaps the rate endpoint and client for tests, returning a
// function that puts both back.
func UseRatesEndpoint(url string, client *http.Client) func() {
	ratesMu.Lock()
	prevURL, prevClient := ratesURL, ratesHTTP
	ratesURL, ratesHTTP = url, client
	ratesMu.Unlock()
	return func() {
		ratesMu.Lock()
		ratesURL, ratesHTTP = prevURL, prevClient
		ratesMu.Unlock()
	}
}

// converter turns yuan prices into the currency the user asked for. It resolves
// its rate once per invocation, so a command that prints no price (or leaves
// prices in yuan) never touches the network.
type converter struct {
	app     *App
	code    string
	res     rates.Result
	loaded  bool
	err     error
	noticed bool
}

// priceCurrency is the target currency for this invocation: --currency first,
// then the config's currency. Empty means "leave prices in yuan".
func (a *App) priceCurrency() (string, error) {
	raw := a.flagCurrency
	if raw == "" {
		raw = a.Cfg.Currency
	}
	code, err := rates.Validate(raw)
	if err != nil {
		return "", output.Usagef("--currency: %v", err)
	}
	if code == "CNY" {
		return "", nil
	}
	return code, nil
}

// conversions is this invocation's converter, built on first use.
func (a *App) conversions() *converter {
	if a.conv != nil {
		return a.conv
	}
	a.conv = &converter{app: a, code: a.priceCode}
	return a.conv
}

// load resolves the rate once. Its failure is remembered and reported by every
// caller, so a dead network is an error and never a silently unconverted price.
func (c *converter) load(ctx context.Context) error {
	if c.code == "" {
		return nil
	}
	if c.loaded {
		return c.err
	}
	c.loaded = true
	ratesMu.Lock()
	url, client := ratesURL, ratesHTTP
	ratesMu.Unlock()
	c.res, c.err = rates.Resolve(ctx, rates.Options{StateDir: c.app.Paths.StateDir, Currency: c.code, URL: url, Client: client})
	if c.err == nil && c.res.Notice != "" && !c.noticed {
		c.noticed = true
		fmt.Fprintf(c.app.Stderr, "xianyu: %s\n", c.res.Notice)
	}
	return c.err
}

// Convert returns the price in the target currency, or nil when prices stay in
// yuan, the amount is zero (a negotiable listing) or no rate was resolved.
func (c *converter) Convert(amount float64) *xianyu.Converted {
	if c == nil || c.code == "" || amount == 0 || c.err != nil {
		return nil
	}
	m := c.res.Convert(amount)
	if m == nil {
		return nil
	}
	return &xianyu.Converted{Amount: m.Amount, Currency: m.Currency}
}

// Rate is the response-level conversion block, nil when prices stay in yuan. It
// resolves the rate, so a command that prints prices calls it before printing
// and fails when no rate is available.
func (a *App) rate(ctx context.Context) (*xianyu.Rate, error) {
	c := a.conversions()
	if c.code == "" {
		return nil, nil
	}
	if err := c.load(ctx); err != nil {
		return nil, &xianyu.Error{Kind: xianyu.KindNetwork, Msg: "prices could not be converted: " + err.Error()}
	}
	return &xianyu.Rate{
		Currency: c.res.Currency,
		Rate:     c.res.Rate,
		Date:     c.res.Date,
		Source:   string(c.res.Source),
	}, nil
}

// convertItems stamps the converted price onto every row of a page.
func (a *App) convertItems(ctx context.Context, items []xianyu.Item) error {
	c := a.conversions()
	if c.code == "" {
		return nil
	}
	if err := c.load(ctx); err != nil {
		return &xianyu.Error{Kind: xianyu.KindNetwork, Msg: "prices could not be converted: " + err.Error()}
	}
	for i := range items {
		items[i].PriceConverted = c.Convert(items[i].Price)
		items[i].OriginalPriceConverted = c.Convert(items[i].OriginalPrice)
	}
	return nil
}

// convertItem is convertItems for a single listing.
func (a *App) convertItem(ctx context.Context, it *xianyu.Item) error {
	c := a.conversions()
	if c.code == "" {
		return nil
	}
	if err := c.load(ctx); err != nil {
		return &xianyu.Error{Kind: xianyu.KindNetwork, Msg: "prices could not be converted: " + err.Error()}
	}
	it.PriceConverted = c.Convert(it.Price)
	it.OriginalPriceConverted = c.Convert(it.OriginalPrice)
	return nil
}
