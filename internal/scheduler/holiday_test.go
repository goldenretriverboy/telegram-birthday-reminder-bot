package scheduler

import (
	"context"
	"strings"
	"testing"
)

// 8 March 2027 is a Monday and a public holiday.
func TestHolidayHasNoDigest(t *testing.T) {
	s, out, _ := fixture(t, "А 08.03", "Б 09.03")
	ctx := context.Background()
	s.Tick(ctx, stamp("2027-03-05 04:00"))
	if len(out.messages) != 1 || !strings.Contains(out.messages[0], "А — в понедельник, 8 марта (через 3 дня)") || !strings.Contains(out.messages[0], "Б — во вторник, 9 марта (через 4 дня)") {
		t.Fatal(out.messages)
	}
	s.Tick(ctx, stamp("2027-03-08 04:00"))
	if len(out.messages) != 2 || out.messages[1] != "Сегодня день рождения празднует А — поздравляем!" || out.pinned == 0 {
		t.Fatal(out.messages)
	}
	s.Tick(ctx, stamp("2027-03-09 04:00"))
	if len(out.messages) != 3 || strings.Contains(out.messages[2], "Скоро") || !strings.Contains(out.messages[2], "празднует Б") {
		t.Fatal(out.messages)
	}
}

func TestManualWorkingDay(t *testing.T) {
	s, out, c := fixture(t, "А 08.03", "Б 09.03")
	working := false
	if e := s.DB.SetDay(c.ID, "2027-03-08", &working); e != nil {
		t.Fatal(e)
	}
	s.Tick(context.Background(), stamp("2027-03-08 04:00"))
	if len(out.messages) != 1 || !strings.Contains(out.messages[0], "Б — завтра, во вторник, 9 марта") || !strings.Contains(out.messages[0], "празднует А") {
		t.Fatal(out.messages)
	}
	s2, out2, c2 := fixture(t, "Б 12.03")
	off := true
	if e := s2.DB.SetDay(c2.ID, "2027-03-11", &off); e != nil {
		t.Fatal(e)
	}
	// Thursday is a manual day off, so the notice for Friday comes on Wednesday.
	for _, at := range []string{"2027-03-10 04:00", "2027-03-11 04:00"} {
		s2.Tick(context.Background(), stamp(at))
	}
	if len(out2.messages) != 1 || !strings.Contains(out2.messages[0], "Б — в пятницу, 12 марта (через 2 дня)") {
		t.Fatal(out2.messages)
	}
}
