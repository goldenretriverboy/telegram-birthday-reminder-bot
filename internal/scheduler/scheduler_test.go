package scheduler

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/birthdays"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/digest"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/research"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/secrets"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/store"
)

type sink struct {
	messages         []string
	ids              []int64
	fail             bool
	pinned, unpinned int
}

func (s *sink) Send(_ context.Context, id int64, msg string) (int, error) {
	if s.fail {
		return 0, errors.New("offline")
	}
	s.ids = append(s.ids, id)
	s.messages = append(s.messages, msg)
	return len(s.ids), nil
}

func (s *sink) Pin(_ context.Context, _ int64, id int) error   { s.pinned = id; return nil }
func (s *sink) Unpin(_ context.Context, _ int64, id int) error { s.unpinned = id; return nil }
func fixture(t *testing.T, entries ...string) (*Scheduler, *sink, store.Chat) {
	t.Helper()
	db, e := store.Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	c, _ := db.Join(-1, "A")
	db.State(c.ID, "active", 0)
	c, _ = db.Chat(-1)
	for _, entry := range entries {
		p, err := birthdays.Parse(entry)
		if err != nil {
			t.Fatal(err)
		}
		if err = db.Add(c.ID, []birthdays.Person{p}); err != nil {
			t.Fatal(err)
		}
	}
	out := &sink{}
	return &Scheduler{DB: db, Out: out, Digest: &digest.Service{DB: db}}, out, c
}

func stamp(s string) time.Time {
	d, e := time.Parse("2006-01-02 15:04", s)
	if e != nil {
		panic(e)
	}
	return d
}

func TestWeekendAndRetry(t *testing.T) {
	s, out, c := fixture(t, "А 10.01", "Б 09.02", "В 10.02", "Г 09.01")
	c.Pin = true
	s.DB.Save(c)
	now := stamp("2026-01-10 04:00")
	ctx := context.Background()
	s.Tick(ctx, now.Add(-time.Minute))
	if len(out.ids) > 0 {
		t.Fatal("early")
	}
	out.fail = true
	s.Tick(ctx, now)
	out.fail = false
	s.DB.Migrate(-1, -11)
	s.Tick(ctx, now.Add(time.Minute))
	s.Tick(ctx, now.Add(2*time.Minute))
	if len(out.ids) != 2 || out.ids[0] != -11 || out.pinned == 0 {
		t.Fatal(out)
	}
	all := strings.Join(out.messages, " ")
	if !strings.Contains(all, "09.02") || strings.Contains(all, "10.02") || strings.Contains(all, "09.01") {
		t.Fatal(all)
	}
	s.Tick(ctx, now.Add(24*time.Hour))
	if out.unpinned != out.pinned || len(out.ids) != 2 {
		t.Fatal(out)
	}
}

func TestLate(t *testing.T) {
	for _, tc := range []struct {
		when   string
		want   int
		remind bool
	}{
		{"2026-01-09 07:00", 1, true}, {"2026-01-09 07:01", 1, false}, {"2026-01-09 18:59", 1, false}, {"2026-01-09 19:01", 0, false},
	} {
		s, out, _ := fixture(t, "А 09.01", "Б 11.01")
		s.Tick(context.Background(), stamp(tc.when))
		if len(out.ids) != tc.want || strings.Contains(strings.Join(out.messages, ""), "Скоро") != tc.remind {
			t.Error(tc.when, out)
		}
	}
}

func TestDifferentTimezones(t *testing.T) {
	s, out, c := fixture(t, "А 12.01")
	c.Zone = "UTC"
	s.DB.Save(c)
	for _, h := range []string{"04:00", "09:00", "10:00"} {
		s.Tick(context.Background(), stamp("2026-01-12 "+h))
		if h == "04:00" && len(out.ids) > 0 {
			t.Fatal(out)
		}
	}
	if len(out.ids) != 1 {
		t.Fatal(out)
	}
}

func TestCrashRecovery(t *testing.T) {
	path := t.TempDir() + "/outbox.db"
	db, e := store.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	c, _ := db.Join(-12, "restart")
	db.State(c.ID, "active", 0)
	p, _ := birthdays.Parse("Гость 01.01")
	db.Add(c.ID, []birthdays.Person{p})
	if _, e = db.Exec("INSERT INTO outbox(chat,date,kind) VALUES(?, '2027-01-01', 'daily')", c.ID); e != nil {
		t.Fatal(e)
	}
	db.Close()
	out := &sink{}
	for i := 0; i < 2; i++ {
		db, e = store.Open(path)
		if e != nil {
			t.Fatal(e)
		}
		s := Scheduler{DB: db, Out: out, Digest: &digest.Service{DB: db}}
		s.Tick(context.Background(), stamp("2027-01-01 04:10"))
		db.Close()
	}
	if len(out.messages) != 1 {
		t.Fatal(out)
	}
}

func TestMondayPreparedAcrossMidnight(t *testing.T) {
	s, out, c := fixture(t)
	c.Minute = 10
	s.DB.Save(c)
	date := "2026-01-12"
	_, e := s.DB.Exec(`INSERT INTO research(chat,date,items,forecast) VALUES(?,?,?,?)`, c.ID, date, `[{"Text":"утро","URL":"https://example.org/1"},{"Text":"суббота","URL":"https://example.org/2"},{"Text":"воскресенье","URL":"https://example.org/3"}]`, "-10 °C")
	if e != nil {
		t.Fatal(e)
	}
	s.Tick(context.Background(), stamp("2026-01-11 18:40"))
	if len(out.ids) != 0 {
		t.Fatal(out)
	}
	s.Tick(context.Background(), stamp("2026-01-11 19:10"))
	if len(out.ids) != 1 || !strings.Contains(out.messages[0], "Интересное дня") || !strings.Contains(out.messages[0], "За выходные") {
		t.Fatal(out)
	}
}

type failingAI struct{ attempts int }

func (f *failingAI) Generate(context.Context, string, string, research.Request) (research.Result, error) {
	f.attempts++
	return research.Result{}, errors.New("offline")
}

func TestPreparationSlots(t *testing.T) {
	s, _, c := fixture(t)
	ai := &failingAI{}
	s.Digest.AI = ai
	s.Digest.Master = &secrets.Key{}
	if err := s.Digest.Connect(c.ID, 2, "test-only", "model"); err != nil {
		t.Fatal(err)
	}
	c.Minute = 10
	s.DB.Save(c)
	due := stamp("2026-01-11 19:10")
	for delta := -31; delta <= 0; delta++ {
		s.Tick(context.Background(), due.Add(time.Duration(delta)*time.Minute))
		want := 0
		for _, start := range []int{-30, -20, -10} {
			if delta >= start {
				want++
			}
		}
		if ai.attempts != want {
			t.Fatalf("minute %d got %d", delta, ai.attempts)
		}
	}
}
