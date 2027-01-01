package digest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"html"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/birthdays"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/research"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/secrets"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/store"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/weather"
)

var ErrLimit = errors.New("доступно до трёх обновлений в день")

type Generator interface {
	Generate(context.Context, string, string, research.Request) (research.Result, error)
}

// Writer is optional. Without it the opening keeps the local phrases.
type Writer interface {
	Mood(context.Context, string, string, research.MoodRequest) (weather.Mood, error)
}

type Weather interface {
	Forecast(context.Context, weather.Place, time.Time) (string, error)
}

type Service struct {
	DB      *store.DB
	Master  *secrets.Key
	Weather Weather
	AI      Generator
	Notify  func(context.Context, int64, string)
	locks   [64]sync.Mutex
}

func (s *Service) Connect(id, actor int64, key, model string) error {
	if s.Master == nil || len(key) < 8 {
		return errors.New("invalid credential")
	}
	b, e := s.Master.Seal(id, key)
	if e != nil {
		return e
	}
	_, e = s.DB.Exec("INSERT OR REPLACE INTO credentials(chat,ciphertext,suffix,model,actor) VALUES(?,?,?,?,?)", id, b, key[len(key)-4:], model, actor)
	return e
}

type daily struct {
	category, forecast, phrase string
	mood, status               string
	items                      []research.Item
	attempts                   int
}

func place(c store.Chat) weather.Place {
	return weather.Place{Name: c.City, Lat: c.Lat, Lon: c.Lon, Zone: c.Zone}
}
func locationKey(c store.Chat) string {
	raw, _ := json.Marshal(place(c))
	return string(raw)
}

func (s *Service) load(c store.Chat, date string) (daily, error) {
	var v daily
	var items string
	e := s.DB.QueryRow(`SELECT category,
 CASE WHEN forecast_place=?1 THEN forecast ELSE '' END,
 CASE WHEN forecast_place=?1 AND EXISTS(SELECT 1 FROM credentials WHERE chat=?2 AND enabled=1) THEN phrase ELSE '' END,
 CASE WHEN source_version=1 THEN items ELSE '[]' END,attempts,
 CASE WHEN EXISTS(SELECT 1 FROM credentials WHERE chat=?2 AND enabled=1) THEN mood ELSE '' END,outcome
 FROM research WHERE chat=?2 AND date=?3`, locationKey(c), c.ID, date).Scan(&v.category, &v.forecast, &v.phrase, &items, &v.attempts, &v.mood, &v.status)
	if errors.Is(e, sql.ErrNoRows) {
		return daily{}, nil
	}
	if e == nil {
		e = json.Unmarshal([]byte(items), &v.items)
	}
	return v, e
}

func (s *Service) history(id int64, d time.Time) ([]research.Item, string, error) {
	rows, e := s.DB.Query("SELECT items,category FROM research WHERE chat=? AND date>=? AND date<=? ORDER BY date DESC", id, d.AddDate(0, 0, -60).Format(time.DateOnly), d.Format(time.DateOnly))
	if e != nil {
		return nil, "", e
	}
	defer rows.Close()
	var history []research.Item
	var last string
	for rows.Next() {
		var raw, category string
		if e = rows.Scan(&raw, &category); e != nil {
			return nil, "", e
		}
		var items []research.Item
		if e = json.Unmarshal([]byte(raw), &items); e != nil {
			return nil, "", e
		}
		if last == "" {
			last = category
		}
		history = append(history, items...)
	}
	return history, last, rows.Err()
}

var weekdayNames = []string{"воскресенье", "понедельник", "вторник", "среда", "четверг", "пятница", "суббота"}

// Recent thoughts are sent back to the model so that it does not repeat itself.
func (s *Service) thoughts(id int64, date string) ([]string, error) {
	rows, e := s.DB.Query("SELECT mood FROM research WHERE chat=? AND date<? AND mood<>'' ORDER BY date DESC LIMIT 14", id, date)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var raw string
		if e = rows.Scan(&raw); e != nil {
			return nil, e
		}
		if line := weather.DecodeMood(raw, "").Line(); line != "" {
			lines = append(lines, line)
		}
	}
	return lines, rows.Err()
}

// Thoughts come twice a week, so the daily message stays short.
func thoughtDay(d time.Time) bool {
	return d.Weekday() == time.Monday || d.Weekday() == time.Friday
}

