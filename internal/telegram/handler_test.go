package telegram

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/digest"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/secrets"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/store"
)

type mock struct {
	last                  string
	buttons               models.ReplyMarkup
	deleted, probes, sent int
}

func (m *mock) Post(_ context.Context, _ int64, s string, r models.ReplyMarkup) (int, error) {
	m.last = s
	m.buttons = r
	m.sent++
	return m.sent, nil
}

func (m *mock) Admin(_ context.Context, _ int64, user int64) bool { return user == 2 }
func (m *mock) Delete(context.Context, int64, int) error          { m.deleted++; return nil }
func (m *mock) Probe(context.Context, string, string) error       { m.probes++; return nil }
func testBot(t *testing.T) (*Handler, *mock) {
	db, e := store.Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	m := &mock{}
	return &Handler{DB: db, API: m, Probe: m, Owner: 1, Username: "teambot", Self: 42, Digest: &digest.Service{DB: db, Master: &secrets.Key{}}, Model: "offline"}, m
}

func msg(chat, uid int64, text string) *models.Message {
	var typ models.ChatType = "group"
	if chat > 0 {
		typ = "private"
	}
	return &models.Message{ID: 123, Chat: models.Chat{ID: chat, Type: typ, Title: "Team"}, From: &models.User{ID: uid}, Text: text}
}

func TestControls(t *testing.T) {
	h, m := testBot(t)
	ctx := context.Background()
	for _, id := range []int64{-1, -2} {
		h.Message(ctx, msg(id, 3, "/help@teambot"))
		c, e := h.DB.Chat(id)
		if e != nil || c.State != "pending" {
			t.Fatal(c, e)
		}
		h.Message(ctx, msg(3, 3, "/chats"))
		h.Button(ctx, msg(3, 3, "").Chat, 3, "allow:1")
		if c, _ = h.DB.Chat(id); c.State == "active" {
			t.Fatal("foreign approval")
		}
		h.Message(ctx, msg(1, 1, "/chats"))
		h.Button(ctx, msg(1, 1, "").Chat, 1, action("allow", c.ID))
		h.Message(ctx, msg(id, 3, "/help"))
		if !strings.Contains(m.last, "Open-Meteo") {
			t.Fatal(m.last)
		}
	}
	h.Message(ctx, msg(-1, 3, "/add@other Пример 01.01"))
	h.Message(ctx, msg(-1, 3, "/add Участник 02.02\n@demo_robot_02 03.03"))
	h.Message(ctx, msg(-1, 3, "/edit Участник 04.04"))
	h.Message(ctx, msg(-1, 3, "/remove @demo_robot_02"))
	h.Message(ctx, msg(-1, 3, "/list"))
	if !strings.Contains(m.last, "04.04") || strings.Contains(m.last, "demo_robot_02") || strings.Contains(m.last, "Пример") {
		t.Fatal(m.last)
	}
	h.Message(ctx, msg(-2, 3, "/list"))
	if strings.Contains(m.last, "Участник") {
		t.Fatal("cross-chat read")
	}
	h.Message(ctx, msg(-1, 3, "/settings"))
	if !strings.Contains(m.last, "админ") {
		t.Fatal(m.last)
	}
	h.Button(ctx, msg(-1, 3, "").Chat, 3, "pin")
	if c, _ := h.DB.Chat(-1); !c.Pin {
		t.Fatal("non admin")
	}
	h.Button(ctx, msg(-1, 2, "").Chat, 2, "pin")
	if c, _ := h.DB.Chat(-1); c.Pin {
		t.Fatal("admin")
	}
	h.Message(ctx, msg(-1, 2, "/forget"))
	data := m.buttons.(models.InlineKeyboardMarkup).InlineKeyboard[0][0].CallbackData
	h.Button(ctx, msg(-2, 2, "").Chat, 2, data)
	if _, e := h.DB.Chat(-2); e != nil {
		t.Fatal("foreign delete")
	}
	h.Message(ctx, msg(-1, 2, "/forget"))
	data = m.buttons.(models.InlineKeyboardMarkup).InlineKeyboard[0][0].CallbackData
	h.Button(ctx, msg(-1, 2, "").Chat, 2, data)
	if _, e := h.DB.Chat(-1); e == nil {
		t.Fatal("not deleted")
	}
}

