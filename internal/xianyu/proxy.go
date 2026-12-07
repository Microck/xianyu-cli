package xianyu

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// ParseProxy validates a proxy URL: http, https, socks5 or socks5h with a
// host and, optionally, credentials. A value without a scheme is read as
// http, so "127.0.0.1:8080" works the way people type it.
func ParseProxy(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("empty proxy")
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, errors.New("proxy must be http, https, socks5 or socks5h")
	}
	if u.Host == "" {
		return nil, errors.New("proxy has no host")
	}
	return u, nil
}

// ProxyLabel is the proxy without credentials, for showing in output and
// errors: a config.toml is world-readable and a log line is not a vault.
func ProxyLabel(u *url.URL) string {
	if u == nil {
		return ""
	}
	clean := *u
	clean.User = nil
	return clean.String()
}

// Proxy is the one proxy configuration an invocation resolved: the URL every
// Goofish request must leave through, its credential-free label, and why the
// configured value is unusable. A zero Proxy means a direct connection.
type Proxy struct {
	URL   *url.URL
	Label string
	Err   error
}

// ResolveProxy picks the proxy: XIANYU_PROXY (source "XIANYU_PROXY"), else
// config's proxy (source "config proxy"). There is no fallback to a direct
// connection: a value that does not parse yields an Err, and nothing is sent
// to goofish until it is fixed.
func ResolveProxy(env, config string) Proxy {
	raw, src := env, "XIANYU_PROXY"
	if raw == "" {
		raw, src = config, "config proxy"
	}
	if raw == "" {
		return Proxy{}
	}
	u, err := ParseProxy(raw)
	if err != nil {
		return Proxy{Err: Usage("%s: %v. Nothing is sent to goofish until it is fixed", src, err)}
	}
	return Proxy{URL: u, Label: ProxyLabel(u)}
}

// Transport is the proxy's HTTP transport, for the one client in the CLI that
// dials out itself (the QR login's Passport). It returns a nil http.RoundTripper
// for a direct connection, so the caller's client keeps its default transport:
// a typed nil *http.Transport in the interface is not nil to net/http.
func (p Proxy) Transport() http.RoundTripper {
	if p.URL == nil {
		return nil
	}
	return &http.Transport{Proxy: http.ProxyURL(p.URL)}
}

// Redact registers the proxy's password so it never reaches --debug output or
// an error body.
func (p Proxy) Redact(c *Client) {
	if p.URL == nil || p.URL.User == nil {
		return
	}
	if pass, ok := p.URL.User.Password(); ok {
		c.Redact(pass)
	}
}
