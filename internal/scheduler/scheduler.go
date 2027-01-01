package scheduler

import (
	"context"
	"database/sql"
	"errors"
	"html"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/digest"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/store"
)

type Sender interface {
	Send(context.Context, int64, string) (int, error)
	Pin(context.Context, int64, int) error
	Unpin(context.Context, int64, int) error
}

type Scheduler struct {
	tickMu sync.Mutex
	DB     *store.DB
	Out    Sender
	Digest *digest.Service
}

func (s *Scheduler) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		s.Tick(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Scheduler) Tick(ctx context.Context, now time.Time) {
	// One polling process owns the database. Serialize retries across overlapping ticks.
	s.tickMu.Lock()
	defer s.tickMu.Unlock()
	if e := s.DB.Purge(now); e != nil {
		slog.Warn("cleanup failed")
	}
	chats, e := s.DB.Chats(true)
	if e != nil {
		slog.Warn("chat lookup failed")
		return
	}
	var wg sync.WaitGroup
	workers := make(chan struct{}, 8)
	for _, c := range chats {
		if ctx.Err() != nil {
			break
		}
		workers <- struct{}{}
		wg.Go(func() {
			defer func() { <-workers }()
			if e := s.tickChat(ctx, c, now); e != nil {
				slog.Warn("schedule failed")
			}
		})
	}
	wg.Wait()
}

func (s *Scheduler) tickChat(ctx context.Context, c store.Chat, now time.Time) error {
	loc, e := time.LoadLocation(c.Zone)
	if e != nil {
		return e
	}
	d := now.In(loc).Truncate(time.Minute)
	date := d.Format(time.DateOnly)
	if e = s.unpin(ctx, c, date); e != nil {
		slog.Warn("unpin failed")
	}
	if _, e = s.DB.Exec("UPDATE outbox SET status='failed' WHERE chat=? AND date<? AND status='pending'", c.ID, date); e != nil {
		return e
	}
	due := time.Date(d.Year(), d.Month(), d.Day(), c.Minute/60, c.Minute%60, 0, 0, loc)
	r := c.Reminder.Effective(c.Minute)
	dailyDue := !d.Before(due) && due.Unix() >= c.ActiveSince
	reminderDue := r.Due(d)
	if dailyDue || reminderDue {
		if err := s.sendDue(ctx, c, d, due, dailyDue, reminderDue); err != nil {
			return err
		}
	}
	cal, e := s.DB.Calendar(c)
	if e != nil {
		return e
	}
	// Tomorrow's digest may be prepared before midnight today.
	for _, target := range []time.Time{due, due.AddDate(0, 0, 1)} {
		delta := target.Sub(d)
		if delta > 0 && delta <= 30*time.Minute {
			slot := 1 + int((30*time.Minute-delta)/(10*time.Minute))
			// A day off has no digest, only a wish for a birthday.
			prepare := s.Digest.Prepare
			if cal.Off(target) {
				prepare = s.Digest.PrepareWish
			}
			if e = prepare(ctx, c, target, slot); e != nil {
				slog.Warn("preparation failed")
			}
		}
	}
	return nil
}

