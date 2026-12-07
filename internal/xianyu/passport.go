package xianyu

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"

	"github.com/Microck/galleton/cookiefile"
)

// Passport is Goofish's login service. QR login goes through it over plain
// HTTP: no browser, no captcha, because the phone app authorises the desktop.
const PassportBase = "https://passport.goofish.com"

// QR statuses the poll reports. The live API spells the middle one SCANED,
// with one N; the typings agree, and a real scan prints exactly that.
const (
	QRNew       = "NEW"
	QRScanned   = "SCANED"
	QRConfirmed = "CONFIRMED"
	QRExpired   = "EXPIRED"
	QRCanceled  = "CANCELED"
)

// Passport is the QR login flow against passport.goofish.com. It keeps its
// own cookie jar: the login cookies must never travel through the account's
// stored session, which the engine owns.
type Passport struct {
	// Base is the passport origin (https://passport.goofish.com); tests point
	// it at a fake server.
	Base string
	// GatewayBase is the mtop origin RotateToken calls; tests point it at a
	// fake server, so the login tests never touch goofish.
	GatewayBase string
	// HTTP carries the login's cookie jar. net/http only stores Set-Cookie on
	// a client whose Jar is set, and this flow is nothing but Set-Cookie: the
	// CSRF token, cookie2, cna from the page and unb/cookie2 from the
	// exchange. A Passport built without the jar attached is a login that
	// can never collect its session, so the jar lives on the client and
	// nowhere else. Transport is set from Proxy when one is configured.
	HTTP *http.Client
	// Proxy routes every login request; a zero Proxy follows Go's default
	// environment the way net/http does.
	Proxy Proxy
	// Gate is the shared cooldown and pacing, checked before every login
	// request so a block pauses the one flow that dials out itself.
	Gate Gate
	// Notice receives progress lines the CLI prints while polling.
	Notice func(string)
	// PollEvery is the gap between polls; three seconds is what the web page
	// uses and what keeps the flow from looking automated.
	PollEvery time.Duration
	// DeviceID is the `cna` cookie, sent as deviceId.
	DeviceID string
	// Debug, when non-nil, receives one line per login request and response,
	// naming every cookie the jar gained. Names only: a cookie value is a
	// credential and never reaches a log line.
	Debug io.Writer

	csrf    string
	cookie2 string
}

// NewPassport builds a passport client with its own cookie jar. The jar is
// the HTTP client's, not a parallel field: a Set-Cookie on any of the flow's
// five calls (page, generate, poll, exchange, rotate) lands in it. proxy, when
// configured, becomes the client's transport, so the login leaves through the
// same route as every other goofish request and never falls back to direct.
func NewPassport(proxy Proxy) (*Passport, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 20 * time.Second, Jar: jar, Transport: proxy.Transport()}
	return &Passport{
		Base:        PassportBase,
		GatewayBase: DefaultBase,
		HTTP:        client,
		Proxy:       proxy,
		PollEvery:   3 * time.Second,
	}, nil
}

func (p *Passport) notice(format string, args ...any) {
	if p.Notice != nil {
		p.Notice(fmt.Sprintf(format, args...))
	}
}

// headers are the browser identity passport expects: the QR page is loaded in
// an iframe of the site, so the fetch headers say so.
func (p *Passport) headers(h http.Header, mode string) {
	h.Set("User-Agent", UserAgent)
	h.Set("Accept", "application/json, text/plain, */*")
	h.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	h.Set("sec-ch-ua", `"Chromium";v="140", "Not=A?Brand";v="24", "Google Chrome";v="140"`)
	h.Set("sec-ch-ua-mobile", "?0")
	h.Set("sec-ch-ua-platform", `"Windows"`)
	switch mode {
	case "page":
		h.Set("Referer", Origins[0]+"/")
		h.Set("sec-fetch-dest", "iframe")
		h.Set("sec-fetch-mode", "navigate")
		h.Set("sec-fetch-site", "same-site")
	case "generate":
		h.Set("Referer", p.Base+"/mini_login.htm")
		h.Set("sec-fetch-dest", "empty")
		h.Set("sec-fetch-mode", "cors")
		h.Set("sec-fetch-site", "same-origin")
	default:
		h.Set("Origin", p.Base)
		h.Set("Referer", p.Base+"/mini_login.htm")
		h.Set("sec-fetch-dest", "empty")
		h.Set("sec-fetch-mode", "cors")
		h.Set("sec-fetch-site", "same-origin")
	}
}

