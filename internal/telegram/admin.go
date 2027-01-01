package telegram

import (
	"context"
	"crypto/rand"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/digest"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/store"
)

type button = models.InlineKeyboardButton

func key(text, data string) button     { return button{Text: text, CallbackData: data} }
func action(s string, id int64) string { return fmt.Sprintf("%s:%d", s, id) }
func (h *Handler) menu(ctx context.Context, to int64, text string, rows ...[]button) {
	if _, e := h.API.Post(ctx, to, text, models.InlineKeyboardMarkup{InlineKeyboard: rows}); e != nil {
		h.say(ctx, to, problem)
	}
}

func (h *Handler) settings(ctx context.Context, c store.Chat) {
	status := "не подключён"
	var suffix string
	var enabled bool
	if h.Digest.Master == nil {
		status = "ИИ отключён на сервере"
	} else if h.DB.QueryRow("SELECT suffix,enabled FROM credentials WHERE chat=?", c.ID).Scan(&suffix, &enabled) == nil {
		status = "••••" + html.EscapeString(suffix)
		if !enabled {
			status += " (отключён)"
		}
	}
	flag := func(v bool) string {
		if v {
			return "вкл"
		}
		return "выкл"
	}
	summary := fmt.Sprintf("<b>%s</b> · %s\nСводка в %02d:%02d\nНапоминание группы — %s\nКлюч OpenAI — %s", html.EscapeString(c.City), html.EscapeString(c.Zone), c.Minute/60, c.Minute%60, reminderStatus(c), status)
	summary += "\nПраздники Казахстана — " + flag(c.Holidays)
	loc, err := time.LoadLocation(c.Zone)
	if err == nil {
		summary += daysOff(h.DB, c, time.Now().In(loc))
		var status string
		if h.DB.QueryRow("SELECT status FROM outbox WHERE chat=? AND date=? AND kind='daily'", c.ID, time.Now().In(loc).Format(time.DateOnly)).Scan(&status) == nil && status == "sent" {
			summary += "\nСегодня плановое сообщение уже отправлено. Смена времени не повторит его."
		}
	}
	h.menu(ctx, c.TG, summary,
		[]button{key("Время сводки", "time"), key("Город", "city")},
		[]button{key("Заранее о днях рождения · "+flag(c.Reminders), "reminders")},
		[]button{key("Напоминание группы", "reminder")},
		[]button{key("Праздники · "+flag(c.Holidays), "holidays"), key("Выходные дни", "dayoff")},
		[]button{key("Закрепление · "+flag(c.Pin), "pin"), key("Ключ OpenAI", "setup")})
}

const dayPrompt = `Какой день поправить? Ответьте одной строкой.

<code>выходной 27.05.2027</code> — сводки не будет, например Курбан-айт или перенос
<code>рабочий 03.07.2027</code> — рабочая суббота или отменённый праздник
<code>убрать 27.05.2027</code> — вернуть день как в календаре`

// daysOff lists the nearest holidays and manual days, so the calendar can be checked at a glance.
func daysOff(db *store.DB, c store.Chat, now time.Time) string {
	cal, e := db.Calendar(c)
	if e != nil {
		return ""
	}
	list := cal.Upcoming(now, 120)
	if len(list) == 0 {
		return ""
	}
	if len(list) > 6 {
		list = list[:6]
	}
	text := "\nБлижайшие особые дни"
	for _, d := range list {
		text += "\n" + d.Date.Format("02.01.2006") + " — " + d.Name
	}
	return text
}

