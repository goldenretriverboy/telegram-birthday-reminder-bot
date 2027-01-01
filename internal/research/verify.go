package research

import (
	"context"
	"errors"
	"html"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	parser "golang.org/x/net/html"
)

type Item struct {
	URL, Text string
	Topic     string `json:",omitempty"` // topic from older history entries
}
type Reader func(context.Context, string) (string, error)

func safeURL(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || len(raw) > 1024 || u.Port() != "" && u.Port() != "443" {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip, e := netip.ParseAddr(host); e == nil {
		return public(ip)
	}
	return strings.Contains(host, ".") && !strings.HasSuffix(host, ".internal") && !strings.HasSuffix(host, ".local") && !strings.HasSuffix(host, ".localhost")
}

func public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" {
		return false
	}
	if ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return false
	}
	for _, s := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20"} {
		if netip.MustParsePrefix(s).Contains(ip) {
			return false
		}
	}
	return true
}

var errBlocked = errors.New("unavailable source")

// Dial the validated address directly. Never resolve an untrusted hostname twice.
func dial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, e := net.SplitHostPort(addr)
	if e != nil || port != "443" {
		return nil, errBlocked
	}
	ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if e != nil {
		return nil, errBlocked
	}
	for _, ip := range ips {
		if !public(ip) {
			return nil, errBlocked
		}
	}
	for _, ip := range ips {
		conn, e := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if e == nil {
			return conn, nil
		}
	}
	return nil, errBlocked
}

var pages = &http.Client{
	Timeout: 6 * time.Second, Transport: &http.Transport{DialContext: dial, MaxResponseHeaderBytes: 65536},
	CheckRedirect: func(*http.Request, []*http.Request) error { return errBlocked },
}

// International editorial sites and their subdomains, never a model-provided domain.
var publishers = []string{
	"sciencedaily.com", "mit.edu", "nasa.gov", "esa.int",
	"quantamagazine.org", "scientificamerican.com", "newscientist.com", "smithsonianmag.com",
	"arstechnica.com", "newatlas.com", "interestingengineering.com", "singularityhub.com",
	"popsci.com", "space.com", "theguardian.com", "goodnewsnetwork.org",
}

func publisher(host string) string {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	for _, p := range publishers {
		if host == p || strings.HasSuffix(host, "."+p) {
			return p
		}
	}
	return ""
}

func articleURL(raw string) bool {
	if !safeURL(raw) {
		return false
	}
	u, _ := url.Parse(raw)
	return publisher(u.Hostname()) != "" && len(u.Path) > 1 && u.Fragment == ""
}

func ReadPage(ctx context.Context, raw string) (string, error) {
	if !articleURL(raw) {
		return "", errBlocked
	}
	req, e := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if e != nil {
		return "", errBlocked
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; TeamDigestBot/1.0)")
	req.Header.Set("Accept", "text/html")
	res, e := pages.Do(req)
	if e != nil {
		return "", errBlocked
	}
	defer res.Body.Close()
	kind, params, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if res.StatusCode != 200 || err != nil || kind != "text/html" || params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8") {
		return "", errBlocked
	}
	return paragraphs(res.Body)
}

func norm(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
func canonical(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.Fragment = ""
	u.RawQuery = ""
	u.ForceQuery = false
	u.Host = strings.ToLower(u.Host)
	return u.String()
}

// Telegram auto-links URLs even in escaped plain text.
var embeddedLink = regexp.MustCompile(`(?i)(?:[a-z]+://|www\.|[\p{L}\d-]+\.[\p{L}]{2,}|@[a-z0-9_]{4,})`)

// Reject the entire paragraph if an inline element could change its meaning.
// The reader returns one intact, whitespace-normalized paragraph per line.
func paragraphs(r io.Reader) (string, error) {
	const maxSize = 2 << 20
	raw, err := io.ReadAll(io.LimitReader(r, maxSize+1))
	if err != nil || len(raw) > maxSize || !utf8.Valid(raw) {
		return "", errBlocked
	}
	doc, err := parser.Parse(strings.NewReader(string(raw)))
	if err != nil {
		return "", errBlocked
	}
	var lines []string
	var walk func(*parser.Node, bool)
	walk = func(n *parser.Node, article bool) {
		if n.Type == parser.ElementNode {
			if excluded(n) {
				return
			}
			switch n.Data {
			case "head", "aside", "footer", "header", "nav", "form", "script", "style", "template", "noscript", "dialog", "iframe", "svg", "blockquote", "figure", "del", "s", "button", "details", "table":
				return
			}
			body, paragraph := editorial(n)
			article = article || body
			if article && (paragraph || body) {
				// A container may itself be one paragraph. Never split a mixed or
				// unsupported paragraph into smaller, potentially misleading pieces.
				var b strings.Builder
				if inlineText(&b, n) {
					text := strings.Join(strings.Fields(b.String()), " ")
					if usable(text) {
						lines = append(lines, text)
					}
					return
				}
				if paragraph {
					return
				}
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child, article)
		}
	}
	walk(doc, false)
	return strings.Join(lines, "\n"), nil
}

// Accept exact structural markers, not arbitrary divs or partial class names.
func editorial(n *parser.Node) (body, paragraph bool) {
	switch n.Data {
	case "p":
		paragraph = true
	case "article", "main":
		body = true
	case "div", "section": // publishers also use schema.org, ARIA and named containers
	default:
		return false, false
	}
	for _, a := range n.Attr {
		switch a.Key {
		case "itemprop":
			body = body || slices.Contains(strings.Fields(a.Val), "articleBody")
		case "role":
			switch a.Val {
			case "main", "article":
				body = true
			case "paragraph":
				paragraph = true
			}
		case "class", "id":
			for _, token := range strings.Fields(strings.ToLower(a.Val)) {
				switch token {
				case "article-body", "article__body", "article_body", "article-text", "article__text", "article-content", "article__content", "entry-content", "post-content", "news-text", "news__text", "news-detail__text":
					body = true
				case "article__paragraph", "article-paragraph", "news__paragraph":
					paragraph = true
				}
			}
		}
	}
	return body, paragraph
}

func excluded(n *parser.Node) bool {
	for _, a := range n.Attr {
		switch a.Key {
		case "hidden", "inert", "style":
			return true
		case "role":
			switch strings.ToLower(a.Val) {
			case "navigation", "complementary", "banner", "contentinfo", "dialog", "menu":
				return true
			}
		case "aria-hidden":
			if strings.EqualFold(a.Val, "true") {
				return true
			}
		case "class", "id":
			s := strings.ToLower(a.Val)
			for _, marker := range []string{"comment", "hidden", "advert", "related", "recommend", "promo", "sidebar", "share"} {
				if strings.Contains(s, marker) {
					return true
				}
			}
		}
	}
	return false
}

func inlineText(b *strings.Builder, n *parser.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch c.Type {
		case parser.TextNode:
			b.WriteString(c.Data)
		case parser.ElementNode:
			switch c.Data {
			case "b", "strong", "i", "em", "span", "a", "mark", "time", "abbr", "sup", "sub", "cite", "q", "u", "small":
				if excluded(c) || !inlineText(b, c) {
					return false
				}
			default:
				return false
			}
		default:
			return false
		}
	}
	return true
}

