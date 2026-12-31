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

	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/internal/weather"
	"github.com/goldenretriverboy/telegram-birthday-reminder-bot/prompts"
)

func Category(previous string) string {
	choices := []string{}
	for _, c := range []string{"командная работа", "неожиданное открытие", "простое решение сложной задачи", "полезное изобретение", "любопытство и творчество", "добрая новость"} {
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
	Items []Item
	Style weather.Style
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

func (a API) call(ctx context.Context, key, model, instructions string, input object, search bool, limit int) (string, []string, error) {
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
		forecast, _ := input["forecast"].(string)
		style := object{"type": "object", "additionalProperties": false, "required": []string{"greeting", "tip"}, "properties": object{
			"greeting": object{"type": "string", "enum": weather.Greetings()},
			"tip":      object{"type": "string", "enum": weather.Tips(forecast)},
		}}
		schema := object{"type": "object", "required": []string{"items", "style"}, "additionalProperties": false, "properties": object{
			"items": object{"type": "array", "items": object{"type": "integer"}, "maxItems": 8}, "style": style}}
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
				Type string `json:"type"`
				Text string `json:"text"`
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
	var sources []string
	for _, out := range response.Output {
		if out.Type == "web_search_call" {
			response.Usage.Searches++
			for _, s := range out.Action.Sources {
				sources = append(sources, s.URL)
			}
		}
		if out.Type != "message" {
			continue
		}
		for _, c := range out.Content {
			if c.Type == "output_text" {
				text.WriteString(c.Text)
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
	_, _, e := a.call(ctx, key, model, "Найди официальный сайт Open-Meteo. Дай только ссылку с источником.", object{"site": "Open-Meteo"}, true, 1)
	return e
}

func (a API) Generate(ctx context.Context, key, model string, r Request) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	topics := []string{}
	for _, i := range r.History {
		topic := i.Topic
		if topic == "" {
			topic = i.Text
		}
		topics = append(topics, topic)
		if len(topics) == 20 {
			break
		}
	}
	data := object{"date": r.Date, "monday": r.Monday, "category": r.Category, "exclude": topics, "publishers": publishers}
	_, sources, e := a.call(ctx, key, model, prompts.Search, data, true, 6)
	if e != nil {
		return Result{}, e
	}
	candidates := collect(ctx, sources, r.History, a.Read)
	if len(candidates) == 0 {
		return Result{}, errEmpty
	}
	var choices []object
	for j, c := range candidates {
		choices = append(choices, object{"id": j + 1, "text": c.Text})
	}
	input := object{"candidates": choices, "forecast": r.Forecast, "monday": r.Monday, "category": r.Category}
	raw, _, e := a.call(ctx, key, model, prompts.Write, input, false, 0)
	if e != nil {
		return Result{}, e
	}
	var selection struct {
		Items []int
		Style weather.Style
	}
	if json.Unmarshal([]byte(raw), &selection) != nil {
		return Result{}, errEmpty
	}
	count := 1
	if r.Monday {
		count = 4
	}
	items := selectItems(candidates, selection.Items, count)
	if len(items) == 0 {
		return Result{}, errEmpty
	}
	return Result{Items: items, Style: selection.Style}, nil
}
