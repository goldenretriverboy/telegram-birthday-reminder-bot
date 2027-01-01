package weather

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"time"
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

var conditions = regexp.MustCompile(`, от (-?[0-9]+) до (-?[0-9]+) °C(?:, ([а-яё]+(?: [а-яё]+)*))?$`)

func Tips(forecast string) []string {
	tips := []string{""}
	m := conditions.FindStringSubmatch(forecast)
	if m == nil {
		return tips
	}
	low, lowErr := strconv.Atoi(m[1])
	high, highErr := strconv.Atoi(m[2])
	if lowErr != nil || highErr != nil || low > high || low < -100 || high > 100 {
		return tips
	}
	if low <= 0 {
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

// Presentation contains only local phrases and the source forecast.
// Model choices can refine the defaults, but never suppress a relevant tip.
type Presentation struct {
	Text           string
	Custom, Advice bool
}

func DailyGreeting(day time.Time) string {
	greetings := Greetings()
	return greetings[(day.YearDay()-1)%len(greetings)]
}

func Opening(day time.Time, forecast, raw string) Presentation {
	return OpeningWith(day, forecast, raw, "")
}

// OpeningWith puts a validated note after the forecast in place of the short local tip.
func OpeningWith(day time.Time, forecast, raw, note string) Presentation {
	if forecast == "" {
		return Presentation{}
	}
	var s Style
	custom := json.Unmarshal([]byte(raw), &s) == nil && s.valid(forecast)
	if !custom {
		s = Style{Greeting: DailyGreeting(day)}
	}
	if s.Tip == "" {
		// Prefer the umbrella if both rain and cold apply. The first option is always empty.
		tips := Tips(forecast)
		s.Tip = tips[len(tips)-1]
	}
	text := s.Greeting + "\n" + forecast + "."
	if note != "" {
		return Presentation{Text: text + " " + note, Custom: custom, Advice: true}
	}
	if s.Tip != "" {
		text += " " + s.Tip
	}
	return Presentation{Text: text, Custom: custom, Advice: s.Tip != ""}
}