var letters = regexp.MustCompile(`\p{L}{3}`)

// A source paragraph is only read by the model, so any language and length
// of ordinary prose is accepted. The published text is checked in summary.
func usable(s string) bool {
	n := len(strings.Fields(s))
	return n >= 6 && n <= 160 && utf8.RuneCountInString(s) <= 1200 && letters.MatchString(s)
}

var cyrillic = regexp.MustCompile(`[а-яё]`)
var number = regexp.MustCompile(`[0-9]+(?:[.,][0-9]+)?`)

// summary accepts a short Russian retelling. Every number must be present in
// the source text, so the model cannot invent a figure, a year or a percentage.
func summary(text, source string) string {
	text = strings.Trim(strings.Join(strings.Fields(text), " "), "«»\"“”„ ")
	if n := utf8.RuneCountInString(text); n < 40 || n > 420 || !cyrillic.MatchString(text) || embeddedLink.MatchString(text) || strings.ContainsAny(text, "<>") {
		return ""
	}
	plain := strings.ReplaceAll(strings.ReplaceAll(source, ",", ""), "\u00a0", " ")
	for _, n := range number.FindAllString(text, -1) {
		if !strings.Contains(plain, strings.ReplaceAll(n, ",", ".")) && !strings.Contains(source, n) {
			return ""
		}
	}
	return text
}

type extraction struct {
	items                             []Item
	reads, pages, blocked, duplicates int
}

// Only server-side reads can produce candidates. Never pass the generated
// search summary, snippets or URLs from the writer to the renderer.
// One candidate is the opening of one article.
func collect(ctx context.Context, sources []string, history []Item, read Reader) extraction {
	seen := map[string]bool{}
	for _, i := range history {
		seen[canonical(i.URL)] = true
		seen[norm(i.Text)] = true
	}
	var result extraction
	for _, raw := range sources {
		if result.reads >= 8 || ctx.Err() != nil {
			break
		}
		if !articleURL(raw) {
			result.blocked++
			continue
		}
		if seen[canonical(raw)] {
			result.duplicates++
			continue
		}
		seen[canonical(raw)] = true
		result.reads++
		page, e := read(ctx, raw)
		if e != nil {
			continue
		}
		result.pages++
		var lines []string
		size := 0
		for line := range strings.SplitSeq(page, "\n") {
			if !usable(line) {
				continue
			}
			if size += utf8.RuneCountInString(line); size > 2400 {
				break
			}
			lines = append(lines, line)
			if len(lines) == 8 {
				break
			}
		}
		text := strings.Join(lines, "\n")
		if text == "" {
			continue
		}
		if seen[norm(text)] {
			result.duplicates++
			continue
		}
		seen[norm(text)] = true
		result.items = append(result.items, Item{URL: raw, Text: text})
	}
	return result
}

// Pick is the model's choice of a candidate and its retelling in Russian.
type Pick struct {
	ID   int    `json:"id"`
	Text string `json:"text"`
}

// The address always comes from the page that was read, never from the model.
func selectItems(items []Item, picks []Pick, limit int) []Item {
	seen := map[string]bool{}
	var selected []Item
	for _, p := range picks {
		if p.ID <= 0 || p.ID > len(items) {
			continue
		}
		i := items[p.ID-1]
		text := summary(p.Text, i.Text)
		if seen[i.URL] || text == "" {
			continue
		}
		seen[i.URL] = true
		selected = append(selected, Item{URL: i.URL, Text: text})
		if len(selected) == limit {
			break
		}
	}
	return selected
}

func Render(items []Item) string {
	var lines []string
	for _, i := range items {
		label := "Источник"
		if u, e := url.Parse(i.URL); e == nil && publisher(u.Hostname()) != "" {
			label += ": " + publisher(u.Hostname())
		}
		lines = append(lines, html.EscapeString(i.Text)+"\n"+`<a href="`+html.EscapeString(i.URL)+`">`+label+`</a>`)
	}
	return strings.Join(lines, "\n\n")
}
