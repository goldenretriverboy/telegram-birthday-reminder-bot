package birthdays

import (
	"strings"
	"testing"
	"time"
)

func day(s string) time.Time { d, _ := time.Parse(time.DateOnly, s); return d }

func TestParse(t *testing.T) {
	b, e := Parse(" Робот Искра 29.02.1600 ")
	if e != nil || b.Name != "Робот Искра" || b.Year != 1600 || !strings.Contains(b.Greeting(day("1625-02-28")), "25") {
		t.Fatal(b, e)
	}
	for _, s := range []string{"А 31.04", "А 29.02.1601", "А 1.2", "01.01", "А 12.12.0000", "А 12.12.20"} {
		if _, e := Parse(s); e == nil {
			t.Error(s)
		}
	}
	b, _ = Parse("<пример> 01.01")
	b.UserID = 12
	if !strings.Contains(b.Mention(), "tg://user?id=12") || strings.Contains(b.Mention(), "<пример>") {
		t.Fatal(b.Mention())
	}
}

func TestCalendar(t *testing.T) {
	b, _ := Parse("A 29.02")
	for d, w := range map[string]string{"2023-02-28": "2023-02-28", "2023-03-01": "2024-02-29", "2024-02-28": "2024-02-29"} {
		if got := b.Next(day(d)).Format(time.DateOnly); got != w {
			t.Error(d, got)
		}
	}
	b, _ = Parse("B 01.01")
	if b.Next(day("2026-12-31")).Year() != 2027 {
		t.Fatal("year")
	}
	for _, n := range []string{"A 10.01", "B 11.01", "C 16.01", "D 17.01"} {
		b, _ := Parse(n)
		if !b.Remind(day("2026-01-09")) || b.Remind(day("2026-01-10")) {
			t.Error(n)
		}
	}
}