// parseDay reads «выходной|рабочий|убрать ДД.ММ.ГГГГ». Without a year the nearest such date is meant.
func parseDay(arg string, now time.Time) (string, *bool, bool) {
	f := strings.Fields(strings.ToLower(arg))
	if len(f) != 2 {
		return "", nil, false
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	d, e := time.Parse("02.01.2006", f[1])
	if e != nil {
		if d, e = time.Parse("02.01.2006", f[1]+"."+strconv.Itoa(now.Year())); e != nil {
			return "", nil, false
		}
		if d.Before(today) {
			d = d.AddDate(1, 0, 0)
		}
	}
	if d.Before(today) || d.After(today.AddDate(2, 0, 0)) {
		return "", nil, false
	}
	var off *bool
	switch f[0] {
	case "выходной":
		off = new(bool)
		*off = true
	case "рабочий":
		off = new(bool)
	case "убрать":
	default:
		return "", nil, false
	}
	return d.Format(time.DateOnly), off, true
}

func (h *Handler) admin(ctx context.Context, c store.Chat, user int64, cmd, arg string, now time.Time) {
	say := func(s string) { h.say(ctx, c.TG, s) }
	switch cmd {
	case "/settings":
		h.settings(ctx, c)
		return
	case "/digest":
		if arg != "" && arg != "new" {
			say("Используйте /digest или /digest new.")
			return
		}
		msg, e := h.Digest.Preview(ctx, c, now, arg == "new")
		if e == digest.ErrLimit {
			say(e.Error())
			return
		}
		if e != nil {
			say(problem)
			return
		}
		if msg == "" {
			msg = "На сегодня нет данных для сводки."
		}
		// The note explains what is missing. It is never part of a scheduled message.
		if note := h.Digest.Diagnosis(c, now); note != "" {
			msg += "\n\n" + note
		}
		if active, e := h.DB.ByID(c.ID); e == nil && active.State == "active" {
			h.say(ctx, active.TG, msg)
		}
		return
	case "/forget", "/setup":
		token := rand.Text()
		if cmd == "/setup" && h.Digest.Master == nil {
			say("Подключение ИИ отключено на сервере.")
			return
		}
		if e := h.DB.PutDialog(c.ID, user, token, cmd, now); e != nil {
			say(problem)
			return
		}
		if cmd == "/forget" {
			h.menu(ctx, c.TG, "Удалить список, настройки и ключ этой группы? Подтверждение действует 10 минут.", []button{key("Удалить всё", "forget:"+token)})
		} else {
			h.menu(ctx, c.TG, "Ключ вводится только в личном чате. Ссылка для автора команды действует 10 минут.", []button{{Text: "Открыть личный чат", URL: "https://t.me/" + h.Username + "?start=" + token}})
		}
		return
	case "city":
		p, e := h.Weather.Find(ctx, arg)
		if e != nil {
			say("Не удалось найти город. Попробуйте уточнить название.")
			return
		}
		c.City, c.Lat, c.Lon, c.Zone = p.Name, p.Lat, p.Lon, p.Zone
	case "time":
		d, e := time.Parse("15:04", arg)
		if e != nil || len(arg) != 5 {
			say("Нужен формат ЧЧ:ММ, например 09:00.")
			return
		}
		c.Minute = d.Hour()*60 + d.Minute()
	case "reminder_text", "reminder_schedule":
		h.editReminder(ctx, c, user, cmd, arg)
		return
	case "dayoff":
		date, off, ok := parseDay(arg, now)
		if !ok {
			say("Не понял. Пример: <code>выходной 27.05.2027</code>. Дата должна быть не в прошлом и не дальше двух лет.")
			return
		}
		if e := h.DB.SetDay(c.ID, date, off); e != nil && off != nil {
			say(problem)
			return
		}
		h.settings(ctx, c)
		return
	default:
		return
	}
	if e := h.DB.Save(c); e != nil {
		say(problem)
		return
	}
	if cmd == "city" {
		if _, e := h.DB.Exec("UPDATE research SET forecast='',phrase='',mood='' WHERE chat=? AND date>=?", c.ID, now.AddDate(0, 0, -1).Format(time.DateOnly)); e != nil {
			say(problem)
			return
		}
	}
	h.settings(ctx, c)
}

func (h *Handler) Button(ctx context.Context, chat models.Chat, user int64, data string) {
	now := time.Now()
	if !h.limits.allow(user, now) {
		return
	}
	kind, arg, _ := strings.Cut(data, ":")
	if chat.Type == "private" && user == h.Owner && chat.ID == user {
		id, e := strconv.ParseInt(arg, 10, 64)
		if e != nil {
			return
		}
		state, ok := map[string]string{"allow": "active", "disable": "disabled"}[kind]
		if !ok {
			return
		}
		if e = h.DB.State(id, state, now.Truncate(time.Minute).Unix()); e != nil {
			h.say(ctx, user, "Чат недоступен.")
			return
		}
		h.say(ctx, user, "Статус обновлён. Проверить — /chats.")
		return
	}
	if !group(chat) {
		return
	}
	c, e := h.DB.Chat(chat.ID)
	if e != nil || c.State != "active" {
		return
	}
	if !h.API.Admin(ctx, c.TG, user) {
		h.say(ctx, c.TG, denied)
		return
	}
	switch kind {
	case "forget":
		id, a, e := h.DB.TakeDialog(user, arg, now)
		if e != nil || id != c.ID || a != "/forget" {
			h.say(ctx, c.TG, "Подтверждение недействительно.")
			return
		}
		if e = h.DB.Forget(id); e != nil {
			h.say(ctx, c.TG, problem)
			return
		}
		h.say(ctx, c.TG, "Данные группы удалены.")
		return
	case "setup":
		h.admin(ctx, c, user, "/setup", "", now)
		return
	case "settings":
		h.settings(ctx, c)
		return
	case "reminder", "collection", "reminder_text", "reminder_schedule", "reminder_list", "reminder_delivery", "reminder_on", "reminder_off":
		h.reminderButton(ctx, c, user, kind, now)
		return
	case "city", "time", "dayoff":
		prompt := map[string]string{"city": "Укажите город. Часовой пояс обновится вместе с ним.", "time": "Во сколько отправлять сводку? Укажите ЧЧ:ММ.", "dayoff": dayPrompt}
		h.ask(ctx, c, user, kind, prompt[kind])
		return
	case "pin":
		c.Pin = !c.Pin
	case "reminders":
		c.Reminders = !c.Reminders
	case "holidays":
		c.Holidays = !c.Holidays
	default:
		return
	}
	if e = h.DB.Save(c); e != nil {
		h.say(ctx, c.TG, problem)
		return
	}
	h.settings(ctx, c)
}

func (h *Handler) private(ctx context.Context, m *models.Message, cmd, arg string) {
	user := m.From.ID
	now := time.Now()
	say := func(s string) { h.say(ctx, user, s) }
	if cmd == "" {
		id, step, e := h.DB.TakeDialog(user, "private-key", now)
		if e != nil || step != "key" {
			if strings.HasPrefix(strings.TrimSpace(m.Text), "sk-") {
				if h.API.Delete(ctx, user, m.ID) != nil {
					say("Удалите сообщение и отзовите ключ. Активного запроса нет.")
				} else {
					say("Нет активного запроса. Используйте /setup в группе.")
				}
			}
			return
		}
		if h.API.Delete(ctx, user, m.ID) != nil {
			say("Не удалось удалить сообщение. Удалите его и отзовите ключ. Ключ не сохранён.")
			return
		}
		if !h.limits.allow(user, now) || h.Digest.Master == nil {
			return
		}
		c, e := h.DB.ByID(id)
		if e != nil || c.State != "active" || !h.API.Admin(ctx, c.TG, user) {
			say(denied)
			return
		}
		secret := strings.TrimSpace(m.Text)
		if len(secret) < 8 || len(secret) > 512 || strings.ContainsAny(secret, " \n\t\r") || h.Probe.Probe(ctx, secret, h.Model) != nil {
			say("Не удалось проверить ключ и поиск. Начните заново с /setup в группе.")
			return
		}
		c, e = h.DB.ByID(id)
		if e != nil || c.State != "active" || !h.API.Admin(ctx, c.TG, user) {
			say(denied)
			return
		}
		if e = h.Digest.Connect(id, user, secret, h.Model); e != nil {
			say(problem)
			return
		}
		say("Ключ подключён.")
		h.say(ctx, c.TG, "Ключ подключён.")
		return
	}
	if !h.limits.allow(user, now) {
		return
	}
	if cmd == "/chats" && user == h.Owner {
		cs, e := h.DB.Chats(false)
		if e != nil {
			say(problem)
			return
		}
		if len(cs) == 0 {
			say("Нет групп.")
			return
		}
		for _, c := range cs {
			h.menu(ctx, user, fmt.Sprintf("%s (%d) · %s", html.EscapeString(c.Title), c.TG, c.State), []button{key("Разрешить", action("allow", c.ID)), key("Отключить", action("disable", c.ID))})
		}
		return
	}
	if cmd == "/start" && arg != "" && h.Digest.Master != nil {
		id, step, e := h.DB.TakeDialog(user, arg, now)
		if e != nil || step != "/setup" {
			say("Ссылка недействительна. Начните заново с /setup.")
			return
		}
		c, e := h.DB.ByID(id)
		if e != nil || c.State != "active" || !h.API.Admin(ctx, c.TG, user) {
			say(denied)
			return
		}
		// One private conversation cannot safely disambiguate two concurrent setups.
		if _, _, pending := h.DB.TakeDialog(user, "private-key", now); pending == nil {
			say("Открыто два подключения. Оба отменены, чтобы не перепутать группы. Повторите /setup только в одной группе.")
			return
		}
		if e = h.DB.PutDialog(id, user, "private-key", "key", now); e != nil {
			say(problem)
			return
		}
		say("Пришлите отдельный ключ OpenAI для «" + html.EscapeString(c.Title) + "» в течение 10 минут. Я удалю сообщение и проверю ключ платным поисковым запросом. Владелец сервера технически может расшифровать ключ.")
		return
	}
	say("Добавьте меня в группу и отправьте /help. Владелец управляет группами через /chats.")
}
