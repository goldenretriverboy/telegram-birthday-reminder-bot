package store

import (
	"testing"
	"time"

	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/birthdays"
)

func TestChats(t *testing.T) {
	path := t.TempDir() + "/local.db"
	s, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	a, e := s.Join(-1, "A")
	if e != nil || a.State != "pending" {
		t.Fatal(a, e)
	}
	b, _ := s.Join(-2, "B")
	if e = s.State(a.ID, "active", 0); e != nil {
		t.Fatal(e)
	}
	p, _ := birthdays.Parse("Робот А 01.01")
	if e = s.Add(a.ID, []birthdays.Person{p}); e != nil {
		t.Fatal(e)
	}
	q, _ := birthdays.Parse("робот а 02.02")
	r, _ := birthdays.Parse("Робот Б 03.03")
	if s.Add(a.ID, []birthdays.Person{r, q}) == nil {
		t.Fatal("duplicate")
	}
	if e = s.Migrate(-1, -100); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s, e = Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	a2, e := s.Chat(-100)
	if e != nil || a2.ID != a.ID || a2.State != "active" || a2.Zone != "Asia/Almaty" {
		t.Fatal(a2, e)
	}
	ps, e := s.People(a.ID)
	if e != nil || len(ps) != 1 {
		t.Fatal(ps, e)
	}
	ps, e = s.People(b.ID)
	if e != nil || len(ps) != 0 {
		t.Fatal(ps, e)
	}
	if e = s.State(a.ID, "removed", 100); e != nil {
		t.Fatal(e)
	}
	if e = s.Purge(time.Unix(100, 0).Add(30 * 24 * time.Hour)); e != nil {
		t.Fatal(e)
	}
	ps, _ = s.People(a.ID)
	if len(ps) != 0 {
		t.Fatal("not purged")
	}
	if _, e = s.Chat(-2); e != nil {
		t.Fatal(e)
	}
}

func TestDialogs(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, _ := s.Join(-1, "A")
	now := time.Now()
	if err = s.PutDialog(c.ID, 2, "link", "start", now); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.TakeDialog(3, "link", now); err == nil {
		t.Fatal("wrong user")
	}
	if id, action, err := s.TakeDialog(2, "link", now); err != nil || id != c.ID || action != "start" {
		t.Fatal(id, action, err)
	}
	if _, _, err = s.TakeDialog(2, "link", now); err == nil {
		t.Fatal("replay")
	}
	s.PutDialog(c.ID, 2, "link", "start", now)
	if _, _, err = s.TakeDialog(2, "link", now.Add(10*time.Minute)); err == nil {
		t.Fatal("expired")
	}
}

func TestMigrationAfterRegistration(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, _ := s.Join(-1, "team")
	s.State(c.ID, "active", 0)
	s.Join(-100, "supergroup")
	if e := s.Migrate(-1, -100); e != nil {
		t.Fatal(e)
	}
	got, e := s.Chat(-100)
	if e != nil || got.ID != c.ID || got.State != "active" {
		t.Fatal(got, e)
	}
	if e := s.Migrate(-1, -100); e != nil {
		t.Fatal("second migration notification", e)
	}
	other, _ := s.Join(-2, "other")
	if e := s.Migrate(other.TG, -100); e == nil {
		t.Fatal("overwrote active chat")
	}
}
