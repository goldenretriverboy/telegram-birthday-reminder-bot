package weather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"time"
)

type Place struct {
	Name string
	Lat  float64 `json:"latitude"`
	Lon  float64 `json:"longitude"`
	Zone string  `json:"timezone"`
}

type Client struct{ HTTP *http.Client }

var errUnavailable = errors.New("нет данных Open-Meteo")

func (c Client) get(ctx context.Context, addr string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, "GET", addr, nil)
	if e != nil {
		return e
	}
	r, e := c.HTTP.Do(req)
	if e != nil {
		return e
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return errUnavailable
	}
	return json.NewDecoder(io.LimitReader(r.Body, 128<<10)).Decode(v)
}

func (c Client) Find(ctx context.Context, name string) (Place, error) {
	var data struct{ Results []Place }
	e := c.get(ctx, "https://geocoding-api.open-meteo.com/v1/search?count=1&language=ru&name="+url.QueryEscape(name), &data)
	if e != nil || len(data.Results) == 0 {
		return Place{}, errUnavailable
	}
	p := data.Results[0]
	if _, e = time.LoadLocation(p.Zone); e != nil || p.Zone == "" || p.Name == "" {
		return Place{}, errUnavailable
	}
	return p, nil
}

func (c Client) Forecast(ctx context.Context, p Place, d time.Time) (string, error) {
	date := d.Format(time.DateOnly)
	addr := fmt.Sprintf("https://api.open-meteo.com/v1/forecast?latitude=%f&longitude=%f&timezone=%s&start_date=%s&end_date=%s&daily=temperature_2m_min,temperature_2m_max,weather_code", p.Lat, p.Lon, url.QueryEscape(p.Zone), date, date)
	var res struct {
		Daily struct {
			Min   []*float64 `json:"temperature_2m_min"`
			Max   []*float64 `json:"temperature_2m_max"`
			Codes []int      `json:"weather_code"`
		}
	}
	if e := c.get(ctx, addr, &res); e != nil {
		return "", e
	}
	v := res.Daily
	if len(v.Min) == 0 || len(v.Max) == 0 || v.Min[0] == nil || v.Max[0] == nil {
		return "", errUnavailable
	}
	text := fmt.Sprintf("%s, от %d до %d °C", p.Name, int(math.Round(*v.Min[0])), int(math.Round(*v.Max[0])))
	if len(v.Codes) > 0 {
		code := v.Codes[0]
		switch {
		case code == 0:
			text += ", ясно"
		case code <= 3:
			text += ", облачно"
		case code == 45 || code == 48:
			text += ", туман"
		case code >= 95:
			text += ", гроза"
		case code >= 71 && code <= 77 || code == 85 || code == 86:
			text += ", снег"
		case code >= 51:
			text += ", дождь"
		}
	}
	return text, nil
}
