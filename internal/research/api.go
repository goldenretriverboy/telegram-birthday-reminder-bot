package research

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http"
	"strings"
	"time"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"

	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/prompts"
)

const quoteCategory = "цитата с историей"

func Category(previous string) string {
	choices := []string{}
	for _, c := range []string{quoteCategory, "наука и природа", "этот день в истории", "человек или изобретение", "технологический курьёз", "свежая хорошая новость"} {
		if c != previous {
			choices = append(choices, c)
		}
	}
	return choices[rand.IntN(len(choices))]
}

type Request struct {
	Date, Category, Forecast string
	Monday                   bool
	History                  []Item
}

type Result struct {
	Items   []Item
	Weather string
}

type Usage struct {
	Input    int64 `json:"input_tokens"`
	Output   int64 `json:"output_tokens"`
	Searches int   `json:"-"`
}

type API struct {
	Observe func(Usage)
	HTTP    *http.Client
	Read    Reader
}

var ErrRejected = errors.New("key rejected")
var errEmpty = errors.New("no verified results")

type object = map[string]any

func (a API) call(ctx context.Context, key, model, instructions string, input any, search bool, limit int) (string, map[string]bool, error) {
	if key == "" {
		return "", nil, ErrRejected
	}
	// Explicit options prevent accidental use of server-wide credentials or proxies from SDK defaults.
	client := openai.Client{Options: []option.RequestOption{
		option.WithBaseURL("https://api.openai.com/v1/"), option.WithAPIKey(key), option.WithMaxRetries(0), option.WithHTTPClient(a.HTTP),
	}}
	raw, e := json.Marshal(input)
	if e != nil {
		return "", nil, e
	}
	body := object{"model": model, "store": false, "instructions": instructions, "input": string(raw), "max_output_tokens": 6500}
	if search {
		body["tools"] = []object{{"type": "web_search"}}
		body["tool_choice"] = "required"
		body["include"] = []string{"web_search_call.action.sources"}
		body["max_tool_calls"] = limit
	} else {
		fields := []string{"topic", "text", "url", "author", "quote"}
		properties := object{}
		for _, f := range fields {
			properties[f] = object{"type": "string"}
		}
		item := object{"type": "object", "properties": properties, "additionalProperties": false, "required": fields}
		schema := object{"type": "object", "required": []string{"items", "weather"}, "additionalProperties": false, "properties": object{
			"items": object{"type": "array", "items": item, "maxItems": 8}, "weather": object{"type": "string"}}}
		body["text"] = object{"format": object{"name": "digest", "type": "json_schema", "strict": true, "schema": schema}}
	}
	var response struct {
		Usage  Usage  `json:"usage"`
		Status string `json:"status"`
		Output []struct {
			Type   string `json:"type"`
			Action struct {
				Sources []struct {
					URL string `json:"url"`
				} `json:"sources"`
			} `json:"action"`
			Content []struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				Annotations []struct {
					Type string `json:"type"`
					URL  string `json:"url"`
				} `json:"annotations"`
			} `json:"content"`
		} `json:"output"`
	}
	if e = client.Post(ctx, "responses", body, &response); e != nil {
		var apiErr *openai.Error
		if errors.As(e, &apiErr) && apiErr.StatusCode == 401 {
			return "", nil, ErrRejected
		}
		return "", nil, errors.New("OpenAI request failed")
	}
	var text strings.Builder
	sources := map[string]bool{}
	for _, out := range response.Output {
		if out.Type == "web_search_call" {
			response.Usage.Searches++
			for _, s := range out.Action.Sources {
				sources[s.URL] = true
			}
		}
		if out.Type != "message" {
			continue
		}
		for _, c := range out.Content {
			if c.Type == "output_text" {
				text.WriteString(c.Text)
			}
			for _, an := range c.Annotations {
				if an.Type == "url_citation" {
					sources[an.URL] = true
				}
			}
		}
	}
	if a.Observe != nil {
		a.Observe(response.Usage)
	}
	if response.Status != "completed" || text.Len() == 0 || search && len(sources) == 0 {
		return "", nil, errEmpty
	}
	return text.String(), sources, nil
}

func (a API) Probe(ctx context.Context, key, model string) error {
	_, _, e := a.call(ctx, key, model, "Найди официальный сайт Open-Meteo. Дай только ссылку с источником.", "Open-Meteo", true, 1)
	return e
}

func (a API) Generate(ctx context.Context, key, model string, r Request) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	topics := []string{}
	for _, i := range r.History {
		topics = append(topics, i.Topic)
	}
	data := object{"date": r.Date, "monday": r.Monday, "category": r.Category, "exclude": topics}
	text, sources, e := a.call(ctx, key, model, prompts.Search, data, true, 6)
	if e != nil {
		return Result{}, e
	}
	data["material"] = text
	data["forecast"] = r.Forecast
	raw, _, e := a.call(ctx, key, model, prompts.Write, data, false, 0)
	if e != nil {
		return Result{}, e
	}
	var result Result
	if json.Unmarshal([]byte(raw), &result) != nil {
		return Result{}, errEmpty
	}
	count := 1
	if r.Monday {
		count = 4
	}
	result.Items = Filter(ctx, result.Items, sources, r.History, r.Category == quoteCategory, count, a.Read)
	if len(result.Items) == 0 {
		return Result{}, errEmpty
	}
	if !WeatherOK(result.Weather, r.Forecast) {
		result.Weather = ""
	}
	return result, nil
}
