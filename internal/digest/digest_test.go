package digest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/research"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/secrets"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/store"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/weather"
)

type mock struct {
	forecast string
	style    weather.Style
	calls    int
	err      error
	notified int64
}

func (m *mock) Forecast(context.Context, weather.Place, time.Time) (string, error) {
	if m.forecast != "" {
		return m.forecast, nil
	}
	return "Алматы, -5", nil
}

func (m *mock) Generate(_ context.Context, k, model string, r research.Request) (research.Result, error) {
	m.calls++
	if k != "only-test" || model != "model" || !r.Monday {
		return research.Result{}, errors.New("bad request")
	}
	return research.Result{Style: m.style, Items: []research.Item{{Text: "итог", URL: "https://example.org"}, {Text: "факт", URL: "https://example.org/a"}}}, m.err
}

func setup(t *testing.T) (*Service, *mock, store.Chat, time.Time) {
	db, e := store.Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	c, _ := db.Join(-1, "A")
	db.State(c.ID, "active", 0)
	c, _ = db.Chat(-1)
	m := &mock{}
	s := &Service{DB: db, Master: &secrets.Key{}, AI: m, Weather: m, Notify: func(_ context.Context, id int64, _ string) { m.notified = id }}
	if e = s.Connect(c.ID, 5, "only-test", "model"); e != nil {
		t.Fatal(e)
	}
	d, _ := time.Parse(time.DateOnly, "2026-01-12")
	return s, m, c, d
}

func TestCacheAndManual(t *testing.T) {
	s, m, c, d := setup(t)
	ctx := context.Background()
	for _, slot := range []int{1, 1, 2, 3} {
		if e := s.Prepare(ctx, c, d, slot); e != nil {
			t.Fatal(e)
		}
	}
	msg, e := s.Preview(ctx, c, d, false)
	if e != nil || !strings.Contains(msg, "К началу недели") || m.calls != 1 {
		t.Fatal(msg, e, m.calls)
	}
	for i := 0; i < 3; i++ {
		if _, e = s.Preview(ctx, c, d, true); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = s.Preview(ctx, c, d, true); !errors.Is(e, ErrLimit) || m.calls != 4 {
		t.Fatal(e, m.calls)
	}
}

func TestFallback(t *testing.T) {
	s, m, c, d := setup(t)
	ctx := context.Background()
	m.err = errors.New("offline")
	for _, slot := range []int{1, 1, 2, 3, 3} {
		s.Prepare(ctx, c, d, slot)
	}
	msg, _ := s.Preview(ctx, c, d, false)
	if m.calls != 3 || strings.Contains(msg, "Интересное") || !strings.Contains(msg, "-5") {
		t.Fatal(msg, m.calls)
	}
	m.err = research.ErrRejected
	s.Preview(ctx, c, d, true)
	s.Preview(ctx, c, d, true)
	if m.notified != 5 || m.calls != 4 {
		t.Fatal(m)
	}
}

func TestCachedStyleAndFallback(t *testing.T) {
	s, m, c, d := setup(t)
	ctx := context.Background()
	const forecast = "Алматы, от -10 до -2 °C, снег"
	m.forecast = forecast
	m.style = weather.Style{Greeting: weather.Greetings()[1], Tip: "Шарф сегодня пригодится."}
	good, e := s.Preview(ctx, c, d, false)
	if e != nil || !strings.Contains(good, m.style.Greeting) || !strings.Contains(good, m.style.Tip) || !strings.Contains(good, forecast) {
		t.Fatal(good, e)
	}
	original := s.Master
	s.Master = nil
	plain, _, e := s.Compose(ctx, c, d, nil, true)
	if e != nil || strings.Contains(plain, m.style.Tip) || !strings.Contains(plain, forecast) {
		t.Fatal(plain, e)
	}
	s.Master = original
	m.err = errors.New("timeout")
	after, e := s.Preview(ctx, c, d, true)
	if e != nil || after != plain {
		t.Fatal(after, e)
	}
}

func TestOldCacheNotEvidence(t *testing.T) {
	s, _, c, d := setup(t)
	_, err := s.DB.Exec(`INSERT INTO research(chat,date,items,phrase,forecast) VALUES(?,?,'[{"Text":"непроверено","URL":"https://example.org"}]','Снег летом','Алматы, -5')`, c.ID, d.Format(time.DateOnly))
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := s.Compose(context.Background(), c, d, nil, true)
	if err != nil || strings.Contains(got, "Снег") || strings.Contains(got, "непроверено") || strings.Contains(got, "Интересное") {
		t.Fatal(got, err)
	}
}

func TestCachedForecastLocation(t *testing.T) {
	s, m, c, d := setup(t)
	m.forecast = "Алматы, от -10 до -2 °C, снег"
	if _, e := s.Preview(context.Background(), c, d, false); e != nil {
		t.Fatal(e)
	}
	c.Lat++
	s.Weather = nil
	got, _, err := s.Compose(context.Background(), c, d, nil, true)
	if err != nil || strings.Contains(got, "снег") {
		t.Fatal(got, err)
	}
}