func (p *Passport) do(ctx context.Context, method, endpoint, rawURL string, form url.Values, mode string) ([]byte, error) {
	// The endpoint name, never the URL: passport's query strings carry the
	// CSRF token, the exchange token and the login cookies, and an error body
	// or an issue link is not a vault.
	named := "passport.goofish.com" + endpoint
	if p.Gate != nil {
		if err := p.Gate.Wait(ctx); err != nil {
			return nil, err
		}
	}
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, &Error{Kind: KindGeneric, Endpoint: named, Msg: "could not build the login request"}
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	p.headers(req.Header, mode)
	before := p.cookieNames()
	// Names only, never values: this is the line that proves the jar is
	// attached to the client and feeding the next call.
	p.debugf("> %s %s (sending cookies: %s)", method, mode, cookieNamesOf(req.URL, p.HTTP.Jar))
	resp, err := p.HTTP.Do(req)
	if err != nil {
		return nil, &Error{Kind: KindNetwork, Endpoint: named, Retryable: true, Msg: "could not reach passport.goofish.com: " + err.Error()}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
	if err != nil {
		return nil, &Error{Kind: KindNetwork, Endpoint: named, Retryable: true, Msg: "could not read passport.goofish.com's answer: " + err.Error()}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &Error{Kind: KindNetwork, Status: resp.StatusCode, Endpoint: named, Msg: fmt.Sprintf("passport.goofish.com answered HTTP %d during login", resp.StatusCode)}
	}
	p.debugf("< %d %s (%d bytes)", resp.StatusCode, mode, len(raw))
	if gained := diffCookieNames(before, p.cookieNames()); len(gained) > 0 {
		p.debugf("< jar gained: %s", strings.Join(gained, ", "))
	}
	return raw, nil
}

// cookieNamesOf names the cookies the jar would attach to u, comma separated.
func cookieNamesOf(u *url.URL, jar http.CookieJar) string {
	if jar == nil || u == nil {
		return "none"
	}
	names := make([]string, 0, 8)
	for _, c := range jar.Cookies(u) {
		names = append(names, c.Name)
	}
	if len(names) == 0 {
		return "none"
	}
	sortStrings(names)
	return strings.Join(names, ",")
}

// cookieNames is every cookie name the jar holds, sorted.
func (p *Passport) cookieNames() []string {
	u, err := url.Parse(p.Base)
	if err != nil {
		return nil
	}
	names := make([]string, 0, 8)
	for _, c := range p.HTTP.Jar.Cookies(u) {
		names = append(names, c.Name)
	}
	sortStrings(names)
	return names
}

// diffCookieNames returns the names in after that were not in before.
func diffCookieNames(before, after []string) []string {
	seen := make(map[string]bool, len(before))
	for _, name := range before {
		seen[name] = true
	}
	var gained []string
	for _, name := range after {
		if !seen[name] {
			gained = append(gained, name)
		}
	}
	return gained
}

func (p *Passport) debugf(format string, args ...any) {
	if p.Debug != nil {
		fmt.Fprintf(p.Debug, format+"\n", args...)
	}
}

// cookie reads one cookie from the client's jar for the passport origin.
func (p *Passport) cookie(name string) string {
	u, err := url.Parse(p.Base)
	if err != nil {
		return ""
	}
	for _, c := range p.HTTP.Jar.Cookies(u) {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

// Start loads the passport page (which issues XSRF-TOKEN, cookie2 and cna)
// and generates a QR code. The returned QR holds the URL encoded into the
// image and the poll handle.
func (p *Passport) Start(ctx context.Context) (QR, error) {
	page := url.Values{
		"lang":           {"zh_cn"},
		"appName":        {"xianyu"},
		"appEntrance":    {"web"},
		"styleType":      {"vertical"},
		"bizParams":      {""},
		"notLoadSsoView": {"false"},
		"notKeepLogin":   {"false"},
		"isMobile":       {"false"},
		"qrCodeFirst":    {"false"},
		"stie":           {"77"},
		"rnd":            {"0.6842814084442211"},
	}
	if _, err := p.do(ctx, http.MethodGet, "/mini_login.htm", p.Base+"/mini_login.htm?"+page.Encode(), nil, "page"); err != nil {
		return QR{}, err
	}
	p.csrf = p.cookie("XSRF-TOKEN")
	p.cookie2 = p.cookie("cookie2")
	if p.DeviceID == "" {
		p.DeviceID = p.cookie("cna")
	}
	if p.DeviceID == "" {
		// deviceId is the cna cookie; without one the poll is rejected.
		p.DeviceID = randomHex(16)
		if u, err := url.Parse(p.Base); err == nil {
			p.HTTP.Jar.SetCookies(u, []*http.Cookie{{Name: "cna", Value: p.DeviceID, Path: "/"}})
		}
	}
	q := url.Values{
		"appName":     {"xianyu"},
		"fromSite":    {"77"},
		"appEntrance": {"web"},
		"_csrf_token": {p.csrf},
		"umidToken":   {""},
		"hsiz":        {p.cookie2},
		"bizParams":   {"taobaoBizLoginFrom=web&renderRefer=" + strings.ReplaceAll(url.QueryEscape(Origins[0]+"/"), "%2F", "/")},
		"mainPage":    {"false"},
		"isMobile":    {"false"},
		"lang":        {"zh_CN"},
		"returnUrl":   {""},
		"umidTag":     {"SERVER"},
	}
	raw, err := p.do(ctx, http.MethodGet, "/newlogin/qrcode/generate.do", p.Base+"/newlogin/qrcode/generate.do?"+q.Encode(), nil, "generate")
	if err != nil {
		return QR{}, err
	}
	var out struct {
		Content struct {
			Success bool `json:"success"`
			Data    struct {
				ResultCode  int             `json:"resultCode"`
				T           json.RawMessage `json:"t"`
				CK          json.RawMessage `json:"ck"`
				CodeContent string          `json:"codeContent"`
			} `json:"data"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return QR{}, &Error{Kind: KindAPIChanged, Endpoint: "generated a qr code", Body: responseKeys(raw), Msg: "passport.goofish.com returned a qr answer the cli does not understand"}
	}
	d := out.Content.Data
	if d.CodeContent == "" || len(d.T) == 0 || len(d.CK) == 0 {
		return QR{}, &Error{Kind: KindAPIChanged, Endpoint: "generated a qr code", Body: responseKeys(raw), Msg: "passport.goofish.com returned no qr code"}
	}
	return QR{Content: d.CodeContent, T: stringFromJSON(d.T), CK: stringFromJSON(d.CK)}, nil
}

// QR is one generated code and its poll handle.
type QR struct {
	// Content is the URL the phone app reads out of the image.
	Content string
	T       string
	CK      string
}

// PollAnswer is one poll's result. DataKeys names the keys of content.data
// (names only, never values) so a confirmed login that arrives without a token
// can be diagnosed from the error instead of from a fresh live scan.
type PollAnswer struct {
	Status   string
	Token    string
	DataKeys []string
}

// Poll asks once. On CONFIRMED it returns the login token when passport hands
// one out. A CONFIRMED answer without a token is not an error here: the server
// sometimes completes the login through Set-Cookie on the poll itself, so
// Wait() checks the jar instead of insisting on a token.
func (p *Passport) Poll(ctx context.Context, qr QR) (PollAnswer, error) {
	form := p.pollForm(qr)
	raw, err := p.do(ctx, http.MethodPost, "/newlogin/qrcode/query.do", p.Base+"/newlogin/qrcode/query.do?appName=xianyu&fromSite=77", form, "poll")
	if err != nil {
		return PollAnswer{}, err
	}
	var out struct {
		Content struct {
			Success bool `json:"success"`
			Data    struct {
				QRCodeStatus string `json:"qrCodeStatus"`
				Token        string `json:"token"`
				LgToken      string `json:"lgToken"`
			} `json:"data"`
		} `json:"content"`
	}
	// A second pass keeps data as raw JSON: the typed fields above only cover
	// the keys the flow expects, and an unexpected shape is what needs naming.
	var envelope struct {
		Content struct {
			Data json.RawMessage `json:"data"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return PollAnswer{}, &Error{Kind: KindAPIChanged, Endpoint: "polled the qr code", Body: responseKeys(raw), Msg: "passport.goofish.com returned a poll answer the cli does not understand"}
	}
	_ = json.Unmarshal(raw, &envelope)
	status := out.Content.Data.QRCodeStatus
	switch status {
	case QRCanceled:
		status = QRExpired
	}
	answer := PollAnswer{Status: status, DataKeys: jsonKeys(envelope.Content.Data)}
	if status != QRNew {
		p.debugf("< poll status %s (content.data keys: %s)", status, strings.Join(answer.DataKeys, ", "))
	}
	if status == QRConfirmed {
		answer.Token = firstNonEmpty(out.Content.Data.Token, out.Content.Data.LgToken)
	}
	return answer, nil
}

func (p *Passport) pollForm(qr QR) url.Values {
	return url.Values{
		"appName":         {"xianyu"},
		"fromSite":        {"77"},
		"appEntrance":     {"web"},
		"_csrf_token":     {p.csrf},
		"umidToken":       {""},
		"hsiz":            {p.cookie2},
		"bizParams":       {"taobaoBizLoginFrom=web&renderRefer=" + strings.ReplaceAll(url.QueryEscape(Origins[0]+"/"), "%2F", "/")},
		"mainPage":        {"false"},
		"isMobile":        {"false"},
		"lang":            {"zh_CN"},
		"returnUrl":       {""},
		"umidTag":         {"SERVER"},
		"navlanguage":     {"en"},
		"navUserAgent":    {UserAgent},
		"navPlatform":     {"Win32"},
		"isIframe":        {"true"},
		"documentReferer": {Origins[0] + "/"},
		"defaultView":     {"sms"},
		"deviceId":        {p.DeviceID},
		"t":               {qr.T},
		"ck":              {qr.CK},
	}
}

// Complete exchanges the login token for the real session cookies.
func (p *Passport) Complete(ctx context.Context, token string) error {
	q := url.Values{
		"token":    {token},
		"subFlow":  {"DIALOG_CHECK_LOGIN_RPC"},
		"nextCode": {"0018"},
		"bizScene": {"qrcode"},
		"confirm":  {"true"},
	}
	form := url.Values{"deviceId": {p.DeviceID}}
	if _, err := p.do(ctx, http.MethodPost, "/login_token/login.do", p.Base+"/login_token/login.do?"+q.Encode(), form, "poll"); err != nil {
		return err
	}
	return nil
}

// cookies collects the session cookies the jar holds for the goofish hosts, as
// an import candidate scoped to the goofish origin. It returns an error when
// unb is missing, which is the only reliable sign that the login did not land.
func (p *Passport) cookies() ([]cookiefile.Cookie, error) {
	seen := map[string]bool{}
	var out []cookiefile.Cookie
	hosts := []string{p.Base, p.GatewayBase, "https://www.goofish.com", "https://goofish.com", "https://www.taobao.com"}
	for _, host := range hosts {
		u, err := url.Parse(host)
		if err != nil {
			continue
		}
		for _, c := range p.HTTP.Jar.Cookies(u) {
			if seen[c.Name] || c.Value == "" {
				continue
			}
			seen[c.Name] = true
			out = append(out, cookiefile.Cookie{Name: c.Name, Value: c.Value, Path: "/", Secure: true})
		}
	}
	if !seen["unb"] {
		return nil, &Error{Kind: KindAuth, Msg: "the login did not produce a session (`unb` cookie missing). Scan the code with the Xianyu app and try again"}
	}
	return out, nil
}

// RotateToken runs one mtop call with the login's cookies so the gateway
// issues a logged-in `_m_h5_tk` and the rest of the session cookies drop.
// The call is expected to fail without a signature; only the Set-Cookie
// matters.
func (p *Passport) RotateToken(ctx context.Context) {
	params := url.Values{
		"jsv":           {"2.7.2"},
		"appKey":        {AppKey},
		"t":             {nowMillis()},
		"sign":          {""},
		"v":             {"1.0"},
		"type":          {"originaljson"},
		"dataType":      {"json"},
		"timeout":       {"20000"},
		"api":           {EPUserNav.API},
		"sessionOption": {"AutoLoginOnly"},
		"spm_cnt":       {EPUserNav.SPM},
	}
	u := p.GatewayBase + "/h5/" + EPUserNav.API + "/1.0/?" + params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader("data=%7B%7D"))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", Origins[0])
	req.Header.Set("Referer", Origins[0]+"/")
	req.Header.Set("User-Agent", UserAgent)
	resp, err := p.HTTP.Do(req)
	if err != nil {
		return
	}
	resp.Body.Close()
}

// Login runs the whole QR flow under one deadline: load the page, generate a
// code, hand it to Show, poll until a terminal status, exchange the token, and
// return the cookie import candidate. Show is called for the first code and for
// the one replacement a second expiry allows, so a replacement is always drawn.
//
// A CONFIRMED answer completes the login two ways. Usually passport hands out a
// token that Complete() exchanges for the session cookies. Sometimes it sets
// those cookies straight on the poll's Set-Cookie, with no token at all; the
// jar is then already logged in, and exchanging nothing would fail. The token
// is empty in that case and the exchange is skipped.
//
// The deadline is checked before every poll and before a regeneration, so a
// timed-out login never sends another request.
func (p *Passport) Login(ctx context.Context, timeout time.Duration, show func(QR) error) ([]cookiefile.Cookie, error) {
	deadline := time.Now().Add(timeout)
	qr, err := p.Start(ctx)
	if err != nil {
		return nil, err
	}
	if err := show(qr); err != nil {
		return nil, err
	}
	regenerated := false
	var token string
	for {
		if !time.Now().Before(deadline) {
			return nil, &Error{Kind: KindAuth, Msg: "timed out waiting for the qr code to be scanned. Run `xianyu auth login` again"}
		}
		answer, err := p.Poll(ctx, qr)
		if err != nil {
			return nil, err
		}
		switch answer.Status {
		case QRNew:
			p.notice("waiting for the code to be scanned")
		case QRScanned:
			p.notice("scanned; confirm the login on the phone")
		case QRConfirmed:
			if answer.Token == "" && !p.HasSession() {
				return nil, &Error{Kind: KindAPIChanged, Endpoint: "polled the qr code", Msg: "the login was confirmed but passport returned no token and set no session cookie. content.data keys: " + strings.Join(answer.DataKeys, ", ")}
			}
			token = answer.Token
		case QRExpired:
			if regenerated {
				return nil, &Error{Kind: KindAuth, Msg: "the qr code expired twice; run `xianyu auth login` again"}
			}
			if !time.Now().Before(deadline) {
				return nil, &Error{Kind: KindAuth, Msg: "the qr code expired after the login timed out. Run `xianyu auth login` again"}
			}
			regenerated = true
			p.notice("the code expired; generating a new one")
			if qr, err = p.Start(ctx); err != nil {
				return nil, err
			}
			if err := show(qr); err != nil {
				return nil, err
			}
			continue
		default:
			p.notice("qr status %s", answer.Status)
		}
		if answer.Status == QRConfirmed {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(p.PollEvery):
		}
	}
	if token != "" {
		if err := p.Complete(ctx, token); err != nil {
			return nil, err
		}
	}
	// One mtop call rotates `_m_h5_tk` into a logged-in one and drops the rest
	// of the session cookies.
	p.RotateToken(ctx)
	return p.cookies()
}

// HasSession reports whether the jar already holds `unb`, which the server
// can set purely through Set-Cookie on the poll. Checking it after every poll
// catches a login the explicit exchange would otherwise miss.
func (p *Passport) HasSession() bool { return p.cookie("unb") != "" }

// responseKeys names the shape of a passport answer for a diagnostic: the
// content's keys and, one level down, its data's keys. Names only. A raw
// excerpt would carry the login token and the session cookies into an error
// message and from there into an issue link, which is not a vault.
func responseKeys(raw []byte) string {
	var doc struct {
		Content map[string]json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return "no content object"
	}
	content := sortedKeys(doc.Content)
	var data map[string]json.RawMessage
	if rawData := doc.Content["data"]; len(rawData) > 0 {
		_ = json.Unmarshal(rawData, &data)
	}
	out := "content keys: " + strings.Join(content, ", ")
	if len(data) > 0 {
		out += "; content.data keys: " + strings.Join(sortedKeys(data), ", ")
	}
	return out
}
