package scheduler

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/weather"
)

type sunny struct{}

func (sunny) Forecast(context.Context, weather.Place, time.Time) (string, error) {
	return "Алматы, от -5 до 3 °C, ясно", nil
}

func TestNoon(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		activatedNow, preview bool
		wantEarly, wantNoon   int
	}{
		{"approval then manual preview", true, true, 0, 2},
		{"approval without preview", true, false, 0, 2},
		{"previously active, morning already sent", false, true, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, out, c := fixture(t)
			s.Digest.Weather = sunny{}
			ctx := context.Background()
			at := func(hm string) time.Time { return stamp("2026-01-12 " + hm).Add(-5 * time.Hour) }
			if tc.activatedNow {
				if err := s.DB.State(c.ID, "pending", 0); err != nil {
					t.Fatal(err)
				}
				if err := s.DB.State(c.ID, "active", at("11:56").Unix()); err != nil {
					t.Fatal(err)
				}
			}
			count := func() int {
				var n int
				if e := s.DB.QueryRow("SELECT count(*) FROM outbox WHERE chat=? AND kind='daily' AND status='sent'", c.ID).Scan(&n); e != nil {
					t.Fatal(e)
				}
				return n
			}
			s.Tick(ctx, at("11:56"))
			early := len(out.messages)
			t.Logf("11:56 actual scheduled sends=%d daily.sent=%d", early, count())
			c.Minute = 12 * 60
			if e := s.DB.Save(c); e != nil {
				t.Fatal(e)
			}
			configure(t, s, c, "будни 12:00", "Встреча", false)
			if tc.preview {
				loc, _ := time.LoadLocation(c.Zone)
				before := count()
				msg, e := s.Digest.Preview(ctx, c, at("11:58").In(loc), true)
				if e != nil || !strings.Contains(msg, "Алматы") || strings.Contains(msg, "Встреча") || count() != before {
					t.Fatal(msg, e)
				}
				t.Logf("11:58 /digest new daily.sent=%d", count())
			}
			s.Tick(ctx, at("12:00"))
			s.Tick(ctx, at("12:01"))
			t.Logf("12:00–12:01 sent=%q daily.sent=%d", out.messages[early:], count())
			if early != tc.wantEarly || len(out.messages)-early != tc.wantNoon || count() != 1 {
				t.Error("unexpected scheduled deliveries")
			}
		})
	}
}
