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

func TestWhen(t *testing.T) {
	friday := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		date string
		want string
	}{
		{"04.01", "в понедельник, 4 января (через 3 дня)"},
		{"10.01", "в воскресенье, 10 января (через 9 дней)"},
		{"02.01", "завтра, в субботу, 2 января"},
		{"22.01", "в пятницу, 22 января (через 21 день)"},
		{"12.01", "во вторник, 12 января (через 11 дней)"},
	} {
		p, err := Parse("А " + tc.date)
		if err != nil {
			t.Fatal(err)
		}
		if got := When(friday, p.Next(friday)); got != tc.want {
			t.Errorf("%s: %s", tc.date, got)
		}
	}
}
