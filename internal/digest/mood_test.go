package digest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/birthdays"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/research"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/weather"
)

type writer struct {
	*mock
	mood    weather.Mood
	err     error
	written int
	last    research.MoodRequest
}

func (w *writer) Mood(_ context.Context, _, _ string, r research.MoodRequest) (weather.Mood, error) {
	w.written++
	w.last = r
	return w.mood, w.err
}

const fog = "Алматы, от -11 до -4 °C, туман"

func withWriter(t *testing.T) (*Service, *writer, func(int) error, func() string) {
	s, m, c, d := setup(t)
	m.forecast = fog
	w := &writer{mock: m, mood: weather.Mood{Weather: "Туман прячет горы, зато кофе в такое утро особенно вкусный.", Thought: "Делай что можешь, с тем что имеешь.", Author: "Теодор Рузвельт"}}
	s.AI = w
	prepare := func(slot int) error { return s.Prepare(context.Background(), c, d, slot) }
	compose := func() string {
		got, _, e := s.Compose(context.Background(), c, d, nil, true)
		if e != nil {
			t.Fatal(e)
		}
		return got
	}
	return s, w, prepare, compose
}

func TestMoodWithoutFindings(t *testing.T) {
	for _, mode := range []string{"found", "empty", "offline"} {
		t.Run(mode, func(t *testing.T) {
			_, w, prepare, compose := withWriter(t)
			w.empty = mode != "found"
			if mode == "offline" {
				w.mock.err = errors.New("search failed")
			}
			for _, slot := range []int{1, 1, 2, 3} {
				if e := prepare(slot); e != nil {
					t.Fatal(e)
				}
			}
			got := compose()
			for _, want := range []string{fog + ". Туман прячет", "<b>Мысль дня</b>\n«Делай что можешь, с тем что имеешь.» — Теодор Рузвельт"} {
				if !strings.Contains(got, want) {
					t.Fatal(got)
				}
			}
			if w.written != 1 || w.last.Forecast != fog || w.last.Weekday != "понедельник" || strings.Contains(got, "Шарф") || strings.Contains(got, "Интересное") != (mode == "found") {
				t.Fatal(got, w.written, w.last)
			}
		})
	}
}

func TestMoodRetryAndLimits(t *testing.T) {
	s, w, prepare, compose := withWriter(t)
	good := w.mood
	w.err, w.mood = errors.New("timeout"), weather.Mood{}
	if e := prepare(1); e != nil {
		t.Fatal(e)
	}
	// Findings are ready, but the text is not. Only the text is requested again.
	if got := compose(); !strings.Contains(got, "Шарф") || strings.Contains(got, "Мысль дня") || !strings.Contains(got, "Интересное") {
		t.Fatal(got)
	}
	w.err, w.mood = nil, weather.Mood{Weather: "Сегодня ровно +25 и жара", Thought: "Подробности на example.com/x"}
	for _, slot := range []int{1, 2, 2} {
		if e := prepare(slot); e != nil {
			t.Fatal(e)
		}
	}
	if got := compose(); w.written != 2 || w.calls != 1 || strings.Contains(got, "+25") || strings.Contains(got, "example.com/x") {
		t.Fatal(got, w.written, w.calls)
	}
	w.mood = good
	if e := prepare(3); e != nil {
		t.Fatal(e)
	}
	if e := prepare(3); e != nil {
		t.Fatal(e)
	}
	got := compose()
	if w.written != 3 || w.calls != 1 || !strings.Contains(got, "Туман прячет") || !strings.Contains(got, "Рузвельт") {
		t.Fatal(got, w.written, w.calls)
	}
	// Yesterday's thought is sent as an exclusion the next day.
	c, _ := s.DB.Chat(-1)
	next := time.Date(2026, 1, 13, 0, 0, 0, 0, time.UTC)
	if e := s.Prepare(context.Background(), c, next, 1); e != nil || len(w.last.Exclude) != 1 || !strings.Contains(w.last.Exclude[0], "Рузвельт") || w.last.Weekday != "вторник" {
		t.Fatal(e, w.last)
	}
	s.Master = nil
	if got = compose(); strings.Contains(got, "Мысль дня") || strings.Contains(got, "Туман прячет") || !strings.Contains(got, "Шарф") {
		t.Fatal(got)
	}
}

