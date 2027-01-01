// Package workdays tells working days from weekends and public holidays.
package workdays

import (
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

// Fixed public holidays of Kazakhstan. Kurban Ait follows the lunar calendar and
// extra transfers are set by a government decree, both are entered by hand.
var kazakhstan = []holiday{
	{time.January, 1, "Новый год", true}, {time.January, 2, "Новый год", true},
	{time.January, 7, "Рождество", false},
	{time.March, 8, "Международный женский день", true},
	{time.March, 21, "Наурыз", true}, {time.March, 22, "Наурыз", true}, {time.March, 23, "Наурыз", true},
	{time.May, 1, "Праздник единства народа Казахстана", true},
	{time.May, 7, "День защитника Отечества", true},
	{time.May, 9, "День Победы", true},
	{time.July, 6, "День столицы", true},
	{time.August, 30, "День Конституции", true},
	{time.October, 25, "День Республики", true},
	{time.December, 16, "День независимости", true},
}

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
			list = append(list, Day{d, "рабочий день, заданный вручную"})
		case name != "" && name != "выходной":
			list = append(list, Day{d, name})
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Date.Before(list[j].Date) })
	return list
}
