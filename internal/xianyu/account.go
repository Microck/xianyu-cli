package xianyu

import (
	"context"
)

// Me reads the logged-in account: its id from the session, and the profile
// header for that id. Goofish has no single "who am I" call, so the header
// doubles as the session check.
//
// The id is read once, from the session boundary (the id recorded at login, or
// the `unb` cookie), and reused: the cookie header is not fetched a second time
// just to look the id up again.
func (c *Client) Me(ctx context.Context) (*Seller, error) {
	if c.Account == nil {
		return nil, &Error{Kind: KindAuth, Reason: "session_missing", Msg: "this command needs a logged-in profile. Run `xianyu auth login`"}
	}
	cookie, err := c.Account.CookieHeader(ctx)
	if err != nil {
		return nil, err
	}
	unb := c.Account.UserID()
	if unb == "" {
		unb = CookieValue(cookie, "unb")
	}
	if unb == "" {
		return nil, &Error{Kind: KindAuth, Reason: "session_missing", Msg: "the session has no user id (`unb` cookie). Run `xianyu auth login` again"}
	}
	var raw headResponse
	payload := `{"userId":` + quote(unb) + `}`
	if err := c.call(ctx, request{endpoint: EPUserHead, data: payload}, &raw); err != nil {
		return nil, err
	}
	// The header is a public endpoint: its reply is proof of login only when it
	// names the session's own account. The public lookup fills a missing id in
	// from the request, so the check is made on the answer itself, before that
	// fallback can manufacture one.
	s := raw.parse()
	if s.ID != unb {
		return nil, &Error{Kind: KindAuth, Reason: "identity_unconfirmed", Endpoint: "POST " + EPUserHead.String(), Msg: "goofish answered the account check without the session's own id"}
	}
	if s.Nick == "" {
		s.Nick = CookieValue(cookie, "tracknick")
	}
	return s, nil
}

// GatewayCheck proves the transport end to end: it signs one guest-safe mtop
// call (the home feed) and reports whether the gateway accepted the signature.
// It needs a session for the token but no valid account, so `doctor` can tell
// "the gateway refuses this machine" apart from "the account is gone".
func (c *Client) GatewayCheck(ctx context.Context) error {
	return c.homeFeed(ctx)
}

// homeFeed is the guest-safe liveness call the bootstrap uses. It is also how
// a freshly imported cookie set rotates `_m_h5_tk` into a logged-in one.
func (c *Client) homeFeed(ctx context.Context) error {
	return c.call(ctx, request{endpoint: EPHomeFeed, data: "{}"}, nil)
}
