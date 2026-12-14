package cli

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"testing"
)

func TestGuestCard(t *testing.T) {
	card := guestCard{ID: "1105114618463", Title: "Alpha\n  M65", Price: "￥0.00"}
	it, err := card.item()
	if err != nil || it.Title != "Alpha M65" || priceCell(it) != "?" || it.URL != "https://www.goofish.com/item?id=1105114618463" {
		t.Fatalf("%+v, %v", it, err)
	}
	card.ID = "https://www.goofish.com/item?id=1105114618463"
	if _, err := card.item(); err == nil {
		t.Fatal("expected only a numeric item id")
	}
}

func TestGuestBrowser(t *testing.T) {
	if _, err := exec.LookPath("google-chrome"); err != nil {
		if _, err := exec.LookPath("chromium"); err != nil {
			t.Skip("Chrome or Chromium is required for the browser fixture")
		}
	}
	for _, tc := range []struct{ name, extract, html string }{
		{"search", hubbuyCards, `<div class="group" tabindex="0" onclick="window.open('/en/product/7/1105114618463?utm_source=mall')">
    <img src="/img/xianyu_icon.png"><div style="-webkit-line-clamp:2">Alpha M65</div><h2>￥1,349.00</h2></div>
    <div class="group" tabindex="0"><img src="/img/xianyu_icon.png"></div>`},
		{"item", fishgooDetail, `<div class="product-title-section"><p class="goods-name">Alpha M65<br><a class="original-link" href="/item?id=1105114618463">Original</a></p></div><div class="price-main">￥1349.00</div>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/" {
					http.NotFound(w, r)
					return
				}
				fmt.Fprint(w, "<!DOCTYPE html><meta charset=utf-8>", tc.html)
			}))
			defer srv.Close()
			page, err := readGuest(t.Context(), srv.URL, tc.extract, 1)
			items := page.Items
			if tc.name == "search" && page.PerPage != 2 {
				t.Fatalf("batch size %d, %v", page.PerPage, err)
			}
			if err != nil || len(items) != 1 || items[0].ID != "1105114618463" || items[0].Price != 1349 || items[0].Title != "Alpha M65" {
				t.Fatalf("%+v, %v", items, err)
			}
		})
	}
}
