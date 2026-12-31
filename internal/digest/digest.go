package digest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"html"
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
	items                      []research.Item
	attempts                   int
}

func (s *Service) load(id int64, date string) (daily, error) {
	var v daily
	var items string
	e := s.DB.QueryRow("SELECT category,forecast,phrase,items,attempts FROM research WHERE chat=? AND date=?", id, date).Scan(&v.category, &v.forecast, &v.phrase, &items, &v.attempts)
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

// Slots 1..3 are scheduled attempts. Slot 0 is a preview, -1 a manual refresh.
func (s *Service) Prepare(ctx context.Context, c store.Chat, d time.Time, slot int) error {
	lock := &s.locks[c.ID%int64(len(s.locks))]
	lock.Lock()
	defer lock.Unlock()
	date := d.Format(time.DateOnly)
	v, e := s.load(c.ID, date)
	if e != nil {
		return e
	}
	if slot > 0 && (v.attempts >= slot || len(v.items) > 0) {
		return nil
	}
	if _, e = s.DB.Exec("INSERT OR IGNORE INTO research(chat,date) VALUES(?,?)", c.ID, date); e != nil {
		return e
	}
	if slot < 0 {
		res, e := s.DB.Exec("UPDATE research SET refreshes=refreshes+1 WHERE chat=? AND date=? AND refreshes<3", c.ID, date)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrLimit
		}
	}
	if s.Weather != nil && (v.forecast == "" || slot < 0) {
		p := weather.Place{Name: c.City, Lat: c.Lat, Lon: c.Lon, Zone: c.Zone}
		if f, e := s.Weather.Forecast(ctx, p, d); e == nil && f != "" {
			if _, e = s.DB.Exec("UPDATE research SET forecast=?,phrase='' WHERE chat=? AND date=?", f, c.ID, date); e != nil {
				return e
			}
			v.forecast = f
		}
	}
	if s.AI == nil || s.Master == nil || slot == 0 && (v.attempts > 0 || len(v.items) > 0) {
		return nil
	}
	var ciphertext []byte
	var model string
	var actor int64
	e = s.DB.QueryRow("SELECT ciphertext,model,actor FROM credentials WHERE chat=? AND enabled=1", c.ID).Scan(&ciphertext, &model, &actor)
	if errors.Is(e, sql.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	key, e := s.Master.Open(c.ID, ciphertext)
	if e != nil {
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
		_, e = s.DB.Exec("UPDATE research SET attempts=?, category=? WHERE chat=? AND date=?", max(slot, 1), v.category, c.ID, date)
		if e != nil {
			return e
		}
	}
	result, e := s.AI.Generate(ctx, key, model, research.Request{Date: date, Category: v.category, Forecast: v.forecast, History: history, Monday: d.Weekday() == time.Monday})
	if errors.Is(e, research.ErrRejected) {
		res, err := s.DB.Exec("UPDATE credentials SET enabled=0 WHERE chat=? AND ciphertext=?", c.ID, ciphertext)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 && s.Notify != nil {
			s.Notify(ctx, actor, "OpenAI отклонил ключ группы «"+html.EscapeString(c.Title)+"». Подключите новый через /setup.")
		}
		return nil
	}
	if e != nil || len(result.Items) == 0 {
		return nil
	}
	raw, e := json.Marshal(result.Items)
	if e != nil {
		return e
	}
	_, e = s.DB.Exec("UPDATE research SET items=?,phrase=?,category=? WHERE chat=? AND date=?", string(raw), result.Weather, v.category, c.ID, date)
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
	var birthday bool
	if full {
		v, e := s.load(c.ID, d.Format(time.DateOnly))
		if e != nil {
			return "", false, e
		}
		if v.forecast == "" && s.Weather != nil {
			v.forecast, _ = s.Weather.Forecast(ctx, weather.Place{Name: c.City, Lat: c.Lat, Lon: c.Lon, Zone: c.Zone}, d)
		}
		if v.forecast != "" {
			text := v.forecast
			if v.phrase != "" {
				text = v.phrase
			}
			parts = append(parts, "Всем привет! ☀️ "+html.EscapeString(text))
		}
		if len(v.items) > 0 {
			parts = append(parts, "<b>Интересное дня</b>\n"+research.Render(v.items[:1]))
			if d.Weekday() == time.Monday && len(v.items) > 1 {
				parts = append(parts, "<b>За выходные</b>\n"+research.Render(v.items[1:]))
			}
		} else if v.attempts >= 3 && len(parts) > 0 {
			parts = append(parts, "Интересное сегодня не подгрузилось")
		}
	}
	Sorted(ps, d)
	for _, p := range ps {
		if birthdays.SameDay(p.Next(d), d) {
			birthday = true
			parts = append(parts, p.Greeting(d))
		} else if full && c.Reminders && p.Remind(d) {
			parts = append(parts, "Скоро день рождения у "+p.Mention()+" — "+p.Next(d).Format("02.01"))
		}
	}
	return strings.Join(parts, "\n\n"), birthday, nil
}

func Collection(c store.Chat, d time.Time, ps []birthdays.Person) string {
	lines := []string{html.EscapeString(c.Collection)}
	Sorted(ps, d)
	end := time.Date(d.Year(), d.Month()+1, 10, 0, 0, 0, 0, d.Location())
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
