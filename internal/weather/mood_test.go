package weather

import (
	"strings"
	"testing"
	"time"
)

func TestMoodIsPlainProse(t *testing.T) {
	const forecast = "Алматы, от -11 до -4 °C, туман"
	good := Mood{Weather: "Город укутался в туман, так что шарф и горячий чай сегодня кстати.", Thought: "«Делай что можешь, с тем что имеешь, там где ты есть.»", Author: "Теодор Рузвельт"}
	m := good.Clean(forecast)
	if m.Weather != good.Weather || m.Author != good.Author || strings.ContainsAny(m.Thought, "«»") {
		t.Fatal(m)
	}
	if m.Line() != "«Делай что можешь, с тем что имеешь, там где ты есть.» — Теодор Рузвельт" {
		t.Fatal(m.Line())
	}
	for _, bad := range []string{
		"Сегодня будет около -3 градусов и солнце.", "Днём потеплеет до плюс 5 °C, одевайтесь легко.", "Подробности на example.com, там всё написано.",
		"Пишите @weather_bot за прогнозом на завтра.", "<b>Тепло и солнечно весь день</b>", "Sunny and warm all day long today", "Коротко",
	} {
		if got := (Mood{Weather: bad}).Clean(forecast); got.Weather != "" {
			t.Error(bad)
		}
	}
	if got := good.Clean(""); got.Weather != "" || got.Thought == "" {
		t.Fatal("a note needs a forecast", got)
	}
	if got := (Mood{Thought: good.Thought, Author: "Автор 2 https://example.com"}).Clean(forecast); got.Author != "" || got.Line() != got.Thought {
		t.Fatal(got)
	}
	if !(Mood{Weather: "+30"}).Clean(forecast).Empty() || (Mood{}).Encode() != "" {
		t.Fatal("expected empty")
	}
}

func TestMoodNoteFollowsItsForecast(t *testing.T) {
	day := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	const fog, rain = "Алматы, от -11 до -4 °C, туман", "Алматы, от 2 до 6 °C, дождь"
	raw := Mood{Weather: "Туман прячет горы, зато кофе в такое утро особенно вкусный.", Thought: "Маленький шаг сегодня лучше большого плана на потом."}.Clean(fog).Encode()
	m := DecodeMood(raw, fog)
	text := OpeningWith(day, fog, "", m.Weather).Text
	if strings.Count(text, fog) != 1 || !strings.Contains(text, "Туман прячет") || strings.Contains(text, "Шарф") {
		t.Fatal(text)
	}
	other := DecodeMood(raw, rain)
	if other.Weather != "" || other.Thought == "" {
		t.Fatal(other)
	}
	if text = OpeningWith(day, rain, "", other.Weather).Text; !strings.Contains(text, "зонт") {
		t.Fatal(text)
	}
	if got := DecodeMood(`{"weather":"Ждём +40 и ливень весь день","thought":"x"}`, fog); !got.Empty() {
		t.Fatal(got)
	}
}
