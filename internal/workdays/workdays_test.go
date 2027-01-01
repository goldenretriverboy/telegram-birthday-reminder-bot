package workdays

import (
	"testing"
	"time"
)

func day(s string) time.Time {
	d, _ := time.Parse(time.DateOnly, s)
	return d
}

func TestKazakhstan(t *testing.T) {
	c := Calendar{Holidays: true}
	for date, off := range map[string]bool{
		"2027-01-01": true, "2027-01-04": true, // 2 January is a Saturday, the day off moves to Monday
		"2027-01-05": false, "2027-01-07": true, "2027-01-08": false,
		"2027-03-08": true, "2027-03-09": false,
		"2027-03-22": true, "2027-03-23": true, "2027-03-24": true, "2027-03-25": false, // 21 March is a Sunday
		"2027-05-03": true, "2027-05-10": true, "2027-05-11": false, // 1 and 9 May fall on a weekend
		"2027-07-06": true, "2027-08-30": true, "2027-10-25": true, "2027-12-16": true, "2027-12-17": false,
		"2026-01-09": false, "2026-01-12": false, "2026-01-10": true,
		"2028-01-07": true, "2028-01-10": false, // a religious day off is not moved from a weekend
	} {
		if c.Off(day(date)) != off {
			t.Error(date, c.Name(day(date)))
		}
	}
	plain := Calendar{}
	if plain.Off(day("2027-01-01")) || !plain.Off(day("2027-01-02")) {
		t.Fatal("weekends only")
	}
}

func TestManual(t *testing.T) {
	c := Calendar{Holidays: true, Manual: map[string]bool{"2027-05-17": true, "2027-07-06": false, "2027-07-03": false}}
	if !c.Off(day("2027-05-17")) || c.Off(day("2027-07-06")) || c.Off(day("2027-07-03")) || !c.Off(day("2027-07-04")) {
		t.Fatal("manual days ignored")
	}
	list := c.Upcoming(day("2027-05-01"), 70)
	var got []string
	for _, d := range list {
		got = append(got, d.Date.Format("02.01"))
	}
	want := []string{"01.05", "03.05", "07.05", "09.05", "10.05", "17.05", "03.07"}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatal(got)
		}
	}
}
