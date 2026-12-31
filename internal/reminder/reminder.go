// Package reminder defines a group's recurring reminder in the group's local time.
package reminder

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const MaxText = 700

type Schedule struct {
	Repeat string // daily, weekdays, a weekday code or a day of the month (1..31)
	Minute int
}

type Reminder struct {
	Schedule
	Text             string
	Enabled          bool
	IncludeBirthdays bool
	WithDigest       bool
	Since            int64 // activation time, rounded down to the minute
}

var weekdays = []string{"вс", "пн", "вт", "ср", "чт", "пт", "сб"}
var errSchedule = errors.New("нужно указать период и время ЧЧ:ММ")

func Parse(input string) (Schedule, error) {
	words := strings.Fields(strings.ToLower(input))
	if len(words) < 2 {
		return Schedule{}, errSchedule
	}
	clock := words[len(words)-1]
	t, err := time.Parse("15:04", clock)
	if err != nil || len(clock) != 5 {
		return Schedule{}, errSchedule
	}
	rule := strings.Join(words[:len(words)-1], " ")
	switch rule {
	case "ежедневно", "каждый день":
		rule = "daily"
	case "будни", "по будням":
		rule = "weekdays"
	default:
		if !slices.Contains(weekdays, rule) {
			day, err := strconv.Atoi(rule)
			if err != nil || day < 1 || day > 31 || len(rule) > 2 || strings.HasPrefix(rule, "+") {
				return Schedule{}, errSchedule
			}
			rule = strconv.Itoa(day)
		}
	}
	return Schedule{Repeat: rule, Minute: t.Hour()*60 + t.Minute()}, nil
}

func (s Schedule) Valid() bool {
	if s.Minute < 0 || s.Minute >= 1440 {
		return false
	}
	if s.Repeat == "daily" || s.Repeat == "weekdays" || slices.Contains(weekdays, s.Repeat) {
		return true
	}
	n, err := strconv.Atoi(s.Repeat)
	return err == nil && n >= 1 && n <= 31
}

func (s Schedule) String() string {
	if !s.Valid() {
		return "не задано"
	}
	var label string
	switch s.Repeat {
	case "daily":
		label = "каждый день"
	case "weekdays":
		label = "по будням"
	default:
		if slices.Contains(weekdays, s.Repeat) {
			label = "каждую неделю, " + s.Repeat
		} else {
			label = s.Repeat + "-го числа каждого месяца"
		}
	}
	return fmt.Sprintf("%s в %02d:%02d", label, s.Minute/60, s.Minute%60)
}

func (s Schedule) matches(d time.Time) bool {
	switch s.Repeat {
	case "daily":
		return true
	case "weekdays":
		return d.Weekday() != time.Saturday && d.Weekday() != time.Sunday
	default:
		if day, err := strconv.Atoi(s.Repeat); err == nil {
			last := time.Date(d.Year(), d.Month()+1, 0, 0, 0, 0, 0, d.Location()).Day()
			return d.Day() == min(day, last)
		}
		return s.Repeat == weekdays[d.Weekday()]
	}
}

// NextDate is the exclusive end of the optional birthday list.
func (s Schedule) NextDate(d time.Time) time.Time {
	if !s.Valid() {
		return time.Time{}
	}
	next := time.Date(d.Year(), d.Month(), d.Day()+1, 0, 0, 0, 0, d.Location())
	for !s.matches(next) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

// Effective borrows the digest clock without overwriting the standalone time.
func (r Reminder) Effective(digestMinute int) Reminder {
	if r.WithDigest {
		r.Minute = digestMinute
	}
	return r
}

func (r Reminder) Ready() bool {
	return r.Valid() && strings.TrimSpace(r.Text) != "" && utf8.RuneCountInString(r.Text) <= MaxText
}

func (r Reminder) Due(now time.Time) bool {
	if !r.Enabled || !r.Ready() || !r.matches(now) {
		return false
	}
	due := time.Date(now.Year(), now.Month(), now.Day(), r.Minute/60, r.Minute%60, 0, 0, now.Location())
	if due.Unix() < r.Since || now.Before(due) {
		return false
	}
	// Keep the old end-of-day catch-up for messages with a birthday list.
	return r.IncludeBirthdays || now.Sub(due) <= 3*time.Hour
}
