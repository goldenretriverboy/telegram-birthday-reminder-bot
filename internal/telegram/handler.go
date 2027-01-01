package telegram

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/birthdays"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/digest"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/store"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/weather"
)

type Messenger interface {
	Post(context.Context, int64, string, models.ReplyMarkup) (int, error)
	Admin(context.Context, int64, int64) bool
	Delete(context.Context, int64, int) error
}

type Prober interface {
	Probe(context.Context, string, string) error
}

type Handler struct {
	DB              *store.DB
	Digest          *digest.Service
	API             Messenger
	Weather         weather.Client
	Probe           Prober
	Owner, Self     int64
	Username, Model string
	limits          limiter
}

type limiter struct {
	mu    sync.Mutex
	users map[int64][]time.Time
	last  time.Time
}

func (l *limiter) allow(id int64, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.users == nil {
		l.users = make(map[int64][]time.Time)
	}
	cutoff := now.Add(-time.Minute)
	if l.last.Before(cutoff) {
		for k, v := range l.users {
			if !v[len(v)-1].After(cutoff) {
				delete(l.users, k)
			}
		}
		l.last = now
	}
	v := l.users[id]
	for len(v) > 0 && !v[0].After(cutoff) {
		v = v[1:]
	}
	if len(v) >= 20 {
		return false
	}
	l.users[id] = append(v, now)
	return true
}

const help = `<b>Дни рождения</b>
/add Имя ДД.ММ или /add @логин ДД.ММ.ГГГГ
По одному человеку на строку. Ответом на сообщение — /add ДД.ММ
/edit Имя ДД.ММ — изменить дату
/remove Имя — удалить
/list — ближайшие даты

<b>Для администраторов</b>
/settings — сводка, дни рождения и напоминание группы
/digest — сводка, /digest new — обновить до трёх раз в день
/setup — подключить OpenAI в личном чате
/forget — удалить данные с подтверждением

Погода и города — <a href="https://open-meteo.com/">Open-Meteo</a>. Не отправляйте ключи в группу.`
const denied = "Только для администраторов группы."
const problem = "Не удалось выполнить команду. Попробуйте ещё раз."

func (h *Handler) say(ctx context.Context, to int64, text string) {
	if _, e := h.API.Post(ctx, to, text, nil); e != nil {
		slog.Warn("reply failed")
	}
}

func group(c models.Chat) bool { return c.Type == "group" || c.Type == "supergroup" }
func (h *Handler) Membership(u *models.ChatMemberUpdated) {
	if !group(u.Chat) {
		return
	}
	switch u.NewChatMember.Type {
	case models.ChatMemberTypeBanned, models.ChatMemberTypeLeft:
		if c, e := h.DB.Chat(u.Chat.ID); e == nil {
			if e = h.DB.State(c.ID, "removed", time.Now().Unix()); e != nil {
				slog.Warn("removal failed")
			}
		}
	default:
		if _, e := h.DB.Join(u.Chat.ID, u.Chat.Title); e != nil {
			slog.Warn("registration failed")
		}
	}
}