func TestPrivateSetup(t *testing.T) {
	h, m := testBot(t)
	ctx := context.Background()
	c, _ := h.DB.Join(-1, "team")
	h.DB.State(c.ID, "active", 0)
	h.Message(ctx, msg(-1, 2, "/setup"))
	link := m.buttons.(models.InlineKeyboardMarkup).InlineKeyboard[0][0].URL
	_, token, _ := strings.Cut(link, "?start=")
	h.Message(ctx, msg(3, 3, "/start "+token))
	h.Message(ctx, msg(2, 2, "/start "+token))
	h.Message(ctx, msg(2, 2, "test-only-value"))
	if m.deleted != 1 || m.probes != 1 {
		t.Fatal(m)
	}
	var b []byte
	var suffix string
	if e := h.DB.QueryRow("SELECT ciphertext,suffix FROM credentials WHERE chat=?", c.ID).Scan(&b, &suffix); e != nil || suffix != "alue" || strings.Contains(string(b), "test-only-value") {
		t.Fatal("credential", e)
	}
	h.Message(ctx, msg(2, 2, "/start "+token))
	h.Message(ctx, msg(2, 2, "other-test-value"))
	if m.probes != 1 {
		t.Fatal("link replay")
	}
}

func TestLimit(t *testing.T) {
	var l limiter
	now := time.Now()
	for i := 0; i < 20; i++ {
		if !l.allow(1, now) {
			t.Fatal(i)
		}
	}
	if l.allow(1, now) || !l.allow(2, now) || !l.allow(1, now.Add(time.Minute)) {
		t.Fatal("limit")
	}
}

func TestReplyAndRemoval(t *testing.T) {
	h, m := testBot(t)
	ctx := context.Background()
	c, _ := h.DB.Join(-10, "team")
	h.DB.State(c.ID, "active", 0)
	h.Message(ctx, msg(-10, 3, "/add"))
	prompt := msg(-10, 42, "")
	prompt.ID = m.sent
	prompt.From.IsBot = true
	data := msg(-10, 3, "Человек 05.05")
	data.ReplyToMessage = prompt
	h.Message(ctx, data)
	add := msg(-10, 3, "/add 06.06")
	add.ReplyToMessage = msg(-10, 20, "ignored")
	add.ReplyToMessage.From.FirstName = "Имя"
	h.Message(ctx, add)
	h.Message(ctx, msg(-10, 3, "/list"))
	if !strings.Contains(m.last, "Человек") || !strings.Contains(m.last, "tg://user?id=20") {
		t.Fatal(m.last)
	}
	h.Button(ctx, add.Chat, 2, "time")
	prompt.ID = m.sent
	tm := msg(-10, 2, "08:05")
	tm.ReplyToMessage = prompt
	h.Message(ctx, tm)
	if c, _ := h.DB.Chat(-10); c.Minute != 485 {
		t.Fatal(c)
	}
	h.Membership(&models.ChatMemberUpdated{Chat: add.Chat, NewChatMember: models.ChatMember{Type: models.ChatMemberTypeLeft}})
	if c, _ := h.DB.Chat(-10); c.State != "removed" {
		t.Fatal(c)
	}
	h.Membership(&models.ChatMemberUpdated{Chat: add.Chat, NewChatMember: models.ChatMember{Type: models.ChatMemberTypeMember}})
	if c, _ := h.DB.Chat(-10); c.State != "pending" {
		t.Fatal(c)
	}
}

func TestParallelSetup(t *testing.T) {
	h, m := testBot(t)
	ctx := context.Background()
	for _, tg := range []int64{-1, -2} {
		c, _ := h.DB.Join(tg, "team")
		h.DB.State(c.ID, "active", 0)
		h.Message(ctx, msg(tg, 2, "/setup"))
		link := m.buttons.(models.InlineKeyboardMarkup).InlineKeyboard[0][0].URL
		_, token, _ := strings.Cut(link, "?start=")
		h.Message(ctx, msg(2, 2, "/start "+token))
	}
	h.Message(ctx, msg(2, 2, "test-only-value"))
	var count int
	if e := h.DB.QueryRow("SELECT count(*) FROM credentials WHERE chat=2").Scan(&count); e != nil || count != 0 {
		t.Fatal("another pending setup intercepted the key")
	}
}
