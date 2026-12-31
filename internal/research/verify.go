package research

import (
	"context"
	"errors"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	parser "golang.org/x/net/html"
)

type Item struct{ Topic, URL, Text, Author, Quote string }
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
	CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 4 || !safeURL(r.URL.String()) {
			return errBlocked
		}
		return nil
	},
}

func ReadPage(ctx context.Context, raw string) (string, error) {
	if !safeURL(raw) {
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
	if res.StatusCode != 200 {
		return "", errBlocked
	}
	z := parser.NewTokenizer(io.LimitReader(res.Body, 2<<20))
	var b strings.Builder
	skip := false
	for {
		switch z.Next() {
		case parser.ErrorToken:
			if z.Err() != io.EOF {
				return "", errBlocked
			}
			return b.String(), nil
		case parser.StartTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "style", "script", "noscript":
				skip = true
			}
		case parser.EndTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "style", "script", "noscript":
				skip = false
			}
		case parser.TextToken:
			if !skip {
				b.Write(z.Text())
				b.WriteByte(' ')
			}
		}
	}
}

func norm(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
func canonical(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.Fragment = ""
	u.Host = strings.ToLower(u.Host)
	return u.String()
}

// Telegram auto-links URLs even in escaped plain text.
var embeddedLink = regexp.MustCompile(`(?i)(?:[a-z]+://|www\.|[\p{L}\d-]+\.[\p{L}]{2,}\b|@[a-z0-9_]{4,})`)

func Filter(ctx context.Context, items []Item, sources map[string]bool, history []Item, quote bool, limit int, read Reader) []Item {
	seen := map[string]bool{}
	mark := func(i Item) { seen[canonical(i.URL)] = true; seen[norm(i.Topic)] = true }
	for _, i := range history {
		mark(i)
	}
	var passed []Item
	for _, i := range items {
		if !sources[i.URL] || !safeURL(i.URL) || seen[canonical(i.URL)] || seen[norm(i.Topic)] {
			continue
		}
		if norm(i.Topic) == "" || norm(i.Text) == "" || embeddedLink.MatchString(i.Text) ||
			utf8.RuneCountInString(i.Text) > 650 || len(i.Topic) > 400 {
			continue
		}
		page, e := read(ctx, i.URL)
		if e != nil {
			continue
		}
		if quote || i.Quote != "" {
			page = norm(page)
			if norm(i.Author) == "" || utf8.RuneCountInString(norm(i.Quote)) < 8 || !strings.Contains(page, norm(i.Author)) || !strings.Contains(page, norm(i.Quote)) {
				continue
			}
		}
		mark(i)
		passed = append(passed, i)
		if len(passed) == limit {
			break
		}
	}
	return passed
}

var numbers = regexp.MustCompile(`[-+]?\d+(?:[.,]\d+)?`)

func WeatherOK(phrase, forecast string) bool {
	if phrase == "" || forecast == "" || embeddedLink.MatchString(phrase) || utf8.RuneCountInString(phrase) > 200 {
		return false
	}
	normalize := func(s string) string { return strings.NewReplacer("−", "-", "+", "").Replace(s) }
	allowed := map[string]bool{}
	for _, n := range numbers.FindAllString(normalize(forecast), -1) {
		allowed[n] = true
	}
	for _, n := range numbers.FindAllString(normalize(phrase), -1) {
		if !allowed[n] {
			return false
		}
	}
	return true
}

func Render(items []Item) string {
	var lines []string
	for _, i := range items {
		lines = append(lines, html.EscapeString(i.Text)+` <a href="`+html.EscapeString(i.URL)+`">Источник</a>`)
	}
	return strings.Join(lines, "\n\n")
}
