package xianyu

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

// headReply answers every call with the given body, so a test can shape the
// identity the head endpoint reports.
func headReply(t *testing.T, body string) *Client {
	t.Helper()
	c := New()
	acct := &fakeAccount{cookie: "_m_h5_tk=t_1; unb=2200000000001; tracknick=nick"}
	acct.served = func(string, http.Header, []byte) (int, http.Header, []byte) {
		return http.StatusOK, nil, []byte(body)
	}
	c.Account = acct
	return c
}

// TestMeRejectsAnAnswerForAnotherAccount pins finding 5: the public head reply
// used to manufacture its id from the request, so any SUCCESS answer counted as
// proof of login. An answer that names a different account is not this session.
func TestMeRejectsAnAnswerForAnotherAccount(t *testing.T) {
	c := headReply(t, `{"ret":["SUCCESS::调用成功"],"data":{"baseInfo":{"kcUserId":"999"},"module":{"base":{"displayName":"someone"}}}}`)
	_, err := c.Me(context.Background())
	var xe *Error
	if !errors.As(err, &xe) || xe.Kind != KindAuth {
		t.Fatalf("err = %v, want KindAuth", err)
	}
}

// TestMeRejectsAnAnswerWithNoIdentity pins the other half: a SUCCESS with no
// kcUserId says nothing about the session and must not pass as a login.
func TestMeRejectsAnAnswerWithNoIdentity(t *testing.T) {
	c := headReply(t, `{"ret":["SUCCESS::调用成功"],"data":{"module":{"base":{"displayName":"someone"}}}}`)
	_, err := c.Me(context.Background())
	var xe *Error
	if !errors.As(err, &xe) || xe.Kind != KindAuth {
		t.Fatalf("err = %v, want KindAuth", err)
	}
}

// TestMeAcceptsTheSessionsOwnAnswer keeps the working path: an answer that names
// the session's own id is the login, and an empty nick falls back to the cookie.
func TestMeAcceptsTheSessionsOwnAnswer(t *testing.T) {
	c := headReply(t, `{"ret":["SUCCESS::调用成功"],"data":{"baseInfo":{"kcUserId":2200000000001},"module":{"base":{"displayName":"小王"}}}}`)
	me, err := c.Me(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if me.ID != "2200000000001" || me.Nick != "小王" {
		t.Errorf("me = %+v", me)
	}
}

// TestSellerFillsInTheRequestedID keeps public lookups working: the public
// endpoint still answers for the asked-for user when the block carries no id.
func TestSellerFillsInTheRequestedID(t *testing.T) {
	c := headReply(t, `{"ret":["SUCCESS::调用成功"],"data":{"module":{"base":{"displayName":"someone"}}}}`)
	s, err := c.Seller(context.Background(), "12345")
	if err != nil {
		t.Fatal(err)
	}
	if s.ID != "12345" {
		t.Errorf("id = %q, want the requested one", s.ID)
	}
	if s.URL == "" {
		t.Error("no profile url")
	}
}
