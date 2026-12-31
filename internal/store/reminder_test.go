package store

import (
	"database/sql"
	"testing"
	"time"

	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/migrations"
)

func TestUpgradeReminder(t *testing.T) {
	path := t.TempDir() + "/v1.db"
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = old.Exec(migrations.Initial); err != nil {
		t.Fatal(err)
	}
	if _, err = old.Exec(`
 INSERT INTO chats(id,chat_id,title) VALUES(1,-1,'default');
 INSERT INTO chats(id,chat_id,title,state,minute,reminders,pin,collection) VALUES(2,-2,'custom','active',705,0,0,'Свой текст');
 INSERT INTO birthdays VALUES(2,'x','X','',0,11,1,0);
 INSERT INTO outbox(chat,date,kind,status,message_id) VALUES(2,'2026-01-10','collection','sent',52);`); err != nil {
		t.Fatal(err)
	}
	old.Close()
	for range 2 {
		db, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		a, err := db.Chat(-1)
		if err != nil || a.Reminder.Enabled || a.Reminder.Text != "" {
			t.Fatal(a, err)
		}
		b, err := db.Chat(-2)
		if err != nil {
			t.Fatal(err)
		}
		r := b.Reminder
		when := time.Date(2026, 1, 10, 11, 45, 0, 0, time.UTC)
		if b.Minute != 705 || b.Pin || b.Reminders || !r.Due(when) || !r.IncludeBirthdays || r.Text != "Свой текст" || r.NextDate(when).Day() != 10 {
			t.Fatal(b)
		}
		if ps, err := db.People(b.ID); err != nil || len(ps) != 1 {
			t.Fatal(ps, err)
		}
		var n int
		if err = db.QueryRow("SELECT message_id FROM outbox WHERE chat=? AND kind='reminder' AND status='sent'", b.ID).Scan(&n); err != nil || n != 52 {
			t.Fatal(n, err)
		}
		db.Close()
	}
}

func TestUpgradeSeparateAndCache(t *testing.T) {
	path := t.TempDir() + "/v2.db"
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(migrations.Initial + migrations.Reminders + `
 INSERT INTO chats(id,chat_id,title,state,minute,reminder_text,reminder_repeat,reminder_minute,reminder_enabled,reminder_since) VALUES(1,-1,'Test','active',600,'Планы','пт',1020,1,42);
 INSERT INTO research(chat,date,items,phrase) VALUES (1,'2026-01-02','[{}]','old');
 INSERT INTO outbox(chat,date,kind,status,message_id) VALUES (1,'2026-01-02','daily','sent',45);`)
	if err != nil {
		t.Fatal(err)
	}
	old.Close()
	for range 2 {
		db, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		c, err := db.ByID(1)
		r := c.Reminder
		if err != nil || c.ActiveSince != 0 || c.Minute != 600 || r.WithDigest || r.Minute != 1020 || r.Text != "Планы" || !r.Enabled || r.Since != 42 || r.Repeat != "пт" {
			t.Fatal(c, err)
		}
		var n int
		if err = db.QueryRow(`SELECT count(*) FROM research JOIN outbox USING(chat,date)
 WHERE source_version=0 AND items='[{}]' AND message_id=45 AND status='sent'`).Scan(&n); err != nil || n != 1 {
			t.Fatal(n, err)
		}
		db.Close()
	}
}
