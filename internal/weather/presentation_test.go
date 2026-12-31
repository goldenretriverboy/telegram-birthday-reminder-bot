package weather

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestForecastCannotBeRewritten(t *testing.T) {
	day := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rain := "Алматы, от -5 до 3 °C, дождь"
	sun := "Алматы, от -5 до 3 °C, ясно"
	chosen := Style{Greeting: Greetings()[1], Tip: "Возьмите с собой зонт."}
	raw := chosen.Encode(rain)
	if raw == "" {
		t.Fatal("expected valid selection")
	}
	got := Opening(day, rain, raw).Text
	for _, part := range []string{rain, chosen.Greeting, chosen.Tip} {
		if strings.Count(got, part) != 1 {
			t.Fatal(got)
		}
	}
	plain := Opening(day, sun, "").Text
	for _, bad := range []string{
		raw, "Плюс 12, сильный снег", `{"greeting":"Всем привет!","tip":"Будет снег."}`, `{"greeting":"Скоро +25 °C","tip":""}`,
	} {
		if s := Opening(day, sun, bad).Text; s != plain || !strings.Contains(s, sun) {
			t.Fatal(s)
		}
	}
	if got := Opening(day, "", raw).Text; got != "" {
		t.Fatal(got)
	}
}

func TestMultiwordForecast(t *testing.T) {
	for _, condition := range []string{"преимущественно ясно", "переменная облачность"} {
		forecast := "Город, от -2 до 4 °C, " + condition
		if !slices.Contains(Tips(forecast), "Шарф сегодня пригодится.") || slices.Contains(Tips(forecast), "Возьмите с собой зонт.") {
			t.Error(condition, Tips(forecast))
		}
	}
}

func TestLocalChoice(t *testing.T) {
	d := time.Date(2026, 1, 12, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ forecast, tip string }{
		{"Город, от 2 до 12 °C, переменная облачность", ""},
		{"Город, от 0 до 3 °C, морось", "зонт"},
		{"Город, от -3 до 1 °C, дождь", "зонт"},
		{"Город, от 0 до 4 °C, преимущественно ясно", "Шарф"},
	} {
		p := Opening(d, tc.forecast, "")
		if p.Custom || p.Advice != (tc.tip != "") || !strings.Contains(p.Text, tc.tip) || strings.Count(p.Text, tc.forecast) != 1 || strings.Contains(p.Text, "зонт") && strings.Contains(p.Text, "Шарф") {
			t.Fatal(p)
		}
		if p != Opening(d, tc.forecast, "invalid") || p == Opening(d.AddDate(0, 0, 1), tc.forecast, "") {
			t.Fatal("bad daily fallback")
		}
	}
}
