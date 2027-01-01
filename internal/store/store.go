package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	_ "time/tzdata"

	_ "modernc.org/sqlite"

	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/birthdays"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/reminder"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/workdays"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/migrations"
)

type DB struct{ *sql.DB }
type Chat struct {
	ID, TG, ActiveSince      int64
	Title, State, City, Zone string
	Reminder                 reminder.Reminder
	Lat, Lon                 float64
	Minute                   int
	Reminders, Pin           bool
	Holidays                 bool
}

func Open(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err = initDB(db); err != nil {
		db.Close()
		return nil, err
	}
	return &DB{db}, nil
}

func initDB(db *sql.DB) error {
	if _, e := db.Exec("PRAGMA foreign_keys=ON; PRAGMA journal_mode=WAL; PRAGMA busy_timeout=5000; PRAGMA secure_delete=ON"); e != nil {
		return e
	}
	var v int
	if e := db.QueryRow("PRAGMA user_version").Scan(&v); e != nil {
		return e
	}
	steps := []string{migrations.Initial, migrations.Reminders, migrations.CombinedDelivery, migrations.Mood, migrations.Holidays}
	if v == len(steps) {
		return nil
	}
	if v < 0 || v > len(steps) {
		return errors.New("unsupported schema")
	}
	tx, e := db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	for _, step := range steps[v:] {
		if _, e = tx.Exec(step); e != nil {
			return e
		}
	}
	return tx.Commit()
}

const cols = `id,chat_id,title,state,city,zone,lat,lon,minute,reminders,pin,
 reminder_text,reminder_repeat,reminder_minute,reminder_enabled,reminder_birthdays,reminder_since,reminder_with_digest,active_since,holidays`

func scan(row interface{ Scan(...any) error }) (Chat, error) {
	var c Chat
	r := &c.Reminder
	e := row.Scan(&c.ID, &c.TG, &c.Title, &c.State, &c.City, &c.Zone, &c.Lat, &c.Lon, &c.Minute, &c.Reminders, &c.Pin,
		&r.Text, &r.Repeat, &r.Minute, &r.Enabled, &r.IncludeBirthdays, &r.Since, &r.WithDigest, &c.ActiveSince, &c.Holidays)
	return c, e
}

func (s *DB) Join(tg int64, title string) (Chat, error) {
	return scan(s.QueryRow(`INSERT INTO chats(chat_id,title) VALUES(?,?) ON CONFLICT(chat_id) DO UPDATE SET title=excluded.title,
 state=CASE WHEN state='removed' THEN 'pending' ELSE state END,removed_at=0 RETURNING `+cols, tg, title))
}

func (s *DB) Chat(tg int64) (Chat, error) {
	return scan(s.QueryRow("SELECT "+cols+" FROM chats WHERE chat_id=?", tg))
}

func (s *DB) ByID(id int64) (Chat, error) {
	return scan(s.QueryRow("SELECT "+cols+" FROM chats WHERE id=?", id))
}

func (s *DB) Chats(active bool) ([]Chat, error) {
	rows, e := s.Query("SELECT "+cols+" FROM chats WHERE state!='removed' AND (?=0 OR state='active') ORDER BY id", active)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var cs []Chat
	for rows.Next() {
		c, e := scan(rows)
		if e != nil {
			return nil, e
		}
		cs = append(cs, c)
	}
	return cs, rows.Err()
}

func (s *DB) State(id int64, state string, at int64) error {
	// Only an actual transition to active sets the lower bound for scheduled sends.
	return changed(s.Exec(`UPDATE chats SET state=?1,
 removed_at=CASE WHEN ?1='removed' THEN ?2 ELSE 0 END,
 active_since=CASE WHEN ?1='active' AND state!='active' THEN ?2 ELSE active_since END
 WHERE id=?3 AND state!='removed'`, state, at, id))
}

func (s *DB) Save(c Chat) error {
	return changed(s.Exec("UPDATE chats SET city=?,zone=?,lat=?,lon=?,minute=?,reminders=?,pin=?,holidays=? WHERE id=?", c.City, c.Zone, c.Lat, c.Lon, c.Minute, c.Reminders, c.Pin, c.Holidays, c.ID))
}

// Calendar combines the built-in holidays with the group's own corrections.
func (s *DB) Calendar(c Chat) (workdays.Calendar, error) {
	cal := workdays.Calendar{Holidays: c.Holidays, Manual: map[string]bool{}}
	rows, e := s.Query("SELECT date,off FROM daysoff WHERE chat=?", c.ID)
	if e != nil {
		return cal, e
	}
	defer rows.Close()
	for rows.Next() {
		var date string
		var off bool
		if e = rows.Scan(&date, &off); e != nil {
			return cal, e
		}
		cal.Manual[date] = off
	}
	return cal, rows.Err()
}

// SetDay stores a manual day off or working day. A nil value removes the correction.
func (s *DB) SetDay(id int64, date string, off *bool) error {
	if off == nil {
		return changed(s.Exec("DELETE FROM daysoff WHERE chat=? AND date=?", id, date))
	}
	_, e := s.Exec("INSERT OR REPLACE INTO daysoff(chat,date,off) VALUES(?,?,?)", id, date, *off)
	return e
}

