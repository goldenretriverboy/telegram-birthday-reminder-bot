package weather

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
)

// Style is a choice of predefined phrases, never a generated forecast.
type Style struct {
	Greeting string `json:"greeting"`
	Tip      string `json:"tip"`
}

func Greetings() []string {
	return []string{
		"Доброе утро, команда!",
		"Доброе утро! Пусть сегодня найдётся время для любимой задачи.",
		"Всем доброе утро! С какой маленькой победы начнём день?",
		"Доброе утро! Пусть сложное сегодня окажется посильным.",
	}
}

var conditions = regexp.MustCompile(`, от (-?[0-9]+) до (-?[0-9]+) °C(?:, ([а-яё]+))?$`)

func Tips(forecast string) []string {
	tips := []string{""}
	m := conditions.FindStringSubmatch(forecast)
	if m == nil {
		return tips
	}
	low, err := strconv.Atoi(m[1])
	if err == nil && low <= 0 {
		tips = append(tips, "Шарф сегодня пригодится.")
	}
	if m[3] == "дождь" || m[3] == "морось" {
		tips = append(tips, "Возьмите с собой зонт.")
	}
	return tips
}

func (s Style) valid(forecast string) bool {
	return forecast != "" && slices.Contains(Greetings(), s.Greeting) && slices.Contains(Tips(forecast), s.Tip)
}

func (s Style) Encode(forecast string) string {
	if !s.valid(forecast) {
		return ""
	}
	raw, _ := json.Marshal(s)
	return string(raw)
}

func Opening(forecast, raw string) string {
	if forecast == "" {
		return ""
	}
	var s Style
	if json.Unmarshal([]byte(raw), &s) != nil || !s.valid(forecast) {
		s = Style{Greeting: Greetings()[0]}
	}
	text := s.Greeting + "\n" + forecast + "."
	if s.Tip != "" {
		text += " " + s.Tip
	}
	return text
}
