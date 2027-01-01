package weather

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Mood is free text written by the model. The forecast line itself still comes
// from Open-Meteo. The note may only describe how that forecast feels.
type Mood struct {
	Forecast string `json:"forecast,omitempty"` // the forecast the note was written for
	Weather  string `json:"weather"`
	Thought  string `json:"thought"`
	Author   string `json:"author"`
	Wish     string `json:"wish,omitempty"` // a birthday wish without names
}

var moodLink = regexp.MustCompile(`(?i)(?:[a-z]+://|www\.|[\p{L}\d-]+\.[a-zа-яё]{2,}|@[a-z0-9_]{4,}|[<>])`)
var moodProse = regexp.MustCompile(`[а-яё]`)
var moodAuthor = regexp.MustCompile(`^[\p{L}][\p{L} .'’-]*$`)

func plain(s string, low, high int) string {
	s = strings.Join(strings.Fields(s), " ")
	if n := utf8.RuneCountInString(s); n < low || n > high || moodLink.MatchString(s) || !moodProse.MatchString(s) {
		return ""
	}
	return s
}

// Clean drops every field that is not short plain prose. A note with digits is
// rejected, so the model can never restate or contradict the temperatures.
func (m Mood) Clean(forecast string) Mood {
	out := Mood{Forecast: forecast, Thought: plain(m.Thought, 15, 280)}
	if forecast != "" && !strings.ContainsAny(m.Weather, "0123456789°") {
		out.Weather = plain(m.Weather, 15, 220)
	}
	if !strings.ContainsAny(m.Wish, "0123456789") {
		out.Wish = plain(m.Wish, 15, 240)
	}
	if out.Thought != "" {
		if a := strings.Join(strings.Fields(m.Author), " "); utf8.RuneCountInString(a) <= 60 && moodAuthor.MatchString(a) {
			out.Author = a
		}
		out.Thought = strings.Trim(out.Thought, "«»\"“”„ ")
	}
	return out
}

func (m Mood) Empty() bool { return m.Weather == "" && m.Thought == "" && m.Wish == "" }

func (m Mood) Encode() string {
	if m.Empty() {
		return ""
	}
	raw, _ := json.Marshal(m)
	return string(raw)
}

// DecodeMood validates a cached value again. The note is kept only for the
// exact forecast it was written for.
func DecodeMood(raw, forecast string) Mood {
	var m Mood
	if json.Unmarshal([]byte(raw), &m) != nil {
		return Mood{}
	}
	written := m.Forecast
	m = m.Clean(written)
	if written != forecast {
		m.Weather = ""
	}
	m.Forecast = forecast
	return m
}

// Line renders the thought of the day as plain text.
func (m Mood) Line() string {
	if m.Thought == "" {
		return ""
	}
	if m.Author == "" {
		return m.Thought
	}
	return "«" + m.Thought + "» — " + m.Author
}