func TestMoodRejectedKey(t *testing.T) {
	_, w, prepare, compose := withWriter(t)
	w.err = research.ErrRejected
	if e := prepare(1); e != nil || w.notified != 5 || w.calls != 0 {
		t.Fatal(e, w.notified, w.calls)
	}
	if got := compose(); strings.Contains(got, "Мысль дня") || !strings.Contains(got, fog) {
		t.Fatal(got)
	}
}

func TestUpcomingBirthdaysAreExplained(t *testing.T) {
	s, _, c, _ := setup(t)
	friday := time.Date(2027, 1, 15, 8, 0, 0, 0, time.UTC)
	var ps []birthdays.Person
	for _, line := range []string{"Еркебулан Исаев 24.01", "Сергей Гертнер 18.01", "Не Скоро 20.03", "Айгерим Новый Год 04.01"} {
		p, e := birthdays.Parse(line)
		if e != nil {
			t.Fatal(e)
		}
		ps = append(ps, p)
	}
	got, pin, e := s.Compose(context.Background(), c, friday, ps, true)
	want := "<b>Скоро дни рождения</b>\nСергей Гертнер — в понедельник, 18 января (через 3 дня)\nЕркебулан Исаев — в воскресенье, 24 января (через 9 дней)"
	if e != nil || pin || !strings.HasSuffix(got, want) || strings.Contains(got, "Не Скоро") {
		t.Fatal(got, e)
	}
	got, _, _ = s.Compose(context.Background(), c, friday.AddDate(0, 0, 7), ps, true)
	if !strings.HasSuffix(got, "<b>Скоро день рождения</b>\nЕркебулан Исаев — в воскресенье, 24 января (через 2 дня)") {
		t.Fatal(got)
	}
	// 1 January is a holiday and 4 January a moved day off. Both notices come on the last working days before them.
	for date, left := range map[string]string{"2026-12-28": "через 7 дней", "2026-12-31": "через 4 дня"} {
		d, _ := time.Parse(time.DateOnly, date)
		if got, _, _ = s.Compose(context.Background(), c, d, ps, true); !strings.HasSuffix(got, "Айгерим Новый Год — в понедельник, 4 января ("+left+")") {
			t.Fatal(date, got)
		}
	}
	for _, date := range []string{"2026-12-25", "2027-01-01", "2027-01-03"} {
		d, _ := time.Parse(time.DateOnly, date)
		if got, _, _ = s.Compose(context.Background(), c, d, ps, true); strings.Contains(got, "Айгерим") {
			t.Fatal(date, got)
		}
	}
	c.Holidays = false
	d, _ := time.Parse(time.DateOnly, "2027-01-01")
	if got, _, _ = s.Compose(context.Background(), c, d, ps, true); !strings.Contains(got, "Айгерим Новый Год — в понедельник, 4 января (через 3 дня)") {
		t.Fatal(got)
	}
}