func (h *Handler) Message(ctx context.Context, m *models.Message) {
	tg := m.Chat.ID
	if group(m.Chat) && (m.MigrateToChatID != 0 || m.MigrateFromChatID != 0) {
		old, next := tg, m.MigrateToChatID
		if next == 0 {
			old, next = m.MigrateFromChatID, tg
		}
		if e := h.DB.Migrate(old, next); e != nil {
			slog.Warn("migration failed")
		}
		return
	}
	if m.From == nil || m.From.IsBot || m.SenderChat != nil || m.Text == "" {
		return
	}
	actor := m.From.ID
	text := strings.TrimSpace(m.Text)
	var cmd, arg string
	// A reply to the text prompt is literal, even if it starts with a bot command.
	if reply := m.ReplyToMessage; group(m.Chat) && reply != nil && reply.From != nil && reply.From.ID == h.Self {
		id, action, err := h.DB.TakeDialog(actor, replyToken(tg, reply.ID), time.Now())
		if err == nil {
			c, err := h.DB.Chat(tg)
			if err != nil || id != c.ID || c.State != "active" {
				return
			}
			cmd, arg = action, text
		}
	}
	if text == "" && cmd != "reminder_text" && cmd != "reminder_schedule" {
		return
	}
	if cmd != "reminder_text" && strings.HasPrefix(text, "/") {
		first := strings.Fields(text)[0]
		arg = strings.TrimSpace(text[len(first):])
		var target string
		cmd, target, _ = strings.Cut(first, "@")
		if target != "" && !strings.EqualFold(target, h.Username) {
			return
		}
	}
	if m.Chat.Type == "private" && actor == tg {
		h.private(ctx, m, cmd, arg)
		return
	}
	if !group(m.Chat) || cmd == "" {
		return
	}
	if !h.limits.allow(actor, time.Now()) {
		return
	}
	c, e := h.DB.Chat(tg)
	if errors.Is(e, sql.ErrNoRows) {
		c, e = h.DB.Join(tg, m.Chat.Title)
	}
	if e != nil {
		h.say(ctx, tg, problem)
		return
	}
	if c.State != "active" {
		h.say(ctx, tg, "Чат не активирован. Владелец бота управляет доступом через /chats в личке.")
		return
	}
	loc, e := time.LoadLocation(c.Zone)
	if e != nil {
		h.say(ctx, tg, problem)
		return
	}
	now := time.Now().In(loc)
	switch cmd {
	case "/help", "/start":
		h.say(ctx, tg, help)
	case "/add", "/edit", "/remove", "/list":
		h.people(ctx, c, m, cmd, arg, now)
	case "/settings", "/setup", "/forget", "/digest", "time", "city", "dayoff", "reminder_text", "reminder_schedule":
		if !h.API.Admin(ctx, tg, actor) {
			h.say(ctx, tg, denied)
			return
		}
		h.admin(ctx, c, actor, cmd, arg, now)
	}
}

func (h *Handler) people(ctx context.Context, c store.Chat, m *models.Message, cmd, arg string, now time.Time) {
	say := func(s string) { h.say(ctx, c.TG, s) }
	var e error
	switch cmd {
	case "/list":
		ps, err := h.DB.People(c.ID)
		if err != nil {
			say(problem)
			return
		}
		if len(ps) == 0 {
			say("Список пуст. Добавьте дату через /add.")
			return
		}
		digest.Sorted(ps, now)
		var lines []string
		for _, p := range ps {
			lines = append(lines, p.Date()+" — "+p.Mention())
		}
		say(strings.Join(lines, "\n"))
		return
	case "/remove":
		e = h.DB.Remove(c.ID, arg)
	case "/edit":
		p, err := birthdays.Parse(arg)
		if err != nil {
			say(err.Error())
			return
		}
		e = h.DB.Edit(c.ID, p)
	case "/add":
		if arg == "" {
			h.ask(ctx, c, m.From.ID, "/add", "Ответьте на это сообщение в формате Имя ДД.ММ или Имя ДД.ММ.ГГГГ.")
			return
		}
		var ps []birthdays.Person
		for _, line := range strings.Split(arg, "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			var user *models.User
			if len(strings.Fields(line)) == 1 && m.ReplyToMessage != nil && m.ReplyToMessage.From != nil && !m.ReplyToMessage.From.IsBot && m.ReplyToMessage.SenderChat == nil {
				user = m.ReplyToMessage.From
				line = user.FirstName + " " + user.LastName + " " + line
			}
			p, err := birthdays.Parse(line)
			if err != nil {
				say(err.Error())
				return
			}
			if user != nil {
				p.UserID = user.ID
				p.Username = user.Username
			}
			ps = append(ps, p)
		}
		e = h.DB.Add(c.ID, ps)
	}
	switch {
	case errors.Is(e, sql.ErrNoRows):
		say("Имя не найдено. Проверьте /list.")
	case errors.Is(e, store.ErrDuplicate):
		say(e.Error())
	case e != nil:
		say(problem)
	default:
		say("Готово! Проверить список — /list.")
	}
}

func replyToken(tg int64, id int) string { return fmt.Sprintf("reply:%d:%d", tg, id) }
func (h *Handler) ask(ctx context.Context, c store.Chat, user int64, a, prompt string) {
	id, e := h.API.Post(ctx, c.TG, prompt, models.ForceReply{ForceReply: true})
	if e == nil {
		e = h.DB.PutDialog(c.ID, user, replyToken(c.TG, id), a, time.Now())
	}
	if e != nil {
		h.say(ctx, c.TG, problem)
	}
}
