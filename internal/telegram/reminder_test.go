package telegram

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
)

func findButton(m *mock, data string) string {
	kb, _ := m.buttons.(models.InlineKeyboardMarkup)
	for _, row := range kb.InlineKeyboard {
		for _, b := range row {
			if b.CallbackData == data {
				return b.Text
			}
		}
	}
	return ""
}

func response(id int, actor int64, text string) *models.Message {
	prompt := msg(-1, 42, "")
	prompt.ID = id
	prompt.From.IsBot = true
	reply := msg(-1, actor, text)
	reply.ReplyToMessage = prompt
	return reply
}

func TestGroupReminderSettings(t *testing.T) {
	h, m := testBot(t)
	ctx := context.Background()
	c, err := h.DB.Join(-1, "A")
	if err != nil {
		t.Fatal(err)
	}
	if err = h.DB.State(c.ID, "active", 0); err != nil {
		t.Fatal(err)
	}
	click := func(data string) { t.Helper(); h.Button(ctx, msg(-1, 2, "").Chat, 2, data) }
	h.Message(ctx, msg(-1, 2, "/settings"))
	if strings.Contains(m.last, "10-е") || strings.Contains(m.last, "Сбор") || findButton(m, "reminder") == "" || findButton(m, "collection") != "" {
		t.Fatal(m.last, m.buttons)
	}
	click("reminder")
	if findButton(m, "reminder_on") != "" || findButton(m, "reminder_text") == "" || findButton(m, "reminder_schedule") == "" {
		t.Fatal(m.buttons)
	}
	click("reminder_text")
	id := m.sent
	h.Message(ctx, response(id, 3, "чужой ответ"))
	h.Message(ctx, response(id, 2, "Статус <задач> & планы\nв канале"))
	if !strings.Contains(m.last, "&lt;задач&gt; &amp; планы") || findButton(m, "reminder_on") != "" {
		t.Fatal(m.last)
	}
	click("reminder_schedule")
	h.Message(ctx, response(m.sent, 2, "32 09:00"))
	if _, ok := m.buttons.(models.ForceReply); !ok {
		t.Fatal("must retry invalid schedule")
	}
	h.Message(ctx, response(m.sent, 2, "ср 16:45"))
	if findButton(m, "reminder_on") == "" || !strings.Contains(m.last, "16:45") || !strings.Contains(m.last, "Asia/Almaty") {
		t.Fatal(m.last, m.buttons)
	}
	saved, err := h.DB.Chat(-1)
	if err != nil || saved.Reminder.Enabled || saved.Minute != 540 || !saved.Reminders {
		t.Fatal(saved, err)
	}
	h.Button(ctx, msg(-1, 3, "").Chat, 3, "reminder_on")
	if !strings.Contains(m.last, "админ") {
		t.Fatal(m.last)
	}
	click("reminder_on")
	saved, err = h.DB.Chat(-1)
	if err != nil || !saved.Reminder.Enabled || saved.Reminder.Since == 0 || saved.Reminder.IncludeBirthdays || findButton(m, "reminder_off") == "" {
		t.Fatal(saved, err)
	}
	click("reminder_off")
	click("reminder_list")
	saved, err = h.DB.Chat(-1)
	if err != nil || saved.Reminder.Enabled || !saved.Reminder.IncludeBirthdays || saved.Reminder.Text != "Статус <задач> & планы\nв канале" {
		t.Fatal(saved, err)
	}
	click("reminder_on")
	click("reminder_text")
	h.Message(ctx, response(m.sent, 2, strings.Repeat("я", 701)))
	saved, _ = h.DB.Chat(-1)
	if !saved.Reminder.Enabled || !strings.Contains(m.last, "700") {
		t.Fatal(saved, m.last)
	}
	h.Message(ctx, response(m.sent, 2, "Исправлено"))
	saved, _ = h.DB.Chat(-1)
	if saved.Reminder.Enabled || saved.Reminder.Text != "Исправлено" {
		t.Fatal(saved)
	}
}

func TestReminderRequiresAdminAndCompleteSettings(t *testing.T) {
	h, m := testBot(t)
	ctx := context.Background()
	c, _ := h.DB.Join(-1, "A")
	h.DB.State(c.ID, "active", 0)
	chat := msg(-1, 2, "").Chat
	h.Button(ctx, chat, 2, "reminder_on")
	h.Button(ctx, chat, 3, "reminder_text")
	if !strings.Contains(m.last, "админ") {
		t.Fatal(m.last)
	}
	h.DB.PutDialog(c.ID, 3, replyToken(-1, 8), "reminder_text", time.Now())
	h.Message(ctx, response(8, 3, "нельзя"))
	if !strings.Contains(m.last, "админ") {
		t.Fatal(m.last)
	}
	h.Button(ctx, chat, 2, "collection")
	if findButton(m, "reminder_text") == "" {
		t.Fatal("old keyboard should open new settings")
	}
	saved, e := h.DB.Chat(-1)
	if e != nil || saved.Reminder.Enabled || saved.Reminder.Text != "" {
		t.Fatal(saved, e)
	}
}

func TestReminderTextCanStartWithSlash(t *testing.T) {
	h, m := testBot(t)
	ctx := context.Background()
	c, _ := h.DB.Join(-1, "A")
	if err := h.DB.State(c.ID, "active", 0); err != nil {
		t.Fatal(err)
	}
	h.Button(ctx, msg(-1, 2, "").Chat, 2, "reminder_text")
	text := "/list — посмотрите список перед встречей"
	h.Message(ctx, response(m.sent, 2, text))
	got, e := h.DB.Chat(-1)
	if e != nil || got.Reminder.Text != text {
		t.Fatal(got, e)
	}
}

func TestReminderDeliveryMode(t *testing.T) {
	h, m := testBot(t)
	ctx := context.Background()
	c, _ := h.DB.Join(-1, "A")
	h.DB.State(c.ID, "active", 0)
	chat := msg(-1, 2, "").Chat
	for _, a := range []string{"reminder_text", "reminder_schedule"} {
		h.Button(ctx, chat, 2, a)
		input := map[string]string{"reminder_text": "Встреча", "reminder_schedule": "пт 17:00"}
		h.Message(ctx, response(m.sent, 2, input[a]))
	}
	h.Button(ctx, chat, 2, "reminder_on")
	if findButton(m, "reminder_delivery") == "" || !strings.Contains(m.last, "17:00") {
		t.Fatal(m.last)
	}
	h.Button(ctx, chat, 3, "reminder_delivery")
	if m.last != denied {
		t.Fatal(m.last)
	}
	h.Button(ctx, chat, 2, "reminder_delivery")
	got, err := h.DB.Chat(-1)
	if err != nil || !got.Reminder.WithDigest || got.Reminder.Enabled || got.Reminder.Minute != 1020 || !strings.Contains(m.last, "09:00") {
		t.Fatal(got, m.last)
	}
	h.Button(ctx, chat, 2, "reminder_schedule")
	h.Message(ctx, response(m.sent, 2, "будни"))
	h.Button(ctx, chat, 2, "reminder_on")
	got, err = h.DB.Chat(-1)
	if err != nil || !got.Reminder.Enabled || got.Reminder.Repeat != "weekdays" || got.Reminder.Minute != 1020 || !strings.Contains(m.last, "09:00") {
		t.Fatal(got, m.last, err)
	}
	h.Button(ctx, chat, 2, "reminder_delivery")
	if !strings.Contains(m.last, "17:00") {
		t.Fatal(m.last)
	}
}
