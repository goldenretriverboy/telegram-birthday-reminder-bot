package scheduler

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/digest"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/store"
)

func together(t *testing.T, s *Scheduler, c store.Chat, rule string, list bool) {
	t.Helper()
	r := configure(t, s, c, rule, "Планы & заметки", list)
	r.WithDigest = true
	if err := s.DB.SaveReminder(c.ID, r); err != nil {
		t.Fatal(err)
	}
}

func TestCombinedDelivery(t *testing.T) {
	ctx := context.Background()
	s, out, c := fixture(t, "А 12.01")
	s.Digest.Weather = sunny{}
	together(t, s, c, "пн 17:00", false)
	tick := func(h string) { s.Tick(ctx, stamp("2026-01-12 "+h)) }
	check := func(status string, wantID int) {
		t.Helper()
		var n int
		if err := s.DB.QueryRow("SELECT count(*) FROM outbox WHERE status=? AND coalesce(message_id,0)=?", status, wantID).Scan(&n); err != nil || n != 2 {
			t.Fatal(status, n, err)
		}
	}
	tick("03:59")
	if len(out.ids) != 0 {
		t.Fatal("early")
	}
	out.fail = true
	tick("04:00")
	check("pending", 0)
	out.fail = false
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() { tick("04:01") })
	}
	wg.Wait()
	check("sent", 1)
	tick("12:00")
	if len(out.ids) != 1 || out.pinned != 1 {
		t.Fatal(out)
	}
	for _, part := range []string{"Алматы", "день рождения", "Планы &amp; заметки"} {
		if strings.Count(out.messages[0], part) != 1 {
			t.Fatal(out)
		}
	}
	s.Tick(ctx, stamp("2026-01-13 04:00"))
	if len(out.ids) != 2 || strings.Contains(out.messages[1], "Планы") || out.unpinned != 1 {
		t.Fatal(out)
	}
}

func TestCombinedFallbacks(t *testing.T) {
	for _, tc := range []struct {
		name, day, rule                         string
		list, forecast, wantDaily, wantReminder bool
	}{
		{"weekend", "2026-01-11", "вс 07:00", false, true, false, true},
		{"weather unavailable", "2026-01-12", "будни 15:00", false, false, false, true},
		{"empty birthday list", "2026-01-12", "будни 10:15", true, true, true, false},
		{"other weekday", "2026-01-12", "пт 17:00", false, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, out, c := fixture(t)
			if tc.forecast {
				s.Digest.Weather = sunny{}
			}
			together(t, s, c, tc.rule, tc.list)
			for _, h := range []string{"02:00", "03:59", "04:00", "04:01", "10:00"} {
				s.Tick(context.Background(), stamp(tc.day+" "+h))
				if h < "04:00" && len(out.ids) > 0 {
					t.Fatal("before digest", out)
				}
			}
			if len(out.ids) != 1 || strings.Contains(out.messages[0], "Алматы") != tc.wantDaily || strings.Contains(out.messages[0], "Планы") != tc.wantReminder {
				t.Fatal(out)
			}
		})
	}
}

func TestCombinedHonorsEarlierReceipts(t *testing.T) {
	for _, kind := range []string{"daily", "reminder"} {
		s, out, c := fixture(t)
		s.Digest.Weather = sunny{}
		together(t, s, c, "пн 17:00", false)
		if _, err := s.DB.Exec("INSERT INTO outbox(chat,date,kind,status,message_id) VALUES(?, '2026-01-12',?,'sent',22)", c.ID, kind); err != nil {
			t.Fatal(err)
		}
		s.Tick(context.Background(), stamp("2026-01-12 04:00"))
		if len(out.ids) != 1 || strings.Contains(out.messages[0], "Алматы") != (kind == "reminder") || strings.Contains(out.messages[0], "Планы") != (kind == "daily") {
			t.Fatal(kind, out)
		}
	}
}

func TestCombinedAfterActivationTime(t *testing.T) {
	s, out, c := fixture(t)
	s.Digest.Weather = sunny{}
	r := configure(t, s, c, "будни 17:00", "Встреча", false)
	r.WithDigest = true
	r.Since = stamp("2026-01-12 04:01").Unix()
	if err := s.DB.SaveReminder(c.ID, r); err != nil {
		t.Fatal(err)
	}
	s.Tick(context.Background(), stamp("2026-01-12 04:01"))
	if len(out.ids) != 1 || strings.Contains(out.messages[0], "Встреча") {
		t.Fatal(out)
	}
	s.Tick(context.Background(), stamp("2026-01-13 04:00"))
	if len(out.ids) != 2 || !strings.Contains(out.messages[1], "Встреча") {
		t.Fatal(out)
	}
}

func TestSeparateAtSameTime(t *testing.T) {
	s, out, c := fixture(t)
	s.Digest.Weather = sunny{}
	configure(t, s, c, "пн 09:00", "Отдельно", false)
	now := stamp("2026-01-12 04:00")
	s.Tick(context.Background(), now)
	s.Tick(context.Background(), now.Add(time.Minute))
	if len(out.ids) != 2 || out.messages[0] != "Отдельно" || !strings.Contains(out.messages[1], "Алматы") {
		t.Fatal(out)
	}
}

func TestCombinedRestartAndSwitch(t *testing.T) {
	path := t.TempDir() + "/group.db"
	out := &sink{}
	open := func() *Scheduler {
		db, e := store.Open(path)
		if e != nil {
			t.Fatal(e)
		}
		return &Scheduler{DB: db, Out: out, Digest: &digest.Service{DB: db, Weather: sunny{}}}
	}
	s := open()
	c, e := s.DB.Join(-1, "Test")
	if e != nil {
		t.Fatal(e)
	}
	if e = s.DB.State(c.ID, "active", 0); e != nil {
		t.Fatal(e)
	}
	together(t, s, c, "будни 17:00", false)
	c.Minute = 600
	if e = s.DB.Save(c); e != nil {
		t.Fatal(e)
	}
	tick := func(hm string) { s.Tick(context.Background(), stamp("2026-01-12 "+hm)) }
	tick("04:00")
	if len(out.ids) != 0 {
		t.Fatal("stale digest time")
	}
	tick("05:00")
	if e = s.DB.Close(); e != nil {
		t.Fatal(e)
	}
	s = open()
	defer s.DB.Close()
	tick("05:01")
	saved, e := s.DB.ByID(c.ID)
	if e != nil || !saved.Reminder.WithDigest {
		t.Fatal(saved, e)
	}
	r := saved.Reminder
	r.WithDigest = false
	if e = s.DB.SaveReminder(c.ID, r); e != nil {
		t.Fatal(e)
	}
	tick("12:00")
	if len(out.ids) != 1 || !strings.Contains(out.messages[0], "Алматы") || !strings.Contains(out.messages[0], "Планы") {
		t.Fatal(out)
	}
}
