package xianyu

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

// countingGate implements Gate and records every Wait, so a test can assert
// how many pacing slots and budget units a retry consumed.
type countingGate struct {
	waits  int
	blocks []string
	// refuse, when set, is what every Wait returns before it counts.
	refuse error
}

func (g *countingGate) Wait(context.Context) error {
	if g.refuse != nil {
		return g.refuse
	}
	g.waits++
	return nil
}

func (g *countingGate) Check() error { return nil }

func (g *countingGate) Block(cause string, _ time.Duration) (time.Duration, error) {
	g.blocks = append(g.blocks, cause)
	return time.Hour, nil
}

// TestCallTokenRetryConsumesOneSlotPerRequest pins finding 11: a token-error
// retry used to wait three times for two wire requests, because attempt()
// gated the send and call() gated again around the retry.
func TestCallTokenRetryConsumesOneSlotPerRequest(t *testing.T) {
	calls := 0
	c := New()
	acct := &fakeAccount{cookie: "_m_h5_tk=old_1"}
	acct.served = func(url string, header http.Header, body []byte) (int, http.Header, []byte) {
		calls++
		if calls == 1 {
			acct.setCookie("_m_h5_tk=new_2")
			return http.StatusOK, nil, []byte(`{"ret":["FAIL_SYS_TOKEN_EXOIRED::令牌过期"]}`)
		}
		return http.StatusOK, nil, []byte(`{"ret":["SUCCESS::调用成功"],"data":{}}`)
	}
	c.Account = acct
	gate := &countingGate{}
	c.Gate = gate
	if err := c.call(context.Background(), request{endpoint: EPHomeFeed, data: "{}"}, nil); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
	if gate.waits != calls {
		t.Errorf("gate waits = %d for %d requests: every request must cost exactly one slot", gate.waits, calls)
	}
}

// TestHTMLWithoutRiskMarkerIsANetworkError pins finding 12: any HTML page used
// to be a block, so a proxy error page or a captive portal started a
// three-hour cooldown and exited 5. Only a real risk-control marker is a block.
func TestHTMLWithoutRiskMarkerIsANetworkError(t *testing.T) {
	cases := map[string]struct {
		status int
		body   string
		kind   Kind
	}{
		"proxy error page": {
			status: http.StatusBadGateway,
			body:   `<!doctype html><html><head><title>502 Bad Gateway</title></head><body>nginx</body></html>`,
			kind:   KindNetwork,
		},
		"captive portal": {
			status: http.StatusOK,
			body:   `<!DOCTYPE html><html><body><h1>Hotel WiFi</h1><form action="/login"></form></body></html>`,
			kind:   KindNetwork,
		},
		"html 404": {
			status: http.StatusNotFound,
			body:   `<html><body>not found</body></html>`,
			// A 404 is answered by statusError before the body is read: goofish
			// really does have nothing at that endpoint.
			kind: KindNotFound,
		},
		"baxia wall": {
			status: http.StatusOK,
			body:   `<!doctype html><html><script src="https://g.alicdn.com/baxia/x5sec.js"></script></html>`,
			kind:   KindBlocked,
		},
		"punish wall": {
			status: http.StatusOK,
			body:   `<html><body>亲，请稍后再试 punish</body></html>`,
			kind:   KindBlocked,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := New()
			acct := &fakeAccount{cookie: "_m_h5_tk=t_1"}
			acct.served = func(string, http.Header, []byte) (int, http.Header, []byte) {
				return tc.status, nil, []byte(tc.body)
			}
			c.Account = acct
			gate := &countingGate{}
			c.Gate = gate
			err := c.call(context.Background(), request{endpoint: EPSearch, data: "{}"}, nil)
			var xe *Error
			if !errors.As(err, &xe) {
				t.Fatalf("err = %v, want *Error", err)
			}
			if xe.Kind != tc.kind {
				t.Errorf("kind = %v (%s), want %v", xe.Kind, xe.Msg, tc.kind)
			}
			blocked := len(gate.blocks) > 0
			if blocked != (tc.kind == KindBlocked) {
				t.Errorf("cooldown recorded = %v for kind %v", blocked, xe.Kind)
			}
			// A transport page must never start a cooldown.
			if tc.kind != KindBlocked && xe.Status != tc.status {
				t.Errorf("status = %d, want %d", xe.Status, tc.status)
			}
		})
	}
}

// TestStatusBlockClassification pins the status half of isBlock: 429 and 418
// are the risk layer, 403 is a session problem handled by statusError.
func TestStatusBlockClassification(t *testing.T) {
	cases := map[int]bool{
		http.StatusTooManyRequests: true,
		http.StatusTeapot:          true,
		http.StatusForbidden:       false,
		http.StatusNotFound:        false,
		http.StatusOK:              false,
	}
	for status, want := range cases {
		if got := isBlock(response{status: status, raw: []byte(`{"ret":["SUCCESS::"]}`)}); got != want {
			t.Errorf("isBlock(status %d) = %v, want %v", status, got, want)
		}
	}
}
