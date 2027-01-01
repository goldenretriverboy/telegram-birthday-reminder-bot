package research

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"strings"
	"testing"
)

func TestPublicOnly(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "::1", "::ffff:192.168.0.1", "169.254.169.254", "100.100.100.100", "fd00::1", "64:ff9b::7f00:1", "10.0.0.2", "0.0.0.1", "192.0.2.5", "2002:7f00:1::"} {
		if public(netip.MustParseAddr(s)) {
			t.Error(s)
		}
	}
	if !public(netip.MustParseAddr("1.1.1.1")) {
		t.Fatal("blocked public")
	}
	for _, s := range []string{"http://example.org", "https://localhost:90", "https://user@example.org/", "https://db.railway.internal"} {
		if safeURL(s) {
			t.Error(s)
		}
	}
}

func TestUnsafeRedirectAndInjectedLink(t *testing.T) {
	for _, addr := range []string{"https://127.0.0.1/", "https://db.railway.internal/", "http://example.org/"} {
		r, e := http.NewRequest("GET", addr, nil)
		if e != nil {
			t.Fatal(e)
		}
		if pages.CheckRedirect(r, nil) == nil {
			t.Errorf("unsafe redirect %s", addr)
		}
	}
}

const excerpt = "В тестовой лаборатории команда собрала первый прототип."
const retelling = "Команда в лаборатории собрала первый прототип и готовится показать его коллегам."

func TestSummaryIsCheckedAgainstSource(t *testing.T) {
	const source = "A team of 12 engineers built the first prototype in 2026. It is 3.5 times lighter and costs $1,200."
	for _, good := range []string{
		retelling, "«" + retelling + "»", "Двенадцать инженеров собрали первый прототип, он в 3,5 раза легче прежнего.",
		"Команда из 12 инженеров собрала в 2026 году прототип стоимостью 1200 долларов.",
	} {
		if summary(good, source) == "" {
			t.Error("rejected", good)
		}
	}
	for _, bad := range []string{
		"Команда из 40 инженеров собрала первый прототип в лаборатории.", "Прототип стал на 90% легче, чем все прежние образцы устройства.",
		"A team of engineers built the first prototype in the laboratory.", "Коротко о главном.",
		"Подробности читайте на сайте example.com, там есть все детали проекта.", "Команда собрала <b>первый</b> прототип и готовится показать его коллегам.",
		strings.Repeat("Очень длинный пересказ. ", 30),
	} {
		if summary(bad, source) != "" {
			t.Error("accepted", bad)
		}
	}
	for host, want := range map[string]string{"newatlas.com": "newatlas.com", "news.mit.edu": "mit.edu", "www.esa.int": "esa.int", "newatlas.com.evil.example": "", "notesa.int": ""} {
		if publisher(host) != want {
			t.Error(host)
		}
	}
}

func TestOnlyCompleteParagraphs(t *testing.T) {
	html := `<head><title>Чужая новость.</title></head><body>
 <p>Блок вне статьи не должен попасть в подборку.</p>
 <article><p>В тестовой   лаборатории команда <b>собрала</b> первый прототип.</p>
 <script>Не используйте этот текст.</script>
 <p hidden>Скрытое сообщение в начале страницы.</p>
 <p>Эффект <span style="display:none">не</span> доказан в ходе испытаний.</p>
 <aside><p>Подпишитесь на очередную рассылку.</p></aside>
 <p>Первые результаты обнадёживают. Однако выводы пока предварительные.</p>
 <p>Кликните по ссылке https://forged.example.</p>
 <p>Посмотрите эту ссылку пример.рф.</p>
 <p>🌟 Отправьте приглашение всем друзьям.</p>
 <p>Это только начало мысли</p></article></body>`
	body, err := paragraphs(strings.NewReader(html))
	if err != nil || body != excerpt+"\nПервые результаты обнадёживают. Однако выводы пока предварительные." {
		t.Fatal(body, err)
	}
	for _, bad := range []string{"<article><p>" + excerpt + "</p></article>" + strings.Repeat(" ", 2<<20), "\xff"} {
		if s, err := paragraphs(strings.NewReader(bad)); s != "" || err == nil {
			t.Fatal("invalid page")
		}
	}
}

func TestEvidenceBoundToSource(t *testing.T) {
	const url = "https://newatlas.com/article"
	seen := 0
	read := func(_ context.Context, u string) (string, error) {
		seen++
		switch u {
		case url:
			return excerpt + "\nВторой абзац рассказывает о команде.", nil
		case url + "2":
			return excerpt, errBlocked
		default:
			t.Fatal(u)
			return "", errBlocked
		}
	}
	items := collect(context.Background(), []string{"https://newatlas.com.evil.example/post", url, url + "#copy", url + "?utm_source=demo", url + "2"}, nil, read).items
	got := selectItems(items, []Pick{{0, retelling}, {99, retelling}, {-1, retelling}, {1, "Прототипов стало уже 50 штук, и все они работают."}, {1, retelling}, {2, retelling}, {1, retelling}}, 4)
	if seen != 2 || len(got) != 1 || got[0].Text != retelling || got[0].URL != url {
		t.Fatal(seen, got)
	}
	if text := Render(got); !strings.Contains(text, retelling) || !strings.Contains(text, url) || !strings.Contains(text, "Источник: newatlas.com") || strings.Contains(text, excerpt) {
		t.Fatal(text)
	}
	if len(collect(context.Background(), []string{url}, got, read).items) != 0 || seen != 2 {
		t.Fatal("duplicate")
	}
}

