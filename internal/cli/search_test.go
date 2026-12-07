package cli

import (
	"testing"

	"github.com/Microck/xianyu-cli/internal/xianyu"
)

// TestMoreHintFollowsTheServer pins finding 5: the hint used to fire whenever
// the page had rows, so the last page of a search always advertised another,
// empty one. It now follows the server's own next-page field.
func TestMoreHintFollowsTheServer(t *testing.T) {
	cases := []struct {
		name string
		page xianyu.SearchPage
		want string
	}{
		{"server reports a next page", xianyu.SearchPage{Page: 2, NextPage: 3, Items: []xianyu.Item{{ID: "1"}}}, "; more: --page 3"},
		{"last page", xianyu.SearchPage{Page: 4, NextPage: 0, Items: []xianyu.Item{{ID: "1"}}}, ""},
		{"empty page with a next one", xianyu.SearchPage{Page: 1, NextPage: 2}, "; more: --page 2"},
		{"empty page, nothing after", xianyu.SearchPage{Page: 1}, ""},
	}
	for _, tc := range cases {
		if got := moreHint(tc.page); got != tc.want {
			t.Errorf("%s: moreHint = %q, want %q", tc.name, got, tc.want)
		}
	}
}
