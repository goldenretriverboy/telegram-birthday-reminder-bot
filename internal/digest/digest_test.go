package digest

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/research"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/secrets"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/store"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/weather"
)

type mock struct {
	empty    bool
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
	if m.empty {
		return research.Result{Style: m.style}, m.err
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
	if e != nil || strings.Contains(plain, m.style.Greeting) || !strings.Contains(plain, m.style.Tip) || !strings.Contains(plain, forecast) {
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

func TestIndependentOpening(t *testing.T) {
	for _, mode := range []string{"empty", "offline", "no key", "rejected", "invalid style"} {
		t.Run(mode, func(t *testing.T) {
			s, m, c, d := setup(t)
			m.forecast = "Город, от -4 до 2 °C, переменная облачность"
			m.empty = true
			switch mode {
			case "offline":
				m.err = errors.New("unavailable")
			case "no key":
				s.Master = nil
			case "rejected":
				m.err = research.ErrRejected
			case "invalid style":
				m.style = weather.Style{Greeting: "Завтра +42", Tip: "Возьмите с собой зонт."}
			}
			got, err := s.Preview(context.Background(), c, d, true)
			if err != nil || strings.Count(got, m.forecast) != 1 || !strings.Contains(got, "утро") || !strings.Contains(got, "Шарф") || strings.Contains(got, "Интересное") || strings.Contains(got, "+42") || strings.Contains(got, "зонт") {
				t.Fatal(got, err)
			}
			if m.calls > 1 || mode == "no key" && m.calls != 0 {
				t.Fatal(m.calls)
			}
			again, _, err := s.Compose(context.Background(), c, d, nil, true)
			if err != nil || got != again {
				t.Fatal(again, err)
			}
		})
	}
}

func TestStyleOnlyDoesNotPromoteOldItems(t *testing.T) {
	s, m, c, d := setup(t)
	m.forecast = "Город, от 6 до 8 °C, дождь"
	m.empty = true
	m.style = weather.Style{Greeting: weather.Greetings()[2]}
	_, err := s.DB.Exec(`INSERT INTO research(chat,date,items) VALUES(?,?,'[{"Text":"непроверено"}]')`, c.ID, d.Format(time.DateOnly))
	if err != nil {
		t.Fatal(err)
	}
	got, e := s.Preview(context.Background(), c, d, true)
	if e != nil || !strings.Contains(got, m.style.Greeting) || !strings.Contains(got, "зонт") || strings.Contains(got, "непроверено") {
		t.Fatal(got, e)
	}
	m.empty = false
	if e = s.Prepare(context.Background(), c, d, 2); e != nil {
		t.Fatal(e)
	}
	got, _, e = s.Compose(context.Background(), c, d, nil, true)
	if e != nil || !strings.Contains(got, "Интересное") || m.calls != 2 {
		t.Fatal(got, e, m.calls)
	}
}

func TestNoForecastNoAdvice(t *testing.T) {
	s, m, c, d := setup(t)
	s.Weather = nil
	m.style = weather.Style{Greeting: weather.Greetings()[1], Tip: "Возьмите с собой зонт."}
	got, err := s.Preview(context.Background(), c, d, true)
	if err != nil || !strings.Contains(got, "утро") || strings.Contains(got, "зонт") || strings.Contains(got, "°C") || !strings.Contains(got, "Интересное") {
		t.Fatal(got, err)
	}
	m.empty = true
	got, err = s.Preview(context.Background(), c, d.AddDate(0, 0, 7), true)
	if err != nil || got != "" {
		t.Fatal(got, err)
	}
}

func TestManualDiagnosticsNoIdentifiers(t *testing.T) {
	s, m, c, d := setup(t)
	s.Master = nil
	c.Title = "PRIVATE_GROUP"
	c.City = "PRIVATE_CITY"
	m.forecast = c.City + ", от 4 до 7 °C, дождь"
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
	defer slog.SetDefault(old)
	got, e := s.Preview(context.Background(), c, d, true)
	if e != nil || !strings.Contains(got, c.City) {
		t.Fatal("missing fixture")
	}
	for _, forbidden := range []string{"PRIVATE_", "only-test", "дождь", "зонт", "chat", "actor", "user_id"} {
		if strings.Contains(log.String(), forbidden) {
			t.Error("sensitive field in diagnostics")
		}
	}
	for _, want := range []string{"ai_disabled", "Digest composition", `"advice":true`, `"findings":0`} {
		if !strings.Contains(log.String(), want) {
			t.Error("missing diagnostic", want)
		}
	}
}
