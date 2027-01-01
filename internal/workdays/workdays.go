// Package workdays tells working days from weekends and public holidays.
package workdays

import (
	"fmt"
	"sort"
	"time"
)

type holiday struct {
	month time.Month
	day   int
	name  string
	// A national holiday on a weekend moves the day off to the next working day.
	// Religious days off are not moved.
	moves bool
}

// Fixed public holidays of Kazakhstan, checked against the official list for 2027
// at https://www.gov.kz/article/33969.
var kazakhstan = []holiday{
	{time.January, 1, "Новый год", true}, {time.January, 2, "Новый год", true},
	{time.January, 7, "Рождество", false},
	{time.March, 8, "Международный женский день", true},
	{time.March, 15, "День Конституции", true},
	{time.March, 21, "Наурыз", true}, {time.March, 22, "Наурыз", true}, {time.March, 23, "Наурыз", true},
	{time.May, 1, "Праздник единства народа Казахстана", true},
	{time.May, 7, "День защитника Отечества", true},
	{time.May, 9, "День Победы", true},
	{time.July, 6, "День столицы", true},
	{time.October, 25, "День Республики", true},
	{time.December, 16, "День независимости", true},
}

// The first day of Kurban Ait follows the lunar calendar, so it is listed per year
// from the official calendar. It is a day off that is never moved from a weekend.
// A year that is not listed here needs a manual day off.
var kurbanAit = map[int]string{2027: "05-16"}

// Days off moved to make a long weekend, by date: true is a day off, false is a
// working Saturday. These are not holidays that fell on a weekend. The 2027 pairs
// come from the production calendar of the Ministry of Labour published on
// 25.12.2026, https://www.gov.kz/org/enbek/documents/details/1119065. The general
// page above does not mention them and the legal act behind them was not found,
// so they are named after their source and a group can override each date.
var moved = map[string]bool{
	"2027-07-03": false, "2027-07-05": true,
	"2027-12-11": false, "2027-12-17": true,
}

const movedOff, movedWork = "перенос выходного по календарю Минтруда", "рабочая суббота по календарю Минтруда"

// Calendar is the day-off rule of one group. Manual holds the group's own
// corrections by date: true is a day off, false is a working day.
type Calendar struct {
	Holidays bool
	Manual   map[string]bool
}

func weekend(d time.Time) bool { return d.Weekday() == time.Saturday || d.Weekday() == time.Sunday }

func date(year int, m time.Month, day int, loc *time.Location) time.Time {
	return time.Date(year, m, day, 0, 0, 0, 0, loc)
}

// public lists the holidays of a year with the days moved from weekends.
func public(year int, loc *time.Location) map[string]string {
	days := map[string]string{}
	for _, h := range kazakhstan {
		days[date(year, h.month, h.day, loc).Format(time.DateOnly)] = h.name
	}
	if day := kurbanAit[year]; day != "" {
		days[fmt.Sprintf("%04d-%s", year, day)] = "Курбан-айт"
	}
	for _, h := range kazakhstan {
		d := date(year, h.month, h.day, loc)
		if !h.moves || !weekend(d) {
			continue
		}
		next := d.AddDate(0, 0, 1)
		for weekend(next) || days[next.Format(time.DateOnly)] != "" {
			next = next.AddDate(0, 0, 1)
		}
		days[next.Format(time.DateOnly)] = h.name + ", перенос выходного"
	}
	return days
}

// Name explains a day off. It is empty on a working day.
func (c Calendar) Name(d time.Time) string {
	key := d.Format(time.DateOnly)
	if off, ok := c.Manual[key]; ok {
		if off {
			return "выходной, заданный вручную"
		}
		return ""
	}
	if c.Holidays {
		if name := public(d.Year(), d.Location())[key]; name != "" {
			return name
		}
		if off, ok := moved[key]; ok {
			if off {
				return movedOff
			}
			return ""
		}
	}
	if weekend(d) {
		return "выходной"
	}
	return ""
}

func (c Calendar) Off(d time.Time) bool { return c.Name(d) != "" }

type Day struct {
	Date time.Time
	Name string
}

// Upcoming lists days off other than ordinary weekends, and working weekends.
func (c Calendar) Upcoming(from time.Time, days int) []Day {
	var list []Day
	start := date(from.Year(), from.Month(), from.Day(), from.Location())
	for i := 0; i < days; i++ {
		d := start.AddDate(0, 0, i)
		name := c.Name(d)
		switch {
		case name == "" && weekend(d):
			label := movedWork
			if _, manual := c.Manual[d.Format(time.DateOnly)]; manual {
				label = "рабочий день, заданный вручную"
			}
			list = append(list, Day{d, label})
		case name != "" && name != "выходной":
			list = append(list, Day{d, name})
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Date.Before(list[j].Date) })
	return list
}
