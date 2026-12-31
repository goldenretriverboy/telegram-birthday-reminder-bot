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
