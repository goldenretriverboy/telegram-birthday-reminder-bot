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
		"2027-03-15": true, "2027-03-16": false, // Constitution Day since 2027
		"2027-08-30": false, "2027-08-31": false, // the former Constitution Day is a working Monday
		"2027-03-22": true, "2027-03-23": true, "2027-03-24": true, "2027-03-25": false, // 21 March is a Sunday
		"2027-05-03": true, "2027-05-10": true, "2027-05-11": false, // 1 and 9 May fall on a weekend
		"2027-07-06": true, "2027-10-25": true, "2027-12-16": true, "2027-12-17": true, "2027-12-11": false, "2027-12-18": true, // a working Saturday for a long weekend
		"2027-07-03": false, "2027-07-04": true, "2027-07-05": true, "2027-07-07": false,
		"2026-01-09": false, "2026-01-12": false, "2026-01-10": true,
		"2028-01-07": true, "2028-01-10": false, // a religious day off is not moved from a weekend
	} {
		if c.Off(day(date)) != off {
			t.Error(date, c.Name(day(date)))
		}
	}
	plain := Calendar{}
	if plain.Off(day("2027-01-01")) || !plain.Off(day("2027-01-02")) || plain.Off(day("2027-07-05")) || !plain.Off(day("2027-07-03")) {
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
	want := []string{"01.05", "03.05", "07.05", "09.05", "10.05", "16.05", "17.05", "03.07", "05.07"}
	if len(got) != len(want) || list[7].Name != "рабочий день, заданный вручную" || list[8].Name != movedOff {
		t.Fatal(got, list)
	}
	// Each moved date can be overridden by the group, and the moved Saturday is explained.
	back := Calendar{Holidays: true, Manual: map[string]bool{"2027-07-05": false, "2027-07-03": true}}
	if back.Off(day("2027-07-05")) || !back.Off(day("2027-07-03")) || back.Off(day("2027-12-11")) {
		t.Fatal("override of a moved day")
	}
	if december := (Calendar{Holidays: true}).Upcoming(day("2027-12-10"), 10); len(december) != 3 || december[0].Name != movedWork || december[2].Name != movedOff {
		t.Fatal(december)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatal(got)
		}
	}
}

// The official calendar for 2027, https://www.gov.kz/article/33969, as updated on 30.12.2026.
func TestOfficial2027(t *testing.T) {
	c := Calendar{Holidays: true}
	official := map[string]string{
		"2027-01-01": "Новый год", "2027-01-02": "Новый год", "2027-01-04": "Новый год, перенос выходного",
		"2027-01-07": "Рождество", "2027-03-08": "Международный женский день", "2027-03-15": "День Конституции",
		"2027-03-21": "Наурыз", "2027-03-22": "Наурыз", "2027-03-23": "Наурыз", "2027-03-24": "Наурыз, перенос выходного",
		"2027-05-01": "Праздник единства народа Казахстана", "2027-05-03": "Праздник единства народа Казахстана, перенос выходного",
		"2027-05-07": "День защитника Отечества", "2027-05-09": "День Победы", "2027-05-10": "День Победы, перенос выходного",
		"2027-05-16": "Курбан-айт", "2027-07-06": "День столицы", "2027-10-25": "День Республики", "2027-12-16": "День независимости",
		// Only in the production calendar of the Ministry of Labour, https://www.gov.kz/org/enbek/documents/details/1119065.
		"2027-07-05": movedOff, "2027-12-17": movedOff, "2027-07-03": "", "2027-12-11": "",
	}
	working := 0
	for d := day("2027-01-01"); d.Year() == 2027; d = d.AddDate(0, 0, 1) {
		key := d.Format(time.DateOnly)
		name := c.Name(d)
		if want, ok := official[key]; ok {
			if name != want {
				t.Errorf("%s: %q, want %q", key, name, want)
			}
			if name == "" {
				working++
			}
			continue
		}
		if weekend(d) != (name == "выходной") || !weekend(d) && name != "" {
			t.Errorf("%s: unexpected %q", key, name)
		}
		if name == "" {
			working++
		}
	}
	// The official working time balance of a five-day week in 2027. The moved days do not change it.
	if working != 247 {
		t.Fatal("working days", working)
	}
	// Religious days off are not moved, and an unlisted year has no Kurban Ait.
	if c.Off(day("2027-05-17")) || c.Off(day("2028-05-16")) {
		t.Fatal("Kurban Ait must not move or repeat")
	}
}
