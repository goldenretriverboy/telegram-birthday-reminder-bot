package research

import (
	"context"
	"encoding/json"
	"errors"
	"io"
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
	if e := api.Probe(context.Background(), "test-only", "model"); e != nil || stats.Searches != 1 || stats.Input != 15 || stats.Output != 8 {
		t.Fatal(stats, e)
	}
}
