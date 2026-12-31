package weather

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestForecast(t *testing.T) {
	c := Client{HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		body := ""
		switch r.URL.Host {
		case "geocoding-api.open-meteo.com":
			body = `{"results":[{"name":"Алматы","latitude":43,"longitude":76,"timezone":"Asia/Almaty"}]}`
		case "api.open-meteo.com":
			if r.URL.Query().Get("start_date") != "2026-01-02" || r.URL.Query().Get("timezone") != "Asia/Almaty" || r.URL.Query().Get("temperature_unit") != "celsius" {
				t.Error(r.URL)
			}
			body = `{"daily_units":{"temperature_2m_min":"°C","temperature_2m_max":"°C"},"daily":{"time":["2026-01-02"],"temperature_2m_max":[-3.1],"temperature_2m_min":[-9.8],"weather_code":[0]}}`
		default:
			t.Fatal(r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	p, e := c.Find(context.Background(), "Алматы")
	if e != nil || p.Zone != "Asia/Almaty" {
		t.Fatal(p, e)
	}
	d, _ := time.Parse(time.DateOnly, "2026-01-02")
	f, e := c.Forecast(context.Background(), p, d)
	if e != nil || !strings.Contains(f, "-3") || !strings.Contains(f, "-10") {
		t.Fatal(f, e)
	}
}

func TestMissingOrInvalidForecast(t *testing.T) {
	for _, tc := range []struct{ day, min, max, code, want string }{
		{"2026-01-02", "1", "3", "null", "Город, от 1 до 3 °C"},
		{"2026-01-02", "1", "3", "999", "Город, от 1 до 3 °C"},
		{"2026-01-02", "1", "3", "61", "Город, от 1 до 3 °C, дождь"},
		{"2026-01-02", "4", "3", "0", ""},
		{"2026-01-02", "0", "999", "0", ""},
		{"2026-01-02", "null", "3", "0", ""},
		{"2026-01-03", "1", "3", "0", ""},
	} {
		c := Client{HTTP: &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
			body := `{"daily_units":{"temperature_2m_min":"°C","temperature_2m_max":"°C"},"daily":{"time":["` + tc.day + `"],"temperature_2m_min":[` + tc.min + `],"temperature_2m_max":[` + tc.max + `],"weather_code":[` + tc.code + `]}}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}}
		d, _ := time.Parse(time.DateOnly, "2026-01-02")
		got, err := c.Forecast(context.Background(), Place{Name: "Город"}, d)
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Error(tc, got, err)
		}
	}
}

func TestUnconfirmedUnits(t *testing.T) {
	for _, units := range []string{`{}`, `{"temperature_2m_min":"°C","temperature_2m_max":"°F"}`} {
		c := Client{HTTP: &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
			body := `{"daily_units":` + units + `,"daily":{"time":["2026-01-02"],"temperature_2m_min":[0],"temperature_2m_max":[2]}}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}}
		d, _ := time.Parse(time.DateOnly, "2026-01-02")
		if got, e := c.Forecast(context.Background(), Place{Name: "Город"}, d); e == nil || got != "" {
			t.Error(got, e)
		}
	}
}

func TestIncompleteLocation(t *testing.T) {
	for _, coords := range []string{`"latitude":null,"longitude":1`, `"latitude":43`, `"latitude":91,"longitude":0`} {
		c := Client{HTTP: &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
			body := `{"results":[{"name":"Тест","timezone":"UTC",` + coords + `}]}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}}
		if got, e := c.Find(context.Background(), "Тест"); e == nil {
			t.Error(got)
		}
	}
}
