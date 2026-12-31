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

// Only exact editorial hosts, never a wildcard or a model-provided domain.
var publishers = []string{"nplus1.ru", "elementy.ru", "www.nkj.ru", "news.itmo.ru", "www.msu.ru", "new.ras.ru"}

func articleURL(raw string) bool {
	if !safeURL(raw) {
		return false
	}
	u, _ := url.Parse(raw)
	return slices.Contains(publishers, strings.ToLower(u.Hostname())) && len(u.Path) > 1 && u.Fragment == ""
}

func ReadPage(ctx context.Context, raw string) (string, error) {
	if !articleURL(raw) {
		return "", errBlocked
	}
	req, e := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if e != nil {
		return "", errBlocked
	}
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
			case "article", "main":
				article = true
			case "head", "aside", "footer", "header", "nav", "form", "script", "style", "template", "noscript", "dialog", "iframe", "svg":
				return
			case "p":
				if article {
					var b strings.Builder
					if inlineText(&b, n) {
						text := strings.Join(strings.Fields(b.String()), " ")
						if usable(text) {
							lines = append(lines, text)
						}
					}
				}
				return
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child, article)
		}
	}
	walk(doc, false)
	return strings.Join(lines, "\n"), nil
}

func excluded(n *parser.Node) bool {
	for _, a := range n.Attr {
		switch a.Key {
		case "hidden", "inert", "style":
			return true
		case "aria-hidden":
			if a.Val == "true" {
				return true
			}
		case "class", "id":
			s := strings.ToLower(a.Val)
			if strings.Contains(s, "comment") || strings.Contains(s, "hidden") || strings.Contains(s, "advert") {
				return true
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
			case "b", "strong", "i", "em", "span", "a":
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

var prose = regexp.MustCompile(`^[А-ЯЁ][А-Яа-яЁёA-Za-z0-9 ,.:()«»„“”%–—‑-]+\.$`)

func usable(s string) bool {
	n := len(strings.Fields(s))
	return n >= 4 && n <= 25 && utf8.RuneCountInString(s) <= 220 && prose.MatchString(s) && !embeddedLink.MatchString(s) && !strings.Contains(s, "...")
}

// Only server-side reads can produce candidates. Never pass the generated
// search summary, snippets or URLs from the writer to the renderer.
func collect(ctx context.Context, sources []string, history []Item, read Reader) []Item {
	seen := map[string]bool{}
	for _, i := range history {
		seen[canonical(i.URL)] = true
		seen[norm(i.Text)] = true
	}
	var items []Item
	reads := 0
	for _, raw := range sources {
		if reads >= 8 || ctx.Err() != nil {
			break
		}
		if !articleURL(raw) || seen[canonical(raw)] {
			continue
		}
		seen[canonical(raw)] = true
		reads++
		page, e := read(ctx, raw)
		if e != nil {
			continue
		}
		taken := 0
		for line := range strings.SplitSeq(page, "\n") {
			if !usable(line) || seen[norm(line)] {
				continue
			}
			seen[norm(line)] = true
			items = append(items, Item{URL: raw, Text: line})
			taken++
			if taken == 3 {
				break
			}
		}
	}
	return items
}

func selectItems(items []Item, ids []int, limit int) []Item {
	seen := map[string]bool{}
	var selected []Item
	for _, id := range ids {
		if id <= 0 || id > len(items) {
			continue
		}
		i := items[id-1]
		if seen[i.URL] {
			continue
		}
		seen[i.URL] = true
		selected = append(selected, i)
		if len(selected) == limit {
			break
		}
	}
	return selected
}

func Render(items []Item) string {
	var lines []string
	for _, i := range items {
		lines = append(lines, "«"+html.EscapeString(i.Text)+"» "+`<a href="`+html.EscapeString(i.URL)+`">Источник</a>`)
	}
	return strings.Join(lines, "\n\n")
}
