package telegram

import (
	"context"
	"fmt"
	"html"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/reminder"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/store"
)

const schedulePrompt = `Когда отправлять напоминание? Ответьте одной строкой, указав период и местное время группы.

<code>каждый день 09:00</code>
<code>будни 10:30</code> — понедельник–пятница
<code>пт 17:00</code> — раз в неделю, от пн до вс
<code>15 12:00</code> — раз в месяц, число от 1 до 31
Если такого числа нет, напомню в последний день месяца.`

func reminderStatus(c store.Chat) string {
	if !c.Reminder.Enabled {
		return "выключено"
	}
	r := c.Reminder.Effective(c.Minute)
	if r.WithDigest {
		return r.Schedule.String() + " · со сводкой"
	}
	return r.Schedule.String() + " · отдельно"
}

func (h *Handler) reminderMenu(ctx context.Context, c store.Chat) {
	r := c.Reminder
	text := html.EscapeString(r.Text)
	if text == "" {
		text = "не задан"
	}
	status := "выключено"
	if r.Enabled {
		status = "включено"
	}
	mode := "Только текст"
	if r.IncludeBirthdays {
		mode = "Текст и именинники"
	}
	delivery := "Отдельно"
	if r.WithDigest {
		delivery = "Со сводкой"
	}
	summary := fmt.Sprintf("<b>Напоминание группы · %s</b>\nТекст — %s\nРасписание — %s (%s)\n", status, text, r.Effective(c.Minute).Schedule, html.EscapeString(c.Zone))
	if r.WithDigest {
		summary += "\nВ дни напоминания отправлю его в час сводки. Если сводки нет, напоминание придёт само."
		if r.Valid() {
			summary += fmt.Sprintf(" Для раздельного режима сохранено %02d:%02d.", r.Minute/60, r.Minute%60)
		}
	}
	if r.IncludeBirthdays {
		summary += "\nДобавлю именинников до следующего напоминания. Если список пуст, сообщение не отправлю."
	} else {
		summary += "\nОтправлю только ваш текст, независимо от дней рождения."
	}
	rows := [][]button{
		{key("Текст", "reminder_text"), key("Расписание", "reminder_schedule")},
		{key("Формат · "+mode, "reminder_list")},
		{key("Отправка · "+delivery, "reminder_delivery")},
	}
	switch {
	case r.Enabled:
		summary += "\nПосле правок нужно снова включить напоминание."
		rows = append(rows, []button{key("Выключить", "reminder_off")})
	case r.Ready():
		summary += "\nЧтобы начать отправку, нажмите «Включить»."
		rows = append(rows, []button{key("Включить", "reminder_on")})
	default:
		summary += "\nЗадайте текст и расписание, затем включите напоминание."
	}
	rows = append(rows, []button{key("Назад к настройкам", "settings")})
	h.menu(ctx, c.TG, summary, rows...)
}

func (h *Handler) reminderButton(ctx context.Context, c store.Chat, user int64, kind string, now time.Time) {
	r := &c.Reminder
	switch kind {
	case "reminder", "collection": // Also handle keyboards sent before the upgrade.
		h.reminderMenu(ctx, c)
		return
	case "reminder_text":
		h.ask(ctx, c, user, kind, fmt.Sprintf("Ответьте текстом напоминания для группы, до %d символов.", reminder.MaxText))
		return
	case "reminder_schedule":
		prompt := schedulePrompt
		if r.WithDigest {
			prompt = fmt.Sprintf("В какие дни добавить напоминание к сводке в %02d:%02d? Ответьте: каждый день, будни, день недели (пн–вс) или число месяца (1–31). Если числа нет, выберу последний день месяца.", c.Minute/60, c.Minute%60)
		}
		h.ask(ctx, c, user, kind, prompt+"\nЧасовой пояс — "+html.EscapeString(c.Zone)+".")
		return
	case "reminder_delivery":
		r.WithDigest = !r.WithDigest
		r.Enabled = false
	case "reminder_list":
		r.IncludeBirthdays = !r.IncludeBirthdays
		r.Enabled = false
	case "reminder_on":
		if !r.Ready() || r.Enabled {
			h.reminderMenu(ctx, c)
			return
		}
		r.Enabled = true
		r.Since = now.Truncate(time.Minute).Unix()
	case "reminder_off":
		r.Enabled = false
	default:
		return
	}
	h.saveReminder(ctx, c)
}

func (h *Handler) editReminder(ctx context.Context, c store.Chat, user int64, cmd, arg string) {
	switch cmd {
	case "reminder_text":
		text := strings.TrimSpace(arg)
		if text == "" || utf8.RuneCountInString(text) > reminder.MaxText {
			h.ask(ctx, c, user, cmd, fmt.Sprintf("Ответьте непустым текстом до %d символов.", reminder.MaxText))
			return
		}
		c.Reminder.Text = text
	case "reminder_schedule":
		if c.Reminder.WithDigest {
			minute := c.Minute
			if c.Reminder.Valid() {
				minute = c.Reminder.Minute
			}
			arg = fmt.Sprintf("%s %02d:%02d", strings.TrimSpace(arg), minute/60, minute%60)
		}
		schedule, err := reminder.Parse(arg)
		if err != nil {
			if c.Reminder.WithDigest {
				h.ask(ctx, c, user, cmd, "Укажите только дни без времени. Например, будни, ср или 15.")
			} else {
				h.ask(ctx, c, user, cmd, "Не удалось разобрать расписание.\n"+schedulePrompt)
			}
			return
		}
		c.Reminder.Schedule = schedule
	default:
		return
	}
	// Editing is a draft. Never send a new text with the previous schedule by accident.
	c.Reminder.Enabled = false
	h.saveReminder(ctx, c)
}

func (h *Handler) saveReminder(ctx context.Context, c store.Chat) {
	if err := h.DB.SaveReminder(c.ID, c.Reminder); err != nil {
		h.say(ctx, c.TG, problem)
		return
	}
	h.reminderMenu(ctx, c)
}