// A combined send still owns two independent receipts. A mode/time change
// or a restart must not resend a part already delivered today.
func (s *Scheduler) sendDue(ctx context.Context, c store.Chat, d, due time.Time, dailyDue, reminderDue bool) error {
	date := d.Format(time.DateOnly)
	var dailyDone, reminderDone bool
	err := s.DB.QueryRow(`SELECT
 EXISTS(SELECT 1 FROM outbox WHERE chat=?1 AND date=?2 AND kind='daily' AND status IN ('sent','failed')),
 EXISTS(SELECT 1 FROM outbox WHERE chat=?1 AND date=?2 AND kind='reminder' AND status='sent')`, c.ID, date).Scan(&dailyDone, &reminderDone)
	if err != nil {
		return err
	}
	dailyDue = dailyDue && !dailyDone
	reminderDue = reminderDue && !reminderDone
	if !dailyDue && !reminderDue {
		return nil
	}

	r := c.Reminder
	var note string
	if reminderDue {
		note = html.EscapeString(r.Text)
		if r.IncludeBirthdays {
			ps, e := s.DB.People(c.ID)
			if e != nil {
				return e
			}
			note = digest.WithBirthdayList(r.Text, d, r.NextDate(d), ps)
		}
	}
	// An independent reminder is never held up by weather or a failed digest.
	if note != "" && !r.WithDigest {
		if e := s.deliver(ctx, c, date, delivery{note: note}); e != nil {
			slog.Warn("reminder pending")
		}
		note = ""
	}
	batch := delivery{note: note}
	if dailyDue {
		cal, e := s.DB.Calendar(c)
		if e != nil {
			return e
		}
		full := !cal.Off(d) && d.Sub(due) <= 3*time.Hour
		ps, e := s.DB.People(c.ID)
		if e != nil {
			return e
		}
		batch.daily, batch.pin, e = s.Digest.Compose(ctx, c, d, ps, full)
		if e != nil {
			// A reminder should still go out if the digest cache is unavailable.
			slog.Warn("digest composition failed")
		} else if batch.daily == "" {
			// Do not re-query the forecast on every tick of an empty morning.
			_, err = s.DB.Exec("INSERT OR IGNORE INTO outbox(chat,date,kind,status) VALUES(?,?,'daily','failed')", c.ID, date)
			if err != nil {
				return err
			}
		}
	}
	return s.deliver(ctx, c, date, batch)
}

type delivery struct {
	daily, note string
	pin         bool
}

func (s *Scheduler) deliver(ctx context.Context, c store.Chat, date string, b delivery) error {
	var texts, kinds []string
	if b.daily != "" {
		texts = append(texts, b.daily)
		kinds = append(kinds, "daily")
	}
	if b.note != "" {
		texts = append(texts, b.note)
		kinds = append(kinds, "reminder")
	}
	if len(kinds) == 0 {
		return nil
	}
	current, err := s.DB.ByID(c.ID)
	if err != nil || current.State != "active" {
		return err
	}
	if current.City != c.City || current.Lat != c.Lat || current.Lon != c.Lon || current.Zone != c.Zone || current.ActiveSince != c.ActiveSince || current.Minute != c.Minute || current.Reminder != c.Reminder {
		return nil
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, kind := range kinds {
		if _, err = tx.Exec("INSERT OR IGNORE INTO outbox(chat,date,kind) VALUES(?,?,?)", c.ID, date, kind); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	// Never hold SQLite locks across a Telegram request.
	id, err := s.Out.Send(ctx, current.TG, strings.Join(texts, "\n\n"))
	if err != nil {
		return err
	}
	// One statement commits both marks or neither, including after a retry.
	if _, err = s.DB.Exec("UPDATE outbox SET status='sent',message_id=? WHERE chat=? AND date=? AND kind IN (?,?)", id, c.ID, date, kinds[0], kinds[len(kinds)-1]); err != nil {
		return err
	}
	if b.pin && current.Pin && s.Out.Pin(ctx, current.TG, id) == nil {
		_, err = s.DB.Exec("UPDATE outbox SET unpin=date(?, '+1 day') WHERE chat=? AND date=? AND kind='daily'", date, c.ID, date)
	}
	return err
}

func (s *Scheduler) unpin(ctx context.Context, c store.Chat, date string) error {
	var id int
	e := s.DB.QueryRow("SELECT message_id FROM outbox WHERE chat=? AND unpin<=? ORDER BY date LIMIT 1", c.ID, date).Scan(&id)
	if errors.Is(e, sql.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	if e = s.Out.Unpin(ctx, c.TG, id); e != nil {
		return e
	}
	_, e = s.DB.Exec("UPDATE outbox SET unpin=NULL WHERE chat=? AND message_id=?", c.ID, id)
	return e
}
