package weather

import (
	"strings"
	"testing"
)

func TestForecastCannotBeRewritten(t *testing.T) {
	rain := "Алматы, от -5 до 3 °C, дождь"
	sun := "Алматы, от -5 до 3 °C, ясно"
	chosen := Style{Greeting: Greetings()[1], Tip: "Возьмите с собой зонт."}
	raw := chosen.Encode(rain)
	if raw == "" {
		t.Fatal("expected valid selection")
	}
	got := Opening(rain, raw)
	for _, part := range []string{rain, chosen.Greeting, chosen.Tip} {
		if strings.Count(got, part) != 1 {
			t.Fatal(got)
		}
	}
	plain := Opening(sun, "")
	for _, bad := range []string{
		raw, "Плюс 12, сильный снег", `{"greeting":"Всем привет!","tip":"Будет снег."}`, `{"greeting":"Скоро +25 °C","tip":""}`,
	} {
		if s := Opening(sun, bad); s != plain || !strings.Contains(s, sun) {
			t.Fatal(s)
		}
	}
	if got := Opening("", raw); got != "" {
		t.Fatal(got)
	}
}
