package main

import (
	"bytes"
	"crypto/tls"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const UA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"

var httpClient = &http.Client{
	Timeout: 25 * time.Second,
	Transport: &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		TLSClientConfig:     &tls.Config{},
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     60 * time.Second,
	},
}

type HTTPError struct{ Code int }

func (e *HTTPError) Error() string { return fmt.Sprintf("HTTP %d", e.Code) }

type Page struct {
	Body     []byte
	Text     string
	Type     string
	FinalURL string
}

var reMetaCharset = regexp.MustCompile(`(?i)<meta[^>]+charset=["']?([\w-]+)`)
var reXMLEnc = regexp.MustCompile(`(?i)<\?xml[^>]+encoding=["']([\w-]+)["']`)
var reCTCharset = regexp.MustCompile(`(?i)charset=([\w-]+)`)

func fetch(u string, timeout time.Duration, max int64) (*Page, error) {
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,application/rss+xml,application/atom+xml,*/*;q=0.8")
	req.Header.Set("Accept-Language", "ar,en;q=0.8")
	c := *httpClient
	if timeout > 0 {
		c.Timeout = timeout
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, friendlyNetErr(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, &HTTPError{resp.StatusCode}
	}
	if max <= 0 {
		max = 8 << 20
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, max))
	if err != nil {
		return nil, err
	}
	p := &Page{Body: body, Type: resp.Header.Get("Content-Type"), FinalURL: resp.Request.URL.String()}
	cs := ""
	if m := reCTCharset.FindStringSubmatch(p.Type); m != nil {
		cs = m[1]
	} else if m := reXMLEnc.FindSubmatch(body[:min(len(body), 300)]); m != nil {
		cs = string(m[1])
	} else if m := reMetaCharset.FindSubmatch(body[:min(len(body), 4000)]); m != nil {
		cs = string(m[1])
	}
	p.Text = decodeBytes(body, cs)
	return p, nil
}

func friendlyNetErr(err error) error {
	s := err.Error()
	switch {
	case strings.Contains(s, "no such host"):
		return errors.New("لا يمكن الوصول للموقع (تحقق من الرابط أو الإنترنت)")
	case strings.Contains(s, "Timeout") || strings.Contains(s, "timeout"):
		return errors.New("انتهت مهلة الاتصال بالموقع")
	case strings.Contains(s, "refused"):
		return errors.New("رفض الموقع الاتصال")
	}
	return err
}

// ───────────────────────── تحليل صفحات HTML ─────────────────────────
var (
	reMetaTag = regexp.MustCompile(`(?is)<meta\s[^>]*>`)
	reLinkTag = regexp.MustCompile(`(?is)<link\s[^>]*>`)
	reAttr    = regexp.MustCompile(`(?is)([a-zA-Z_:-]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	reTitle   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reAnchor  = regexp.MustCompile(`(?is)<a\s[^>]*?href\s*=\s*["']([^"']+)["'][^>]*>(.*?)</a>`)
)

func attrs(tag string) map[string]string {
	m := map[string]string{}
	for _, a := range reAttr.FindAllStringSubmatch(tag, -1) {
		v := a[2] + a[3] + a[4]
		m[strings.ToLower(a[1])] = html.UnescapeString(v)
	}
	return m
}

type Meta struct {
	Name, Description, Icon, OGImage, Favicon string
	Feeds                                     []string
	Props                                     map[string]string
	Anchors                                   [][2]string
}

func resolve(base, ref string) string {
	b, err := url.Parse(base)
	if err != nil {
		return ref
	}
	r, err := url.Parse(strings.TrimSpace(ref))
	if err != nil {
		return ref
	}
	return b.ResolveReference(r).String()
}

func pageMeta(text, base string) *Meta {
	m := &Meta{Props: map[string]string{}}
	// بعض المواقع (مثل يوتيوب) تضع وسوم og في آخر الصفحة، لذا نفحص الصفحة كاملة
	head := text
	if len(head) > 4000000 {
		head = head[:4000000]
	}
	for _, t := range reMetaTag.FindAllString(head, -1) {
		a := attrs(t)
		key := strings.ToLower(a["property"] + a["name"] + a["itemprop"])
		if key != "" && a["content"] != "" {
			if _, ok := m.Props[key]; !ok {
				m.Props[key] = a["content"]
			}
		}
	}
	title := ""
	if t := reTitle.FindStringSubmatch(head); t != nil {
		title = strings.TrimSpace(html.UnescapeString(stripHTML(t[1])))
	}
	m.Name = firstNonEmpty(m.Props["og:site_name"], m.Props["og:title"], m.Props["twitter:title"], title)
	m.Description = firstNonEmpty(m.Props["og:description"], m.Props["description"])
	if og := firstNonEmpty(m.Props["og:image"], m.Props["og:image:url"], m.Props["twitter:image"]); og != "" {
		m.OGImage = resolve(base, og)
	}
	var links []map[string]string
	for _, t := range reLinkTag.FindAllString(head, -1) {
		links = append(links, attrs(t))
	}
	for _, l := range links {
		rel := strings.ToLower(l["rel"])
		if strings.Contains(rel, "apple-touch-icon") && l["href"] != "" {
			m.Icon = resolve(base, l["href"])
			break
		}
	}
	for _, l := range links {
		rel := strings.ToLower(l["rel"])
		if strings.Contains(rel, "icon") && l["href"] != "" && !strings.Contains(rel, "mask") {
			m.Favicon = resolve(base, l["href"])
			if !strings.Contains(m.Favicon, ".svg") {
				break
			}
		}
		t := strings.ToLower(l["type"])
		if strings.Contains(rel, "alternate") && (strings.Contains(t, "rss") || strings.Contains(t, "atom")) && l["href"] != "" {
			m.Feeds = append(m.Feeds, resolve(base, l["href"]))
		}
	}
	for _, l := range links { // تأكد من جمع كل التغذيات
		rel, t := strings.ToLower(l["rel"]), strings.ToLower(l["type"])
		if strings.Contains(rel, "alternate") && (strings.Contains(t, "rss") || strings.Contains(t, "atom")) && l["href"] != "" {
			f := resolve(base, l["href"])
			if !contains(m.Feeds, f) {
				m.Feeds = append(m.Feeds, f)
			}
		}
	}
	if m.Favicon == "" {
		m.Favicon = resolve(base, "/favicon.ico")
	}
	m.Name = cut(html.UnescapeString(strings.TrimSpace(m.Name)), 120)
	m.Description = cut(html.UnescapeString(strings.TrimSpace(m.Description)), 400)
	for _, a := range reAnchor.FindAllStringSubmatch(text, 3000) {
		label := strings.TrimSpace(reSpaces.ReplaceAllString(stripHTML(a[2]), " "))
		m.Anchors = append(m.Anchors, [2]string{html.UnescapeString(a[1]), label})
	}
	return m
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// ───────────────────────── تحليل RSS / Atom ─────────────────────────
type xnode struct {
	Name     string
	Attr     map[string]string
	Text     string
	Children []*xnode
}

func (n *xnode) child(name string) *xnode {
	for _, c := range n.Children {
		if c.Name == name {
			return c
		}
	}
	return nil
}

var reXMLDecl = regexp.MustCompile(`^\s*<\?xml[^>]*\?>`)

func parseXML(text string) (*xnode, error) {
	text = strings.TrimLeft(text, "\uFEFF \r\n\t")
	text = reXMLDecl.ReplaceAllString(text, "")
	d := xml.NewDecoder(strings.NewReader(text))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	root := &xnode{Name: "#root"}
	stack := []*xnode{root}
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			if len(root.Children) > 0 {
				break
			}
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &xnode{Name: strings.ToLower(t.Name.Local), Attr: map[string]string{}}
			for _, a := range t.Attr {
				n.Attr[strings.ToLower(a.Name.Local)] = a.Value
			}
			parent := stack[len(stack)-1]
			parent.Children = append(parent.Children, n)
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			stack[len(stack)-1].Text += string(t)
		}
	}
	return root, nil
}

type RawItem struct {
	GUID, Title, Summary, Link, Image string
	Published                         float64
}

type Feed struct {
	Title, Image string
	Items        []RawItem
}

var reImgSrc = regexp.MustCompile(`(?i)<img[^>]+src=["']([^"']+)`)

func isFeed(text string) bool {
	h := strings.ToLower(text[:min(len(text), 1000)])
	return strings.Contains(h, "<rss") || strings.Contains(h, "<feed") || strings.Contains(h, "<rdf")
}

func parseFeed(text string) (*Feed, error) {
	root, err := parseXML(text)
	if err != nil {
		return nil, err
	}
	f := &Feed{}
	var chans []*xnode
	var walk func(n *xnode)
	var entries []*xnode
	walk = func(n *xnode) {
		for _, c := range n.Children {
			switch c.Name {
			case "channel", "feed":
				chans = append(chans, c)
			case "item", "entry":
				entries = append(entries, c)
				continue
			}
			walk(c)
		}
	}
	walk(root)
	if len(chans) > 0 {
		ch := chans[0]
		if t := ch.child("title"); t != nil {
			f.Title = strings.TrimSpace(stripHTML(t.Text))
		}
		if im := ch.child("image"); im != nil {
			if u := im.child("url"); u != nil {
				f.Image = strings.TrimSpace(u.Text)
			}
		}
		if f.Image == "" {
			for _, k := range []string{"logo", "icon"} {
				if c := ch.child(k); c != nil {
					f.Image = strings.TrimSpace(c.Text)
					break
				}
			}
		}
	}
	for _, e := range entries {
		it := RawItem{}
		content := ""
		for _, c := range e.Children {
			txt := strings.TrimSpace(c.Text)
			switch c.Name {
			case "title":
				it.Title = stripHTML(txt)
			case "link":
				href := c.Attr["href"]
				rel := c.Attr["rel"]
				if href != "" && (rel == "" || rel == "alternate") {
					it.Link = href
				} else if href != "" && it.Link == "" {
					it.Link = href
				} else if txt != "" && it.Link == "" {
					it.Link = txt
				}
			case "description", "summary":
				if content == "" {
					content = txt
				}
			case "encoded":
				if txt != "" {
					content = txt
				}
			case "content":
				if c.Attr["url"] != "" {
					if it.Image == "" && !strings.Contains(c.Attr["medium"]+c.Attr["type"], "video") {
						it.Image = c.Attr["url"]
					}
				} else if txt != "" {
					content = txt
				}
			case "guid", "id":
				it.GUID = txt
			case "pubdate", "published", "updated", "date", "issued":
				if it.Published == 0 {
					it.Published = parseDate(txt)
				}
			case "thumbnail":
				if it.Image == "" {
					it.Image = c.Attr["url"]
				}
			case "enclosure":
				if it.Image == "" && strings.Contains(c.Attr["type"], "image") {
					it.Image = c.Attr["url"]
				}
			case "group":
				for _, g := range c.Children {
					if g.Name == "thumbnail" && it.Image == "" {
						it.Image = g.Attr["url"]
					} else if g.Name == "description" && content == "" {
						content = g.Text
					}
				}
			}
		}
		if strings.Contains(content, "&lt;") {
			content = html.UnescapeString(content)
		}
		if it.Image == "" {
			if m := reImgSrc.FindStringSubmatch(content); m != nil {
				it.Image = html.UnescapeString(m[1])
			}
		}
		it.Summary = cut(stripHTML(content), 1500)
		if it.GUID == "" {
			it.GUID = firstNonEmpty(it.Link, it.Title)
		}
		if it.Title != "" || it.Summary != "" {
			if it.Title == "" {
				it.Title = firstLine(it.Summary)
			}
			f.Items = append(f.Items, it)
		}
	}
	return f, nil
}

// ───────────────────────── تيليجرام (القنوات العامة) ─────────────────────────
var (
	reTGChan  = regexp.MustCompile(`(?i)(?:t\.me|telegram\.me)/(?:s/)?([A-Za-z0-9_]{4,})`)
	reTGPost  = regexp.MustCompile(`data-post="([^"]+)"`)
	reTGText  = regexp.MustCompile(`(?s)<div class="tgme_widget_message_text[^"]*"[^>]*>(.*?)</div>`)
	reTGTime  = regexp.MustCompile(`<time[^>]+datetime="([^"]+)"`)
	reTGImg   = regexp.MustCompile(`tgme_widget_message_(?:photo_wrap|video_thumb)[^>]+background-image:url\('([^']+)'\)`)
	reTGSplit = regexp.MustCompile(`<div class="tgme_widget_message_wrap`)
)

func tgChannel(u string) string {
	if m := reTGChan.FindStringSubmatch(u); m != nil {
		return m[1]
	}
	return ""
}

func fetchTelegram(ch string) (*Meta, []RawItem, error) {
	p, err := fetch("https://t.me/s/"+ch, 0, 0)
	if err != nil {
		return nil, nil, err
	}
	meta := pageMeta(p.Text, p.FinalURL)
	var items []RawItem
	for _, b := range reTGSplit.Split(p.Text, -1)[1:] {
		post := reTGPost.FindStringSubmatch(b)
		if post == nil {
			continue
		}
		body := ""
		if m := reTGText.FindStringSubmatch(b); m != nil {
			body = stripHTML(m[1])
		}
		it := RawItem{GUID: post[1], Summary: cut(body, 1500), Link: "https://t.me/" + post[1]}
		it.Title = firstLine(body)
		if it.Title == "" {
			it.Title = "(وسائط بدون نص)"
		}
		if m := reTGTime.FindStringSubmatch(b); m != nil {
			it.Published = parseDate(m[1])
		}
		if m := reTGImg.FindStringSubmatch(b); m != nil {
			it.Image = m[1]
		}
		items = append(items, it)
	}
	return meta, items, nil
}

// ───────────────────────── عناوين صفحة موقع بلا RSS ─────────────────────────
var reSkipPath = regexp.MustCompile(`(?i)/(tag|tags|category|categories|author|page|search|login|contact|about)/`)

func fetchHTMLHeadlines(u string) ([]RawItem, error) {
	p, err := fetch(u, 0, 0)
	if err != nil {
		return nil, err
	}
	meta := pageMeta(p.Text, p.FinalURL)
	base, _ := url.Parse(p.FinalURL)
	seen := map[string]bool{}
	var out []RawItem
	for _, a := range meta.Anchors {
		label := a[1]
		if n := len([]rune(label)); n < 25 || n > 300 {
			continue
		}
		link := resolve(p.FinalURL, a[0])
		pl, err := url.Parse(link)
		if err != nil || pl.Host != base.Host || seen[link] || pl.Path == "" || pl.Path == "/" || reSkipPath.MatchString(pl.Path) {
			continue
		}
		seen[link] = true
		out = append(out, RawItem{GUID: link, Title: label, Link: link})
		if len(out) >= 80 {
			break
		}
	}
	return out, nil
}

func bytesHasPrefix(b []byte, p string) bool { return bytes.HasPrefix(b, []byte(p)) }