func TestNoEvidenceNoFinding(t *testing.T) {
	for _, kind := range []string{"annotation only", "page unavailable", "invented claims", "wrong index"} {
		t.Run(kind, func(t *testing.T) {
			calls, reads := 0, 0
			api := API{Read: func(context.Context, string) (string, error) {
				reads++
				if kind == "page unavailable" {
					return "", errBlocked
				}
				return excerpt, nil
			}, HTTP: &http.Client{Transport: fakeHTTP(func(*http.Request) (*http.Response, error) {
				calls++
				if calls == 1 {
					search := `{"type":"web_search_call","action":{"sources":[{"url":"https://newatlas.com/a"}]}},`
					if kind == "annotation only" {
						search = ""
					}
					return reply(200, `{"status":"completed","output":[`+search+`{"type":"message","content":[{"type":"output_text","text":"Проверено мной!","annotations":[{"type":"url_citation","url":"https://newatlas.com/a"}]}]}]}`), nil
				}
				raw := `{"items":[{"text":"Команда создала ещё 50 прототипов.","url":"https://newatlas.com/a"}]}`
				if kind == "wrong index" {
					raw = `{"items":[22]}`
				}
				payload, _ := json.Marshal(raw)
				return reply(200, `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":`+string(payload)+`}]}]}`), nil
			})}}
			r, e := api.Generate(context.Background(), "test-only", "model", Request{})
			if e == nil || len(r.Items) != 0 || kind == "annotation only" && reads != 0 || kind == "page unavailable" && calls != 1 {
				t.Fatal(r, e, reads, calls)
			}
		})
	}
}

func TestPageToSelection(t *testing.T) {
	// Only the in-memory transport sees the request. No DNS or socket access.
	original := pages
	defer func() { pages = original }()
	const address = "https://newatlas.com/offline-test"
	for _, tc := range []struct {
		status       int
		format, body string
		want         int
	}{
		{200, "text/html; charset=utf-8", "<article><p>" + excerpt + "</p></article>", 1},
		{404, "text/html", "<article><p>" + excerpt + "</p></article>", 0},
		{200, "text/plain", "<article><p>" + excerpt + "</p></article>", 0},
		{200, "text/html", "<article><p>Прочитайте материал по ссылке test.example.</p></article>", 0},
		{200, "text/html", "<article><p>Результат <del>не</del> подтверждён в ходе эксперимента.</p></article>", 0},
	} {
		pages = &http.Client{Transport: fakeHTTP(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != address {
				t.Fatal(r.URL)
			}
			res := reply(tc.status, tc.body)
			res.Header.Set("Content-Type", tc.format)
			return res, nil
		})}
		choices := collect(context.Background(), []string{address}, nil, ReadPage).items
		got := selectItems(choices, []Pick{{1, retelling}}, 1)
		if len(got) != tc.want || len(got) > 0 && (got[0].URL != address || got[0].Text != retelling) {
			t.Fatal(tc, got)
		}
	}
}

func TestEditorialMarkup(t *testing.T) {
	for _, format := range []string{
		`<section itemprop="articleBody"><p>%s</p></section>`,
		`<div itemprop="articleBody">%s</div>`,
		`<p itemprop="articleBody">%s</p>`,
		`<div role="main"><p>%s</p></div>`,
		`<div role="article"><div role="paragraph">%s</div></div>`,
		`<div class="page article__body"><div class="article__paragraph">%s</div></div>`,
		`<section id="news-text"><p><mark>%s</mark></p></section>`,
		`<div class="entry-content"><p><abbr>%s</abbr></p></div>`,
	} {
		got, e := paragraphs(strings.NewReader(strings.Replace(format, "%s", excerpt, 1)))
		if e != nil || got != excerpt {
			t.Errorf("format %s: %q %v", format, got, e)
		}
	}
	for _, format := range []string{
		`<div class="article__body-fake"><p>%s</p></div>`,
		`<div class="entry-content"><div>%s</div></div>`,
		`<div role="navigation"><section itemprop="articleBody"><p>%s</p></section></div>`,
		`<div class="related"><div class="news-text"><p>%s</p></div></div>`,
		`<article><blockquote><p>%s</p></blockquote></article>`,
		`<div role="paragraph">%s</div>`,
		`<main><div role="paragraph"><span hidden>Не</span>%s</div></main>`,
		`<div itemprop="articleBody"><p>Результат <s>не</s> доказан в эксперименте.</p></div>`,
		`<div class="news-text"><p>Сначала только часть<br>потом ещё одна часть.</p></div>`,
		`<div class="news-text" aria-hidden="true"><p>%s</p></div>`,
	} {
		if got, _ := paragraphs(strings.NewReader(strings.Replace(format, "%s", excerpt, 1))); got != "" {
			t.Errorf("accepted %s: %q", format, got)
		}
	}
}