func celebrating(ps []birthdays.Person, d time.Time) (birthday, jubilee bool) {
	for _, p := range ps {
		if birthdays.SameDay(p.Next(d), d) {
			birthday = true
			jubilee = jubilee || p.Jubilee(d)
		}
	}
	return
}

// Slots 1..3 are scheduled attempts. Slot 0 is a preview, -1 a manual refresh.
func (s *Service) Prepare(ctx context.Context, c store.Chat, d time.Time, slot int) error {
	return s.prepare(ctx, c, d, slot, false)
}

// PrepareWish writes only the birthday wish for a day without a digest.
func (s *Service) PrepareWish(ctx context.Context, c store.Chat, d time.Time, slot int) error {
	return s.prepare(ctx, c, d, slot, true)
}

func (s *Service) prepare(ctx context.Context, c store.Chat, d time.Time, slot int, wishOnly bool) error {
	lock := &s.locks[c.ID%int64(len(s.locks))]
	lock.Lock()
	defer lock.Unlock()
	date := d.Format(time.DateOnly)
	v, e := s.load(c, date)
	if e != nil {
		return e
	}
	writer, _ := s.AI.(Writer)
	// The mood is written once a day and again on a manual refresh.
	needMood := writer != nil && s.Master != nil && (v.mood == "" || slot < 0)
	if slot > 0 && (v.attempts >= slot || (len(v.items) > 0 || wishOnly) && !needMood) {
		return nil
	}
	ps, e := s.DB.People(c.ID)
	if e != nil {
		return e
	}
	birthday, jubilee := celebrating(ps, d)
	if wishOnly && !birthday {
		return nil
	}
	if _, e = s.DB.Exec("INSERT OR IGNORE INTO research(chat,date) VALUES(?,?)", c.ID, date); e != nil {
		return e
	}
	if slot < 0 {
		res, e := s.DB.Exec("UPDATE research SET refreshes=refreshes+1,phrase='' WHERE chat=? AND date=? AND refreshes<3", c.ID, date)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrLimit
		}
	}
	if s.Weather != nil && !wishOnly && (v.forecast == "" || slot < 0) {
		if f, e := s.Weather.Forecast(ctx, place(c), d); e == nil && f != "" {
			if _, e = s.DB.Exec("UPDATE research SET forecast=?,forecast_place=?,phrase='' WHERE chat=? AND date=?", f, locationKey(c), c.ID, date); e != nil {
				return e
			}
			v.forecast = f
		}
	}
	if s.AI == nil || s.Master == nil {
		if slot <= 0 {
			slog.Info("Digest preparation", "manual_refresh", slot < 0, "reason", "ai_disabled")
		}
		return nil
	}
	needResearch := !wishOnly && (slot < 0 || len(v.items) == 0 && (slot > 0 || v.attempts == 0))
	if !needResearch && !needMood {
		slog.Info("Digest preparation", "manual_refresh", false, "reason", "cached_preview")
		return nil
	}
	var ciphertext []byte
	var model string
	var actor int64
	e = s.DB.QueryRow("SELECT ciphertext,model,actor FROM credentials WHERE chat=? AND enabled=1", c.ID).Scan(&ciphertext, &model, &actor)
	if errors.Is(e, sql.ErrNoRows) {
		if slot <= 0 {
			slog.Info("Digest preparation", "manual_refresh", slot < 0, "reason", "no_active_key")
		}
		return nil
	}
	if e != nil {
		return e
	}
	key, e := s.Master.Open(c.ID, ciphertext)
	if e != nil {
		return e
	}
	rejected := func() error {
		res, err := s.DB.Exec("UPDATE credentials SET enabled=0 WHERE chat=? AND ciphertext=?", c.ID, ciphertext)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 && s.Notify != nil {
			s.Notify(ctx, actor, "OpenAI отклонил ключ группы «"+html.EscapeString(c.Title)+"». Подключите новый через /setup.")
		}
		return nil
	}
	if needMood {
		exclude, e := s.thoughts(c.ID, date)
		if e != nil {
			return e
		}
		m, e := writer.Mood(ctx, key, model, research.MoodRequest{Manual: slot < 0, Date: date, Weekday: weekdayNames[d.Weekday()], Forecast: v.forecast, Exclude: exclude,
			Thought: thoughtDay(d) && !wishOnly, Birthday: birthday, Jubilee: jubilee})
		if errors.Is(e, research.ErrRejected) {
			return rejected()
		}
		// A failed attempt keeps the previous text and is retried in the next slot.
		if raw := m.Clean(v.forecast).Encode(); e == nil && raw != "" {
			if _, e = s.DB.Exec("UPDATE research SET mood=? WHERE chat=? AND date=?", raw, c.ID, date); e != nil {
				return e
			}
		}
	}
	if !needResearch {
		if slot > 0 {
			_, e = s.DB.Exec("UPDATE research SET attempts=max(attempts,?) WHERE chat=? AND date=?", slot, c.ID, date)
		}
		return e
	}
	history, previous, e := s.history(c.ID, d)
	if e != nil {
		return e
	}
	if v.category == "" {
		v.category = research.Category(previous)
	}
	if slot >= 0 {
		_, e = s.DB.Exec("UPDATE research SET attempts=?, category=?, phrase='' WHERE chat=? AND date=?", max(slot, 1), v.category, c.ID, date)
		if e != nil {
			return e
		}
	}
	result, e := s.AI.Generate(ctx, key, model, research.Request{Manual: slot < 0, Date: date, Category: v.category, Forecast: v.forecast, History: history, Monday: d.Weekday() == time.Monday})
	if errors.Is(e, research.ErrRejected) {
		return rejected()
	}
	// The outcome is kept for administrators. Older findings of the date stay in place.
	status := "ok"
	switch {
	case errors.Is(e, research.ErrEmpty) || e == nil && len(result.Items) == 0:
		status = "empty"
	case e != nil:
		status = "failed"
	}
	if _, err := s.DB.Exec("UPDATE research SET outcome=? WHERE chat=? AND date=?", status, c.ID, date); err != nil {
		return err
	}
	if e != nil {
		return nil
	}
	phrase := result.Style.Encode(v.forecast)
	if len(result.Items) == 0 {
		// Updating the style must not certify legacy items, erase verified items,
		// or consume the remaining scheduled searches.
		if phrase != "" {
			_, e = s.DB.Exec("UPDATE research SET phrase=? WHERE chat=? AND date=? AND forecast_place=? AND forecast=?", phrase, c.ID, date, locationKey(c), v.forecast)
		}
		return e
	}
	raw, e := json.Marshal(result.Items)
	if e != nil {
		return e
	}
	_, e = s.DB.Exec("UPDATE research SET items=?,source_version=1,phrase=?,category=? WHERE chat=? AND date=?", string(raw), phrase, v.category, c.ID, date)
	return e
}

