package scheduler

import (
	"context"
	"database/sql"
	"errors"
	"html"
	"log/slog"
	"sync"
	"time"

	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/birthdays"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/digest"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/store"
)

type Sender interface {
	Send(context.Context, int64, string) (int, error)
	Pin(context.Context, int64, int) error
	Unpin(context.Context, int64, int) error
}

type Scheduler struct {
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
				slog.Warn("schedule failed", "chat", c.ID)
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
		slog.Warn("unpin failed", "chat", c.ID)
	}
	if _, e = s.DB.Exec("UPDATE outbox SET status='failed' WHERE chat=? AND date<? AND status='pending'", c.ID, date); e != nil {
		return e
	}
	// A group reminder has its own clock and may be due before today's digest.
	if r := c.Reminder; r.Due(d) {
		if err := s.deliver(ctx, c, d, "reminder", func() (string, bool, error) {
			if !r.IncludeBirthdays {
				return html.EscapeString(r.Text), false, nil
			}
			people, err := s.DB.People(c.ID)
			if err != nil {
				return "", false, err
			}
			return digest.WithBirthdayList(r.Text, d, r.NextDate(d), people), false, nil
		}); err != nil {
			slog.Warn("reminder pending", "chat", c.ID)
		}
	}
	due := time.Date(d.Year(), d.Month(), d.Day(), c.Minute/60, c.Minute%60, 0, 0, loc)
	// Tomorrow's digest may be prepared before midnight today.
	for _, target := range []time.Time{due, due.AddDate(0, 0, 1)} {
		delta := target.Sub(d)
		if delta > 0 && delta <= 30*time.Minute && !birthdays.Weekend(target) {
			slot := 1 + int((30*time.Minute-delta)/(10*time.Minute))
			if e = s.Digest.Prepare(ctx, c, target, slot); e != nil {
				slog.Warn("preparation failed", "chat", c.ID)
			}
		}
	}
	if d.Before(due) {
		return nil
	}
	full := !birthdays.Weekend(d) && d.Sub(due) <= 3*time.Hour
	// Use one key for digest and birthday-only catch-up to avoid greeting twice.
	return s.deliver(ctx, c, d, "daily", func() (string, bool, error) {
		ps, err := s.DB.People(c.ID)
		if err != nil {
			return "", false, err
		}
		return s.Digest.Compose(ctx, c, d, ps, full)
	})
}

func (s *Scheduler) deliver(ctx context.Context, c store.Chat, d time.Time, kind string, build func() (string, bool, error)) error {
	date := d.Format(time.DateOnly)
	var status string
	e := s.DB.QueryRow("SELECT status FROM outbox WHERE chat=? AND date=? AND kind=?", c.ID, date, kind).Scan(&status)
	// An empty birthday list is not a delivery. A text-only reminder may still
	// be configured for later the same day, including on migration day.
	if e == nil && (status == "sent" || (kind == "daily" && status == "failed")) {
		return nil
	}
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return e
	}
	msg, bday, e := build()
	if e != nil {
		return e
	}
	if msg == "" {
		if kind == "reminder" {
			return nil
		}
		// An empty morning should not poll the weather provider every minute.
		_, e = s.DB.Exec("INSERT OR IGNORE INTO outbox(chat,date,kind,status) VALUES(?,?,?,'failed')", c.ID, date, kind)
		return e
	}
	if _, e = s.DB.Exec("INSERT OR IGNORE INTO outbox(chat,date,kind) VALUES(?,?,?)", c.ID, date, kind); e != nil {
		return e
	}
	current, e := s.DB.ByID(c.ID)
	if e != nil || current.State != "active" {
		return e
	}
	if kind == "reminder" && (current.Reminder != c.Reminder || current.Zone != c.Zone) {
		return nil
	}
	id, e := s.Out.Send(ctx, current.TG, msg)
	if e != nil {
		return e
	}
	if _, e = s.DB.Exec("UPDATE outbox SET status='sent',message_id=? WHERE chat=? AND date=? AND kind=?", id, c.ID, date, kind); e != nil {
		return e
	}
	if bday && current.Pin && s.Out.Pin(ctx, current.TG, id) == nil {
		_, e = s.DB.Exec("UPDATE outbox SET unpin=? WHERE chat=? AND date=? AND kind=?", d.AddDate(0, 0, 1).Format(time.DateOnly), c.ID, date, kind)
	}
	return e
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
