package reminder

import (
	"testing"
	"time"
)

func local(s string) time.Time {
	d, e := time.Parse("2006-01-02 15:04", s)
	if e != nil {
		panic(e)
	}
	return d
}

func TestSchedule(t *testing.T) {
	for _, tc := range []struct{ input, at, next string }{
		{"каждый день 00:00", "2026-01-10 00:00", "2026-01-11"},
		{"будни 08:05", "2026-01-09 08:05", "2026-01-12"},
		{"сб 21:10", "2026-01-10 21:10", "2026-01-17"},
		{"ПН 08:00", "2026-01-12 08:00", "2026-01-19"},
		{"31 23:59", "2026-02-28 23:59", "2026-03-31"},
		{"31 09:11", "2028-01-31 09:11", "2028-02-29"},
		{"15 11:00", "2026-12-15 11:00", "2027-01-15"},
	} {
		s, err := Parse(tc.input)
		if err != nil {
			t.Fatal(tc.input, err)
		}
		at := local(tc.at)
		r := Reminder{Text: "готово", Schedule: s, Enabled: true}
		if !r.Due(at) || r.Due(at.Add(-time.Minute)) || r.NextDate(at).Format(time.DateOnly) != tc.next {
			t.Error(tc, r)
		}
		r.Since = at.Add(time.Minute).Unix()
		if r.Due(at.Add(2 * time.Minute)) {
			t.Error("retroactive", tc)
		}
	}
}
func TestInvalidSchedule(t *testing.T) {
	for _, input := range []string{"", "12:00", "0 12:00", "32 12:00", "вчера 18:00", "пт 24:00", "пт 9:00", "пт 10:60", "будни 11:30:05", "3 12:30 ещё"} {
		if _, err := Parse(input); err == nil {
			t.Error(input)
		}
	}
}
