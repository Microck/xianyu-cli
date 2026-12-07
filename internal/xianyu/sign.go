package xianyu

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// AppKey is Goofish's fixed web app key. Every mtop call carries it and the
// signature is computed with it.
const AppKey = "34839810"

// Sign is the whole mtop signing algorithm:
//
//	md5(token + "&" + t + "&" + appKey + "&" + data)
//
// token is the `_m_h5_tk` cookie value up to the first underscore, t is the
// millisecond epoch the request carries, and data is the exact JSON string
// sent in the `data` form field. The server checks the signature byte for
// byte, so data must not be re-encoded between signing and sending.
func Sign(t, token, data string) string {
	sum := md5.Sum([]byte(token + "&" + t + "&" + AppKey + "&" + data))
	return hex.EncodeToString(sum[:])
}

// TokenFromCookieHeader pulls the signing token out of a Cookie header: the
// `_m_h5_tk` value up to its first underscore. Empty when the header has none.
func TokenFromCookieHeader(header string) string {
	for _, part := range strings.Split(header, ";") {
		name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.TrimSpace(name) == "_m_h5_tk" {
			token, _, _ := strings.Cut(strings.TrimSpace(value), "_")
			return token
		}
	}
	return ""
}

// CookieValue reads one cookie's value out of a Cookie header.
func CookieValue(header, name string) string {
	for _, part := range strings.Split(header, ";") {
		n, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.TrimSpace(n) == name {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// nowMillis is the request timestamp in milliseconds. Seconds multiplied by
// 1000 zeroes the last three digits, which some servers reject as a replay
// guard; the live milliseconds keep every request distinct.
func nowMillis() string { return strconv.FormatInt(time.Now().UnixMilli(), 10) }

// Endpoint names one mtop method and its version, for the URL path.
type Endpoint struct {
	API     string
	Version string
	// SPM is the analytics slot the web page sends for this call.
	SPM string
}

// String renders the endpoint the way errors and --debug show it.
func (e Endpoint) String() string { return fmt.Sprintf("%s/%s", e.API, e.Version) }

// The endpoints the CLI calls, from the research catalogue.
var (
	EPHomeFeed   = Endpoint{API: "mtop.taobao.idlehome.home.webpc.feed", Version: "1.0", SPM: "a21ybx.home.0.0"}
	EPSearch     = Endpoint{API: "mtop.taobao.idlemtopsearch.pc.search", Version: "1.0", SPM: "a21ybx.search.0.0"}
	EPItemDetail = Endpoint{API: "mtop.taobao.idle.pc.detail", Version: "1.0", SPM: "a21ybx.item.0.0"}
	EPUserHead   = Endpoint{API: "mtop.idle.web.user.page.head", Version: "1.0", SPM: "a21ybx.user.0.0"}
	EPUserNav    = Endpoint{API: "mtop.idle.web.user.page.nav", Version: "1.0", SPM: "a21ybx.user.0.0"}
	EPMyItems    = Endpoint{API: "mtop.idle.web.xyh.item.list", Version: "1.0", SPM: "a21ybx.item.0.0"}
	EPFavorites  = Endpoint{API: "mtop.taobao.idle.web.favor.item.list", Version: "1.0", SPM: "a21ybx.item.0.0"}
	EPLoginUser  = Endpoint{API: "mtop.taobao.idlemessage.pc.loginuser.get", Version: "1.0", SPM: "a21ybx.im.0.0"}
)
