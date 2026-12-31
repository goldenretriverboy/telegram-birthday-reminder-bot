package telegram

import (
	"context"
	"strings"
	"unicode/utf16"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

type Client struct{ Bot *bot.Bot }

func (c Client) Admin(ctx context.Context, tg, user int64) bool {
	members, e := c.Bot.GetChatAdministrators(ctx, &bot.GetChatAdministratorsParams{ChatID: tg})
	if e != nil {
		return false
	}
	for _, m := range members {
		if m.Owner != nil && m.Owner.User != nil && m.Owner.User.ID == user || m.Administrator != nil && m.Administrator.User.ID == user {
			return true
		}
	}
	return false
}

func (c Client) Delete(ctx context.Context, tg int64, id int) error {
	_, e := c.Bot.DeleteMessage(ctx, &bot.DeleteMessageParams{ChatID: tg, MessageID: id})
	return e
}

func (c Client) Pin(ctx context.Context, tg int64, id int) error {
	_, e := c.Bot.PinChatMessage(ctx, &bot.PinChatMessageParams{ChatID: tg, MessageID: id, DisableNotification: true})
	return e
}

func (c Client) Unpin(ctx context.Context, tg int64, id int) error {
	_, e := c.Bot.UnpinChatMessage(ctx, &bot.UnpinChatMessageParams{ChatID: tg, MessageID: id})
	return e
}

func (c Client) Send(ctx context.Context, tg int64, text string) (int, error) {
	return c.Post(ctx, tg, text, nil)
}

func (c Client) Post(ctx context.Context, tg int64, text string, keyboard models.ReplyMarkup) (int, error) {
	// All generated HTML elements are confined to a single line.
	var chunks []string
	var chunk strings.Builder
	size := 0
	for _, s := range strings.SplitAfter(text, "\n") {
		n := len(utf16.Encode([]rune(s)))
		if size+n > 4000 && size != 0 {
			chunks = append(chunks, chunk.String())
			chunk.Reset()
			size = 0
		}
		chunk.WriteString(s)
		size += n
	}
	if size > 0 {
		chunks = append(chunks, chunk.String())
	}
	var id int
	for i, part := range chunks {
		params := &bot.SendMessageParams{ChatID: tg, Text: part, ParseMode: models.ParseModeHTML, LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: bot.True()}}
		if i == len(chunks)-1 {
			params.ReplyMarkup = keyboard
		}
		m, e := c.Bot.SendMessage(ctx, params)
		if e != nil {
			return 0, e
		}
		id = m.ID
	}
	return id, nil
}

func (h *Handler) Update(ctx context.Context, b *bot.Bot, u *models.Update) {
	switch {
	case u.MyChatMember != nil:
		h.Membership(u.MyChatMember)
	case u.CallbackQuery != nil:
		q := u.CallbackQuery
		_, _ = b.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{CallbackQueryID: q.ID})
		if m := q.Message.Message; m != nil {
			h.Button(ctx, m.Chat, q.From.ID, q.Data)
		}
	case u.Message != nil:
		h.Message(ctx, u.Message)
	}
}

var Commands = []models.BotCommand{
	{Command: "help", Description: "Как пользоваться ботом"},
	{Command: "add", Description: "Добавить день рождения"},
	{Command: "list", Description: "Ближайшие дни рождения"},
	{Command: "edit", Description: "Изменить дату"},
	{Command: "remove", Description: "Удалить дату"},
	{Command: "settings", Description: "Настройки группы"},
	{Command: "digest", Description: "Сводка на сегодня"},
	{Command: "setup", Description: "Подключить OpenAI"},
	{Command: "forget", Description: "Удалить данные группы"},
}
