package research

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

type fakeHTTP func(*http.Request) (*http.Response, error)

func (f fakeHTTP) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func reply(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestResponses(t *testing.T) {
	calls := 0
	api := API{Read: func(context.Context, string) (string, error) { return excerpt, nil }, HTTP: &http.Client{Transport: fakeHTTP(func(r *http.Request) (*http.Response, error) {
		calls++
		var b map[string]any
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			t.Fatal(err)
		}
		if r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer test-only" || b["store"] != false {
			t.Fatal("unexpected request")
		}
		if calls == 1 {
			if b["max_tool_calls"] != float64(6) || b["tools"] == nil || !strings.Contains(b["input"].(string), "yesterday") {
				t.Fatal(b)
			}
			return reply(200, `{"status":"completed","output":[{"type":"web_search_call","action":{"sources":[{"url":"https://nplus1.ru/a"}]}},{"type":"message","content":[{"type":"output_text","text":"found!"}]}]}`), nil
		}
		if b["tools"] != nil || b["text"] == nil || !strings.Contains(b["input"].(string), excerpt) || strings.Contains(b["input"].(string), "found!") {
			t.Fatal(b)
		}
		return reply(200, `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"items\":[99,1,1],\"style\":{\"greeting\":\"+45\",\"tip\":\"\"}}"}]}]}`), nil
	})}}
	res, err := api.Generate(context.Background(), "test-only", "model", Request{History: []Item{{Topic: "yesterday"}}, Forecast: "-5"})
	if err != nil || len(res.Items) != 1 || calls != 2 || res.Items[0].Text != excerpt || res.Items[0].URL != "https://nplus1.ru/a" || res.Style.Encode("-5") != "" {
		t.Fatal(res, err, calls)
	}
}

func TestRejectedAndEmpty(t *testing.T) {
	for _, code := range []int{200, 401} {
		api := API{HTTP: &http.Client{Transport: fakeHTTP(func(*http.Request) (*http.Response, error) { return reply(code, `{"output":[]}`), nil })}}
		e := api.Probe(context.Background(), "test-only", "model")
		if e == nil || errors.Is(e, ErrRejected) != (code == 401) {
			t.Error(e)
		}
	}
}

func TestUsage(t *testing.T) {
	var stats Usage
	api := API{Observe: func(u Usage) { stats = u }, HTTP: &http.Client{Transport: fakeHTTP(func(*http.Request) (*http.Response, error) {
		return reply(200, `{"status":"completed","usage":{"input_tokens":15,"output_tokens":8},"output":[{"type":"web_search_call","action":{"sources":[{"url":"https://example.org"}]}},{"type":"message","content":[{"type":"output_text","text":"ok"}]}]}`), nil
	})}}
	if e := api.Probe(context.Background(), "test-only", "model"); e != nil || stats.Stage != "probe" || stats.Searches != 1 || stats.Input != 15 || stats.Output != 8 {
		t.Fatal(stats, e)
	}
}

func TestAnonymousResearchReport(t *testing.T) {
	for _, tc := range []struct {
		mode, stage, reason                string
		reads, pages, candidates, selected int
	}{
		{"timeout", "search", "timeout", 0, 0, 0, 0},
		{"rejected", "search", "rejected", 0, 0, 0, 0},
		{"no-sources", "search", "no_sources", 0, 0, 0, 0},
		{"untrusted", "extract", "no_eligible_sources", 0, 0, 0, 0},
		{"unavailable", "extract", "pages_unavailable", 1, 0, 0, 0},
		{"no-paragraphs", "extract", "no_paragraphs", 1, 1, 0, 0},
		{"empty-selection", "selection", "empty_selection", 1, 1, 1, 0},
		{"bad-index", "selection", "invalid_selection", 1, 1, 1, 0},
		{"error", "selection", "request_failed", 1, 1, 1, 0},
		{"accepted", "selection", "ok", 1, 1, 1, 1},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			var log bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
			defer slog.SetDefault(old)
			calls := 0
			api := API{Read: func(context.Context, string) (string, error) {
				switch tc.mode {
				case "unavailable":
					return "", errors.New("PRIVATE_READ")
				case "no-paragraphs":
					return "", nil
				}
				return excerpt, nil
			}, HTTP: &http.Client{Transport: fakeHTTP(func(*http.Request) (*http.Response, error) {
				calls++
				if calls == 1 {
					if tc.mode == "timeout" {
						return nil, context.DeadlineExceeded
					}
					if tc.mode == "rejected" {
						return reply(401, `{"error":{"message":"PRIVATE_REASON"}}`), nil
					}
					sources := `[{"url":"https://nplus1.ru/PRIVATE_URL"}]`
					if tc.mode == "no-sources" {
						sources = "[]"
					}
					if tc.mode == "untrusted" {
						sources = `[{"url":"https://example.org/PRIVATE_URL"}]`
					}
					return reply(200, `{"status":"completed","output":[{"type":"web_search_call","action":{"sources":`+sources+`}},{"type":"message","content":[{"type":"output_text","text":"PRIVATE_SEARCH"}]}]}`), nil
				}
				if tc.mode == "error" {
					return nil, errors.New("PRIVATE_ERROR")
				}
				ids := "[1]"
				if tc.mode == "empty-selection" {
					ids = "[]"
				}
				if tc.mode == "bad-index" {
					ids = "[42]"
				}
				raw, _ := json.Marshal(`{"items":` + ids + `,"style":{"greeting":"Доброе утро, команда!","tip":""}}`)
				return reply(200, `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":`+string(raw)+`}]}]}`), nil
			})}}
			res, _ := api.Generate(context.Background(), "PRIVATE_KEY", "PRIVATE_MODEL", Request{Manual: true, Forecast: "PRIVATE_CITY, от 0 до 4 °C", Category: "PRIVATE_TOPIC"})
			if tc.mode == "empty-selection" && res.Style.Greeting == "" {
				t.Error("lost independent style")
			}
			if len(res.Items) != tc.selected {
				t.Fatal("unexpected item count")
			}
			if strings.Contains(log.String(), "PRIVATE") || strings.Contains(log.String(), excerpt) || strings.Contains(log.String(), "https://") {
				t.Fatal("diagnostic leaked content")
			}
			var rec map[string]any
			if err := json.Unmarshal(log.Bytes(), &rec); err != nil {
				t.Fatal(err)
			}
			for k, v := range map[string]any{"manual_refresh": true, "stage": tc.stage, "reason": tc.reason, "read_attempts": float64(tc.reads), "pages": float64(tc.pages), "candidates": float64(tc.candidates), "selected": float64(tc.selected)} {
				if rec[k] != v {
					t.Errorf("%s: got %v expected %v", k, rec[k], v)
				}
			}
		})
	}
}