func (s *Service) Preview(ctx context.Context, c store.Chat, d time.Time, fresh bool) (string, error) {
	slot := 0
	if fresh {
		slot = -1
	}
	if e := s.Prepare(ctx, c, d, slot); e != nil {
		return "", e
	}
	ps, e := s.DB.People(c.ID)
	if e != nil {
		return "", e
	}
	msg, _, e := s.Compose(ctx, c, d, ps, true)
	return msg, e
}

func Sorted(ps []birthdays.Person, d time.Time) {
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].Next(d).Before(ps[j].Next(d)) })
}

func (s *Service) Compose(ctx context.Context, c store.Chat, d time.Time, ps []birthdays.Person, full bool) (string, bool, error) {
	var parts []string
	var birthday, hasOpening bool
	v, e := s.load(c, d.Format(time.DateOnly))
	if e != nil {
		return "", false, e
	}
	cal, e := s.DB.Calendar(c)
	if e != nil {
		return "", false, e
	}
	if s.Master == nil || s.AI == nil {
		v.phrase, v.mood = "", ""
	}
	wish := weather.DecodeMood(v.mood, v.forecast).Wish
	if full {
		if v.forecast == "" && s.Weather != nil {
			if f, err := s.Weather.Forecast(ctx, place(c), d); err == nil {
				v.forecast = f
			}
		}
		mood := weather.DecodeMood(v.mood, v.forecast)
		if !thoughtDay(d) {
			mood.Thought = ""
		}
		opening := weather.OpeningWith(d, v.forecast, v.phrase, mood.Weather)
		if opening.Text != "" {
			hasOpening = true
			parts = append(parts, html.EscapeString(opening.Text))
		}
		slog.Info("Digest composition", "forecast", v.forecast != "", "custom_style", opening.Custom, "advice", opening.Advice, "note", mood.Weather != "", "thought", mood.Thought != "", "findings", len(v.items))
		if line := mood.Line(); line != "" {
			parts = append(parts, "<b>Мысль дня</b>\n"+html.EscapeString(line))
		}
		if len(v.items) > 0 {
			parts = append(parts, "<b>Интересное дня</b>\n"+research.Render(v.items[:1]))
			if d.Weekday() == time.Monday && len(v.items) > 1 {
				parts = append(parts, "<b>К началу недели</b>\n"+research.Render(v.items[1:]))
			}
		}
	}
	Sorted(ps, d)
	var soon, greetings []string
	for _, p := range ps {
		if birthdays.SameDay(p.Next(d), d) {
			birthday = true
			greetings = append(greetings, p.Greeting(d))
		} else if full && c.Reminders && p.RemindOn(d, cal.Off) {
			soon = append(soon, p.Mention()+" — "+birthdays.When(d, p.Next(d)))
		}
	}
	if birthday {
		// One wish follows all of today's greetings. It never names anyone.
		if wish != "" {
			greetings = append(greetings, html.EscapeString(wish))
		}
		parts = append(parts, strings.Join(greetings, "\n"))
	}
	if len(soon) > 0 {
		title := "Скоро день рождения"
		if len(soon) > 1 {
			title = "Скоро дни рождения"
		}
		parts = append(parts, "<b>"+title+"</b>\n"+strings.Join(soon, "\n"))
	}
	// A missing forecast must not suppress a greeting or create an empty broadcast.
	if full && !hasOpening && len(parts) > 0 {
		parts = append([]string{html.EscapeString(weather.DailyGreeting(d))}, parts...)
	}
	return strings.Join(parts, "\n\n"), birthday, nil
}

