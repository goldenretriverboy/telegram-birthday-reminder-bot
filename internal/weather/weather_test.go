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
			if r.URL.Query().Get("start_date") != "2026-01-02" || r.URL.Query().Get("timezone") != "Asia/Almaty" {
				t.Error(r.URL)
			}
			body = `{"daily":{"temperature_2m_max":[-3.1],"temperature_2m_min":[-9.8],"weather_code":[0]}}`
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
