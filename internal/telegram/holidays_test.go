package telegram

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"
)

func TestParseDay(t *testing.T) {
	now := time.Date(2027, 5, 10, 12, 0, 0, 0, time.UTC)
	for arg, want := range map[string]string{
		"выходной 27.05.2027": "2027-05-27 off", "Рабочий  03.07.2027": "2027-07-03 work", "убрать 27.05": "2027-05-27 clear",
		"выходной 01.02": "2028-02-01 off", "выходной 10.05.2027": "2027-05-10 off",
		"выходной 09.05.2027": "", "выходной 11.05.2029": "", "праздник 27.05.2027": "", "выходной": "", "выходной 31.02.2028": "", "выходной 27.05.2027 и ещё": "",
	} {
		date, off, ok := parseDay(arg, now)
		got := ""
		if ok {
			got = date + " clear"
			if off != nil {
				got = date + map[bool]string{true: " off", false: " work"}[*off]
			}
		}
		if got != want {
			t.Errorf("%q: %q", arg, got)
		}
	}
}

func TestHolidaySettingsAndDiagnosis(t *testing.T) {
	h, m := testBot(t)
	ctx := context.Background()
	h.Message(ctx, msg(-1, 3, "/help"))
	c, _ := h.DB.Chat(-1)
	h.Button(ctx, msg(1, 1, "").Chat, 1, action("allow", c.ID))
	h.Message(ctx, msg(-1, 2, "/settings"))
	if !strings.Contains(m.last, "Праздники Казахстана — вкл") {
		t.Fatal(m.last)
	}
	h.Button(ctx, msg(-1, 3, "").Chat, 3, "holidays")
	if c, _ = h.DB.Chat(-1); !c.Holidays {
		t.Fatal("non admin")
	}
	h.Button(ctx, msg(-1, 2, "").Chat, 2, "holidays")
	if c, _ = h.DB.Chat(-1); c.Holidays || !strings.Contains(m.last, "Праздники Казахстана — выкл") {
		t.Fatal(m.last)
	}
	// A working Tuesday about a month ahead, with the built-in holidays switched off.
	day := time.Now().AddDate(0, 0, 30)
	for day.Weekday() != time.Tuesday {
		day = day.AddDate(0, 0, 1)
	}
	reply := func(user int64, text string) {
		h.Button(ctx, msg(-1, 2, "").Chat, 2, "dayoff")
		if !strings.Contains(m.last, "Какой день поправить") {
			t.Fatal(m.last)
		}
		r := msg(-1, user, text)
		r.ReplyToMessage = &models.Message{ID: m.sent, From: &models.User{ID: 42}}
		h.Message(ctx, r)
	}
	count := func() (n int) {
		h.DB.QueryRow("SELECT count(*) FROM daysoff").Scan(&n)
		return
	}
	reply(2, "праздник завтра")
	if !strings.Contains(m.last, "Не понял") || count() != 0 {
		t.Fatal(m.last)
	}
	reply(3, "выходной "+day.Format("02.01.2006"))
	if count() != 0 {
		t.Fatal("foreign reply")
	}
	reply(2, "выходной "+day.Format("02.01.2006"))
	if count() != 1 || !strings.Contains(m.last, day.Format("02.01.2006")+" — выходной, заданный вручную") {
		t.Fatal(m.last)
	}
	cal, _ := h.DB.Calendar(c)
	if !cal.Off(day) || cal.Off(day.AddDate(0, 0, 1)) {
		t.Fatal("calendar")
	}
	reply(2, "убрать "+day.Format("02.01.2006"))
	if count() != 0 || strings.Contains(m.last, "заданный вручную") {
		t.Fatal(m.last)
	}
	h.Message(ctx, msg(-1, 2, "/digest"))
	if !strings.Contains(m.last, "<i>Для администраторов</i>") || !strings.Contains(m.last, "MASTER_KEY") {
		t.Fatal(m.last)
	}
}
