package xianyu

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Origins are the hosts a session's cookies may reach. The mtop gateway is
// where the calls go; the site origin is the Referer and Origin the web app
// sends, and passport is where a QR login lands.
var Origins = []string{"https://www.goofish.com", "https://h5api.m.goofish.com", "https://passport.goofish.com"}

// UserAgent is the browser identity every request presents. A CLI version
// string or a default Go agent is flagged on its own, so the whole identity is
// one desktop Chrome, and the client hints that go with it are in the request
// headers.
const UserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36"

// Gate is the policy every request to a Goofish host passes through right
// before it goes on the wire (internal/throttle implements it).
type Gate interface {
	// Wait returns once the next request may be sent, or the reason it must
	// not be (an active cooldown, an exhausted budget, ctx).
	Wait(ctx context.Context) error
	// Block records that the anti-bot layer blocked a request and returns how
	// long every process must now stay away. retryAfter is the server's hint,
	// zero when it gave none.
	Block(cause string, retryAfter time.Duration) (time.Duration, error)
	// Check reports the running cooldown without reserving a slot or spending
	// budget, for a caller that must refuse before an engine call that can
	// renew (the engine renews during Headers, not during Send).
	Check() error
}

// redactor hides cookie tokens from --debug output and error bodies. Cookie
// values shorter than 16 bytes are flags and ids ("1", "zh_CN"), not secrets;
// redacting those would mangle every message that happens to contain them.
type redactor struct {
	mu      sync.Mutex
	secrets []string
}

// Redact registers a secret that must never appear in debug output or error bodies.
func (c *Client) Redact(secret string) {
	if secret == "" {
		return
	}
	if c.redactor == nil {
		c.redactor = &redactor{}
	}
	c.redactor.mu.Lock()
	c.redactor.secrets = append(c.redactor.secrets, secret)
	c.redactor.mu.Unlock()
}

// RedactCookie registers a cookie value for redaction when it is long enough
// to be a credential.
func (c *Client) RedactCookie(value string) {
	if len(value) >= 16 {
		c.Redact(value)
	}
}

func (c *Client) redact(s string) string {
	if c.redactor == nil {
		return s
	}
	c.redactor.mu.Lock()
	defer c.redactor.mu.Unlock()
	for _, secret := range c.redactor.secrets {
		s = strings.ReplaceAll(s, secret, "[REDACTED]")
	}
	return s
}

// Host is the host the cooldown and pacing are shared under.
func (c *Client) Host() string {
	if u, err := url.Parse(c.Base); err == nil && u.Host != "" {
		return u.Host
	}
	return c.Base
}
