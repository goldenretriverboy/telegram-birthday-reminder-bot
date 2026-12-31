package birthdays

import (
	"errors"
	"fmt"
	"html"
	"strings"
	"time"
	"unicode/utf8"
)

type Person struct {
	Name, Username   string
	UserID           int64
	Day, Month, Year int
}

func Parse(line string) (Person, error) {
	f := strings.Fields(line)
	bad := errors.New("укажите имя до 80 символов и дату ДД.ММ или ДД.ММ.ГГГГ")
	if len(f) < 2 {
		return Person{}, bad
	}
	name, raw := strings.Join(f[:len(f)-1], " "), f[len(f)-1]
	if utf8.RuneCountInString(name) > 80 {
		return Person{}, bad
	}
	d, err := time.Parse("02.01.2006", raw)
	y := d.Year()
	if len(raw) == 5 {
		d, err = time.Parse("02.01.2006", raw+".2000")
		y = 0
	} else if y == 0 {
		return Person{}, bad
	}
	if err != nil {
		return Person{}, bad
	}
	p := Person{Name: name, Day: d.Day(), Month: int(d.Month()), Year: y}
	if strings.HasPrefix(name, "@") {
		p.Username = strings.TrimPrefix(name, "@")
	}
	return p, nil
}

func (p Person) Date() string {
	s := fmt.Sprintf("%02d.%02d", p.Day, p.Month)
	if p.Year > 0 {
		s += fmt.Sprintf(".%04d", p.Year)
	}
	return s
}

func (p Person) Next(now time.Time) time.Time {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	for y := max(p.Year, today.Year()); ; y++ {
		d := time.Date(y, time.Month(p.Month), p.Day, 0, 0, 0, 0, today.Location())
		if p.Month == 2 && d.Month() == time.March {
			d = d.AddDate(0, 0, -1)
		}
		if !d.Before(today) {
			return d
		}
	}
}

func SameDay(a, b time.Time) bool { return a.Year() == b.Year() && a.YearDay() == b.YearDay() }
func Weekend(d time.Time) bool    { return d.Weekday() == time.Saturday || d.Weekday() == time.Sunday }

func (p Person) Remind(d time.Time) bool {
	next := p.Next(d)
	for _, n := range []int{7, 1} {
		when := next.AddDate(0, 0, -n)
		for Weekend(when) {
			when = when.AddDate(0, 0, -1)
		}
		if SameDay(d, when) {
			return true
		}
	}
	return false
}

func (p Person) Mention() string {
	name := html.EscapeString(p.Name)
	if p.UserID > 0 {
		return fmt.Sprintf(`<a href="tg://user?id=%d">%s</a>`, p.UserID, name)
	}
	if p.Username != "" {
		return "@" + html.EscapeString(p.Username)
	}
	return name
}

func (p Person) Greeting(d time.Time) string {
	age := d.Year() - p.Year
	if p.Year > 0 && age > 0 && age%5 == 0 {
		return fmt.Sprintf("🎉 Сегодня у %s юбилей — %d! Поздравляем!", p.Mention(), age)
	}
	return "🎂 Сегодня день рождения у " + p.Mention() + " — поздравляем!"
}