func TestWishThoughtDaysAndDiagnosis(t *testing.T) {
	s, w, prepare, _ := withWriter(t)
	c, _ := s.DB.Chat(-1)
	monday := time.Date(2026, 1, 12, 0, 0, 0, 0, time.UTC)
	p, _ := birthdays.Parse("Сергей Гертнер 12.01.1996")
	q, _ := birthdays.Parse("Дана 12.01")
	ps := []birthdays.Person{p, q}
	if e := s.DB.Add(c.ID, ps); e != nil {
		t.Fatal(e)
	}
	w.mood.Wish = "Пусть впереди будут задачи, от которых горят глаза, и люди, с которыми легко."
	if e := prepare(1); e != nil || !w.last.Birthday || !w.last.Jubilee || !w.last.Thought {
		t.Fatal(e, w.last)
	}
	got, pin, e := s.Compose(context.Background(), c, monday, ps, true)
	want := "Сегодня юбилей празднует Сергей Гертнер — 30! Поздравляем!\nСегодня день рождения празднует Дана — поздравляем!\nПусть впереди будут задачи"
	if e != nil || !pin || !strings.Contains(got, want) || !strings.Contains(got, "Мысль дня") || strings.Count(got, "Пусть впереди") != 1 {
		t.Fatal(got, e)
	}
	if note := s.Diagnosis(c, monday); note != "" {
		t.Fatal(note)
	}
	// On Tuesday the thought is neither requested nor shown, even if the model returns it.
	tuesday := monday.AddDate(0, 0, 1)
	w.empty = true
	if e = s.Prepare(context.Background(), c, tuesday, 1); e != nil || w.last.Thought || w.last.Birthday {
		t.Fatal(e, w.last)
	}
	got, _, _ = s.Compose(context.Background(), c, tuesday, nil, true)
	if strings.Contains(got, "Мысль дня") || strings.Contains(got, "Пусть впереди") || !strings.Contains(got, "Туман прячет") {
		t.Fatal(got)
	}
	// The test search accepts Mondays only, so Tuesday reports a failed request.
	if note := s.Diagnosis(c, tuesday); !strings.Contains(note, "завершился ошибкой") || strings.Contains(note, "погоде") {
		t.Fatal(note)
	}
	next := monday.AddDate(0, 0, 7)
	if e = s.Prepare(context.Background(), c, next, 1); e != nil {
		t.Fatal(e)
	}
	if note := s.Diagnosis(c, next); !strings.Contains(note, "Поиск не нашёл") || strings.Contains(note, "погоде") {
		t.Fatal(note)
	}
	// A day off has no digest, but a birthday still gets its wish.
	saturday := time.Date(2026, 1, 17, 0, 0, 0, 0, time.UTC)
	calls := w.calls
	if e = s.PrepareWish(context.Background(), c, saturday, 1); e != nil || w.written != 3 {
		t.Fatal("no birthday, no request", e, w.written)
	}
	r, _ := birthdays.Parse("Алия 17.01")
	if e = s.DB.Add(c.ID, []birthdays.Person{r}); e != nil {
		t.Fatal(e)
	}
	for range 2 {
		if e = s.PrepareWish(context.Background(), c, saturday, 1); e != nil {
			t.Fatal(e)
		}
	}
	got, pin, e = s.Compose(context.Background(), c, saturday, []birthdays.Person{r}, false)
	if e != nil || !pin || w.written != 4 || w.calls != calls || w.last.Thought || got != "Сегодня день рождения празднует Алия — поздравляем!\nПусть впереди будут задачи, от которых горят глаза, и люди, с которыми легко." {
		t.Fatal(got, e, w.written, w.calls)
	}
	if note := s.Diagnosis(c, saturday); !strings.Contains(note, "Сегодня выходной") {
		t.Fatal(note)
	}
	for _, tc := range [][2]string{{"failed", "завершился ошибкой"}, {"rejected", "отклонил ключ"}, {"none", "не подключён"}, {"server", "MASTER_KEY"}} {
		mode, want := tc[0], tc[1]
		wednesday := monday.AddDate(0, 0, 2)
		switch mode {
		case "failed":
			w.mock.err = errors.New("timeout")
			if e = s.Prepare(context.Background(), c, wednesday, 1); e != nil {
				t.Fatal(e)
			}
		case "rejected":
			s.DB.Exec("UPDATE credentials SET enabled=0")
		case "none":
			s.DB.Exec("DELETE FROM credentials")
		case "server":
			s.Master = nil
		}
		if note := s.Diagnosis(c, wednesday); !strings.Contains(note, want) || !strings.HasPrefix(note, "<i>Для администраторов</i>") {
			t.Fatal(mode, note)
		}
	}
}