// Diagnosis explains to an administrator what is missing from today's digest and why.
func (s *Service) Diagnosis(c store.Chat, d time.Time) string {
	var notes []string
	if cal, e := s.DB.Calendar(c); e == nil && cal.Off(d) {
		notes = append(notes, "Сегодня "+cal.Name(d)+". Плановой сводки нет, поздравления с днём рождения приходят.")
	}
	var enabled bool
	key := s.DB.QueryRow("SELECT enabled FROM credentials WHERE chat=?", c.ID).Scan(&enabled)
	v, e := s.load(c, d.Format(time.DateOnly))
	switch {
	case e != nil:
		return ""
	case s.Master == nil || s.AI == nil:
		notes = append(notes, "ИИ отключён на сервере, не задан MASTER_KEY. Работают погода, дни рождения и напоминания.")
	case key != nil:
		notes = append(notes, "Ключ OpenAI не подключён, поэтому нет новости дня, живого текста о погоде и пожеланий. Подключить — /setup.")
	case !enabled:
		notes = append(notes, "OpenAI отклонил ключ группы. Подключите новый через /setup.")
	default:
		if len(v.items) == 0 {
			switch v.status {
			case "empty":
				notes = append(notes, "Новости дня нет. Поиск не нашёл подходящей статьи на разрешённых сайтах. Повторить — /digest new.")
			case "failed":
				notes = append(notes, "Новости дня нет. Запрос к OpenAI завершился ошибкой или не уложился во время. Повторить — /digest new.")
			}
		}
		if _, ok := s.AI.(Writer); ok && v.mood == "" {
			notes = append(notes, "Живой текст о погоде и мысль дня не получены. Попробую снова при следующей подготовке или по /digest new.")
		}
	}
	if v.forecast == "" {
		notes = append(notes, "Прогноз Open-Meteo сейчас недоступен.")
	}
	if len(notes) == 0 {
		return ""
	}
	return "<i>Для администраторов</i>\n" + strings.Join(notes, "\n")
}

func WithBirthdayList(text string, d, end time.Time, ps []birthdays.Person) string {
	lines := []string{html.EscapeString(text)}
	Sorted(ps, d)
	for _, p := range ps {
		if date := p.Next(d); date.Before(end) {
			lines = append(lines, date.Format("02.01")+" — "+p.Mention())
		}
	}
	if len(lines) == 1 {
		return ""
	}
	return strings.Join(lines, "\n")
}
