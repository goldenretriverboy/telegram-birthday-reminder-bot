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
	const maxSize = 128 << 10
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxSize+1))
	if err != nil || len(raw) > maxSize {
		return errUnavailable
	}
	return json.Unmarshal(raw, v)
}

func (c Client) Find(ctx context.Context, name string) (Place, error) {
	var data struct {
		Results []struct {
			Name string
			Lat  *float64 `json:"latitude"`
			Lon  *float64 `json:"longitude"`
			Zone string   `json:"timezone"`
		}
	}
	e := c.get(ctx, "https://geocoding-api.open-meteo.com/v1/search?count=1&language=ru&name="+url.QueryEscape(name), &data)
	if e != nil || len(data.Results) == 0 {
		return Place{}, errUnavailable
	}
	p := data.Results[0]
	if p.Lat == nil || p.Lon == nil || math.Abs(*p.Lat) > 90 || math.Abs(*p.Lon) > 180 {
		return Place{}, errUnavailable
	}
	if _, e = time.LoadLocation(p.Zone); e != nil || p.Zone == "" || p.Name == "" {
		return Place{}, errUnavailable
	}
	return Place{Name: p.Name, Lat: *p.Lat, Lon: *p.Lon, Zone: p.Zone}, nil
}

func (c Client) Forecast(ctx context.Context, p Place, d time.Time) (string, error) {
	date := d.Format(time.DateOnly)
	addr := fmt.Sprintf("https://api.open-meteo.com/v1/forecast?latitude=%f&longitude=%f&timezone=%s&start_date=%s&end_date=%s&temperature_unit=celsius&daily=temperature_2m_min,temperature_2m_max,weather_code", p.Lat, p.Lon, url.QueryEscape(p.Zone), date, date)
	var res struct {
		Units struct {
			Min string `json:"temperature_2m_min"`
			Max string `json:"temperature_2m_max"`
		} `json:"daily_units"`
		Daily struct {
			Dates []string   `json:"time"`
			Min   []*float64 `json:"temperature_2m_min"`
			Max   []*float64 `json:"temperature_2m_max"`
			Codes []*int     `json:"weather_code"`
		}
	}
	if e := c.get(ctx, addr, &res); e != nil {
		return "", e
	}
	v := res.Daily
	if res.Units.Min != "°C" || res.Units.Max != "°C" {
		return "", errUnavailable
	}
	if len(v.Dates) != 1 || v.Dates[0] != date || len(v.Min) != 1 || len(v.Max) != 1 || v.Min[0] == nil || v.Max[0] == nil ||
		*v.Min[0] > *v.Max[0] || *v.Min[0] < -100 || *v.Max[0] > 100 {
		return "", errUnavailable
	}
	text := fmt.Sprintf("%s, от %d до %d °C", p.Name, int(math.Round(*v.Min[0])), int(math.Round(*v.Max[0])))
	if len(v.Codes) == 1 && v.Codes[0] != nil {
		switch *v.Codes[0] {
		case 0:
			text += ", ясно"
		case 1:
			text += ", преимущественно ясно"
		case 2:
			text += ", переменная облачность"
		case 3:
			text += ", пасмурно"
		case 45, 48:
			text += ", туман"
		case 51, 53, 55, 56, 57:
			text += ", морось"
		case 61, 63, 65, 66, 67, 80, 81, 82:
			text += ", дождь"
		case 71, 73, 75, 77, 85, 86:
			text += ", снег"
		case 95, 96, 99:
			text += ", гроза"
		}
	}
	return text, nil
}
