package research

import (
	"context"
	"net/http"
	"net/netip"
	"strings"
	"testing"
)

func TestPublicOnly(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "::1", "::ffff:192.168.0.1", "169.254.169.254", "100.100.100.100", "fd00::1", "64:ff9b::7f00:1", "10.0.0.2", "0.0.0.1", "192.0.2.5", "2002:7f00:1::"} {
		if public(netip.MustParseAddr(s)) {
			t.Error(s)
		}
	}
	if !public(netip.MustParseAddr("1.1.1.1")) {
		t.Fatal("blocked public")
	}
	for _, s := range []string{"http://example.org", "https://localhost:90", "https://user@example.org/", "https://db.railway.internal"} {
		if safeURL(s) {
			t.Error(s)
		}
	}
}

func TestSourceFilter(t *testing.T) {
	good := "https://example.org/good"
	bad := "https://example.org/bad"
	source := map[string]bool{good: true, bad: true}
	candidates := []Item{{Topic: "a", URL: "https://fake.example", Text: "нет"}, {Topic: "b", URL: bad, Text: "неверно", Author: "АвторА", Quote: "невозможно проверить"}, {Topic: "c", URL: good, Text: "<ok>", Author: "АвторБ", Quote: "фрагмент цитаты"}}
	read := func(_ context.Context, url string) (string, error) {
		if !source[url] {
			t.Fatal(url)
		}
		return "АвторБ — фрагмент цитаты", nil
	}
	got := Filter(context.Background(), candidates, source, nil, true, 3, read)
	if len(got) != 1 || got[0].URL != good {
		t.Fatal(got)
	}
	if len(Filter(context.Background(), candidates, source, []Item{{URL: good}}, true, 1, read)) > 0 {
		t.Fatal("duplicate")
	}
	if !WeatherOK("до -3 °C", "от -10 до -3") || WeatherOK("до 3", "от -10 до -3") || WeatherOK("до 30", "от -10 до -3") {
		t.Fatal("weather")
	}
	if strings.Contains(Render(got), "<ok>") {
		t.Fatal("unsafe HTML")
	}
}

func TestUnsafeRedirectAndInjectedLink(t *testing.T) {
	for _, addr := range []string{"https://127.0.0.1/", "https://db.railway.internal/", "http://example.org/"} {
		r, e := http.NewRequest("GET", addr, nil)
		if e != nil {
			t.Fatal(e)
		}
		if pages.CheckRedirect(r, nil) == nil {
			t.Errorf("unsafe redirect %s", addr)
		}
	}
	url := "https://example.org/a"
	items := []Item{{URL: url, Topic: "ok", Text: "Подробнее здесь https://forged.example"}}
	got := Filter(context.Background(), items, map[string]bool{url: true}, nil, false, 1, func(context.Context, string) (string, error) { return "ok", nil })
	if len(got) != 0 || WeatherOK("Прогноз https://forged.example", "-5") {
		t.Fatal("unverified link")
	}
}
