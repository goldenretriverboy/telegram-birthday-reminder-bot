package telegram

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot"
)

type stub func(*http.Request) (*http.Response, error)

func (f stub) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestAdapter(t *testing.T) {
	var sends int
	client := &http.Client{Transport: stub(func(r *http.Request) (*http.Response, error) {
		var result string
		switch {
		case strings.HasSuffix(r.URL.Path, "getChatAdministrators"):
			result = `[{"status":"creator","user":{"id":1}},{"status":"administrator","user":{"id":2}}]`
		case strings.HasSuffix(r.URL.Path, "sendMessage"):
			sends++
			result = `{"message_id":42,"chat":{"id":-1,"type":"group"}}`
		default:
			t.Fatal("unexpected call")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":` + result + "}"))}, nil
	})}
	b, e := bot.New("offline", bot.WithSkipGetMe(), bot.WithHTTPClient(time.Second, client))
	if e != nil {
		t.Fatal(e)
	}
	a := Client{Bot: b}
	ctx := context.Background()
	if !a.Admin(ctx, -1, 1) || !a.Admin(ctx, -1, 2) || a.Admin(ctx, -1, 3) {
		t.Fatal("admin check")
	}
	if id, e := a.Send(ctx, -1, strings.Repeat("Привет, команда!\n", 300)); e != nil || id != 42 || sends != 2 {
		t.Fatal(id, e, sends)
	}
}
