package research

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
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
	Manual                   bool
	History                  []Item
}

type Result struct {
	Items []Item
	Style weather.Style
}

type Usage struct {
	Stage    string `json:"-"`
	Input    int64  `json:"input_tokens"`
	Output   int64  `json:"output_tokens"`
	Searches int    `json:"-"`
}

type API struct {
	Observe func(Usage)
	HTTP    *http.Client
	Read    Reader
}

var ErrRejected = errors.New("key rejected")
var ErrEmpty = errors.New("no verified results")
var errIncomplete = errors.New("incomplete response")
var errNoSources = errors.New("missing search sources")
var errNoText = errors.New("missing response text")

type object = map[string]any

func (a API) call(ctx context.Context, key, model, instructions string, input object, stage string, limit int, schema object) (string, []string, error) {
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
	if limit > 0 {
		body["tools"] = []object{{"type": "web_search"}}
		body["tool_choice"] = "required"
		body["include"] = []string{"web_search_call.action.sources"}
		body["max_tool_calls"] = limit
	} else {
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
		if errors.Is(e, context.DeadlineExceeded) {
			return "", nil, context.DeadlineExceeded
		}
		if errors.Is(e, context.Canceled) {
			return "", nil, context.Canceled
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
	response.Usage.Stage = stage
	if a.Observe != nil {
		a.Observe(response.Usage)
	}
	if response.Status != "completed" {
		return "", sources, errIncomplete
	}
	if limit > 0 && len(sources) == 0 {
		return "", nil, errNoSources
	}
	if text.Len() == 0 {
		return "", sources, errNoText
	}
	return text.String(), sources, nil
}

func (a API) Probe(ctx context.Context, key, model string) error {
	_, _, e := a.call(ctx, key, model, "Найди официальный сайт Open-Meteo. Дай только ссылку с источником.", object{"site": "Open-Meteo"}, "probe", 1, nil)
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
	start := time.Now()
	stage, reason := "search", "ok"
	var scan extraction
	selected := 0
	_, sources, e := a.call(ctx, key, model, prompts.Search, data, stage, 6, nil)
	// One record per attempt, even on early returns. Never log raw errors,
	// URLs, prompts, identifiers or any other provider/user-supplied strings.
	defer func() {
		slog.Info("Digest research", "manual_refresh", r.Manual, "stage", stage, "reason", reason,
			"sources", len(sources), "blocked", scan.blocked, "duplicates", scan.duplicates,
			"read_attempts", scan.reads, "pages", scan.pages, "candidates", len(scan.items), "selected", selected,
			"elapsed_ms", time.Since(start).Milliseconds())
	}()
	if e != nil {
		reason = failureReason(e)
		return Result{}, e
	}
	stage = "extract"
	scan = collect(ctx, sources, r.History, a.Read)
	candidates := scan.items
	if ctx.Err() != nil {
		reason = failureReason(ctx.Err())
		return Result{}, ctx.Err()
	}
	if len(candidates) == 0 {
		switch {
		case scan.reads == 0:
			reason = "no_eligible_sources"
		case scan.pages == 0:
			reason = "pages_unavailable"
		default:
			reason = "no_paragraphs"
		}
		return Result{}, ErrEmpty
	}
	var choices []object
	for j, c := range candidates {
		site := ""
		if u, e := url.Parse(c.URL); e == nil {
			site = publisher(u.Hostname())
		}
		choices = append(choices, object{"id": j + 1, "site": site, "text": c.Text})
	}
	input := object{"candidates": choices, "forecast": r.Forecast, "monday": r.Monday, "category": r.Category}
	stage = "selection"
	style := object{"type": "object", "additionalProperties": false, "required": []string{"greeting", "tip"}, "properties": object{
		"greeting": object{"type": "string", "enum": weather.Greetings()},
		"tip":      object{"type": "string", "enum": weather.Tips(r.Forecast)},
	}}
	schema := object{"type": "object", "required": []string{"items", "style"}, "additionalProperties": false, "properties": object{
		"items": object{"type": "array", "maxItems": 8, "items": object{"type": "object", "additionalProperties": false, "required": []string{"id", "text"},
			"properties": object{"id": object{"type": "integer"}, "text": object{"type": "string"}}}}, "style": style}}
	raw, _, e := a.call(ctx, key, model, prompts.Write, input, stage, 0, schema)
	if e != nil {
		reason = failureReason(e)
		return Result{}, e
	}
	var selection struct {
		Items []Pick
		Style weather.Style
	}
	if json.Unmarshal([]byte(raw), &selection) != nil || selection.Items == nil {
		reason = "invalid_output"
		return Result{}, ErrEmpty
	}
	count := 1
	if r.Monday {
		count = 4
	}
	items := selectItems(candidates, selection.Items, count)
	selected = len(items)
	if len(selection.Items) == 0 {
		reason = "empty_selection"
		return Result{Style: selection.Style}, nil
	}
	if len(items) == 0 {
		reason = "invalid_selection"
		return Result{}, ErrEmpty
	}
	return Result{Items: items, Style: selection.Style}, nil
}

type MoodRequest struct {
	Date, Weekday, Forecast string
	Manual                  bool
	Thought                 bool // a thought of the day is wanted today
	Birthday, Jubilee       bool // someone in the team celebrates today
	Exclude                 []string
}

// Mood is one short request without tools. It never depends on the search,
// so the opening stays lively on days without a verified finding.
func (a API) Mood(ctx context.Context, key, model string, r MoodRequest) (weather.Mood, error) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	start := time.Now()
	reason := "ok"
	var mood weather.Mood
	defer func() {
		slog.Info("Digest mood", "manual_refresh", r.Manual, "reason", reason, "weather", mood.Weather != "",
			"thought", mood.Thought != "", "quote", mood.Author != "", "wish", mood.Wish != "", "elapsed_ms", time.Since(start).Milliseconds())
	}()
	text := object{"type": "string"}
	schema := object{"type": "object", "additionalProperties": false, "required": []string{"weather", "thought", "author", "wish"},
		"properties": object{"weather": text, "thought": text, "author": text, "wish": text}}
	input := object{"date": r.Date, "weekday": r.Weekday, "forecast": r.Forecast, "exclude": r.Exclude,
		"want_thought": r.Thought, "birthday": r.Birthday, "jubilee": r.Jubilee}
	raw, _, e := a.call(ctx, key, model, prompts.Mood, input, "mood", 0, schema)
	if e != nil {
		reason = failureReason(e)
		return weather.Mood{}, e
	}
	var written weather.Mood
	if json.Unmarshal([]byte(raw), &written) != nil {
		reason = "invalid_output"
		return weather.Mood{}, ErrEmpty
	}
	mood = written.Clean(r.Forecast)
	if !r.Thought {
		mood.Thought, mood.Author = "", ""
	}
	if !r.Birthday {
		mood.Wish = ""
	}
	if mood.Empty() {
		reason = "rejected_text"
		return weather.Mood{}, ErrEmpty
	}
	return mood, nil
}

func failureReason(err error) string {
	switch err {
	case context.DeadlineExceeded:
		return "timeout"
	case context.Canceled:
		return "canceled"
	case ErrRejected:
		return "rejected"
	case errIncomplete:
		return "incomplete"
	case errNoSources:
		return "no_sources"
	case errNoText:
		return "no_text"
	default:
		return "request_failed"
	}
}