func (s *DB) SaveReminder(id int64, r reminder.Reminder) error {
	if r.Enabled && !r.Ready() {
		return errors.New("incomplete reminder")
	}
	return changed(s.Exec(`UPDATE chats SET reminder_text=?,reminder_repeat=?,reminder_minute=?,
 reminder_enabled=?,reminder_birthdays=?,reminder_since=?,reminder_with_digest=? WHERE id=? AND state='active'`,
		r.Text, r.Repeat, r.Minute, r.Enabled, r.IncludeBirthdays, r.Since, r.WithDigest, id))
}

func (s *DB) Migrate(old, newID int64) error {
	if old == newID {
		return nil
	}
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// The new chat's membership event can precede Telegram's migration messages.
	// Only discard a pending placeholder, never an already configured chat.
	_, err = tx.Exec(`DELETE FROM chats WHERE chat_id=? AND state='pending' AND reminder_text='' AND reminder_repeat=''
 AND EXISTS (SELECT 1 FROM chats WHERE chat_id=?)
 AND NOT EXISTS (SELECT 1 FROM birthdays WHERE chat=chats.id)
 AND NOT EXISTS (SELECT 1 FROM credentials WHERE chat=chats.id)
 AND NOT EXISTS (SELECT 1 FROM dialogs WHERE chat=chats.id)
 AND NOT EXISTS (SELECT 1 FROM research WHERE chat=chats.id)
 AND NOT EXISTS (SELECT 1 FROM outbox WHERE chat=chats.id)`, newID, old)
	if err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE chats SET chat_id=? WHERE chat_id=?", newID, old); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *DB) Forget(id int64) error { return changed(s.Exec("DELETE FROM chats WHERE id=?", id)) }
func (s *DB) Purge(now time.Time) error {
	if _, e := s.Exec("DELETE FROM dialogs WHERE expires<=?", now.Unix()); e != nil {
		return e
	}
	if _, e := s.Exec("DELETE FROM chats WHERE state='removed' AND removed_at<=?", now.Add(-30*24*time.Hour).Unix()); e != nil {
		return e
	}
	cutoff := now.UTC().AddDate(0, 0, -62).Format(time.DateOnly)
	if _, e := s.Exec("DELETE FROM research WHERE date<?", cutoff); e != nil {
		return e
	}
	if _, e := s.Exec("DELETE FROM daysoff WHERE date<?", cutoff); e != nil {
		return e
	}
	_, e := s.Exec("DELETE FROM outbox WHERE date<? AND unpin IS NULL", cutoff)
	return e
}

func changed(r sql.Result, e error) error {
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil {
		return e
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *DB) PutDialog(id, actor int64, token, action string, now time.Time) error {
	_, e := s.Exec("INSERT OR REPLACE INTO dialogs VALUES(?,?,?,?,?)", id, actor, token, action, now.Add(10*time.Minute).Unix())
	return e
}

func (s *DB) TakeDialog(actor int64, token string, now time.Time) (int64, string, error) {
	var id int64
	var action string
	e := s.QueryRow("DELETE FROM dialogs WHERE actor=? AND token=? AND expires>? RETURNING chat,action", actor, token, now.Unix()).Scan(&id, &action)
	return id, action, e
}

func (s *DB) People(id int64) ([]birthdays.Person, error) {
	rows, e := s.Query("SELECT name,username,user_id,day,month,year FROM birthdays WHERE chat=? ORDER BY normalized", id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var ps []birthdays.Person
	for rows.Next() {
		var p birthdays.Person
		if e = rows.Scan(&p.Name, &p.Username, &p.UserID, &p.Day, &p.Month, &p.Year); e != nil {
			return nil, e
		}
		ps = append(ps, p)
	}
	return ps, rows.Err()
}

var ErrDuplicate = errors.New("имя уже есть, используйте /edit")

func (s *DB) Add(id int64, ps []birthdays.Person) error {
	tx, e := s.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	for _, p := range ps {
		e = changed(tx.Exec("INSERT INTO birthdays VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(chat,normalized) DO NOTHING", id, strings.ToLower(p.Name), p.Name, p.Username, p.UserID, p.Day, p.Month, p.Year))
		if errors.Is(e, sql.ErrNoRows) {
			return ErrDuplicate
		}
		if e != nil {
			return e
		}
	}
	return tx.Commit()
}

func (s *DB) Edit(id int64, p birthdays.Person) error {
	return changed(s.Exec("UPDATE birthdays SET day=?,month=?,year=? WHERE chat=? AND normalized=?", p.Day, p.Month, p.Year, id, strings.ToLower(p.Name)))
}

func (s *DB) Remove(id int64, name string) error {
	return changed(s.Exec("DELETE FROM birthdays WHERE chat=? AND normalized=?", id, strings.ToLower(strings.Join(strings.Fields(name), " "))))
}
