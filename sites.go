package main

// رصد المواقع الإخبارية بخمس طبقات تعمل معًا:
//  1) RSS / Atom (اكتشاف تلقائي)   2) Sitemap XML (خرائط الموقع والأخبار)
//  3) قراءة صفحات الموقع (Scraping)  4) واجهة البيانات API (ووردبريس)
//  5) مراقبة تغييرات الصفحة
// الطبقات 1 و2 و4 تُدمج نتائجها في كل فحص (مع حذف المكرر)، و3 و5 احتياط عند تعذّرها.

import (
	"encoding/json"
	"errors"
	"hash/fnv"
	"html"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Method struct {
	Kind    string  `json:"kind"` // rss | sitemap | api | scrape | monitor
	URL     string  `json:"url"`
	OK      bool    `json:"ok"`
	Count   int     `json:"count"`
	Err     string  `json:"err"`
	Checked float64 `json:"checked"`
}

var methodOrder = map[string]int{"rss": 1, "sitemap": 2, "scrape": 3, "api": 4, "monitor": 5}

// ───────────────────────── الاكتشاف ─────────────────────────
func discoverSite(home, pageURL, pageText string, meta *Meta, directFeed string) []Method {
	var ms []Method
	// 1) RSS
	if directFeed != "" {
		ms = append(ms, Method{Kind: "rss", URL: directFeed})
	} else {
		cands := []string{}
		if meta != nil {
			cands = append(cands, meta.Feeds...)
		}
		for _, s := range []string{"/feed", "/rss", "/rss.xml", "/feed.xml", "/feeds/posts/default", "/index.xml", "/atom.xml", "/rss/index.xml", "/feed/rss"} {
			cands = append(cands, home+s)
		}
		seen := map[string]bool{}
		for _, c := range cands {
			if seen[c] {
				continue
			}
			seen[c] = true
			fp, err := fetch(c, 12*time.Second, 0)
			if err != nil || !isFeed(fp.Text) {
				continue
			}
			if f, err := parseFeed(fp.Text); err == nil && len(f.Items) > 0 {
				ms = append(ms, Method{Kind: "rss", URL: c})
				break
			}
		}
	}
	// 2) Sitemap
	if sm := findSitemap(home); sm != "" {
		ms = append(ms, Method{Kind: "sitemap", URL: sm})
	}
	// 4) API (ووردبريس)
	if wp := findWPAPI(home, pageText); wp != "" {
		ms = append(ms, Method{Kind: "api", URL: wp})
	}
	// 3 و 5) قراءة الصفحة ومراقبتها — متاحة دائمًا كاحتياط
	if pageURL == "" {
		pageURL = home + "/"
	}
	ms = append(ms, Method{Kind: "scrape", URL: pageURL}, Method{Kind: "monitor", URL: pageURL})
	sort.SliceStable(ms, func(i, j int) bool { return methodOrder[ms[i].Kind] < methodOrder[ms[j].Kind] })
	return ms
}

var reRobotsSitemap = regexp.MustCompile(`(?im)^\s*sitemap:\s*(\S+)`)

func findSitemap(home string) string {
	var cands []string
	if p, err := fetch(home+"/robots.txt", 10*time.Second, 200000); err == nil {
		for _, m := range reRobotsSitemap.FindAllStringSubmatch(p.Text, -1) {
			cands = append(cands, m[1])
		}
	}
	// نفضّل خرائط الأخبار لأنها الأحدث
	sort.SliceStable(cands, func(i, j int) bool { return strings.Contains(cands[i], "news") && !strings.Contains(cands[j], "news") })
	cands = append(cands, home+"/news-sitemap.xml", home+"/sitemap-news.xml", home+"/sitemap_news.xml",
		home+"/sitemap_index.xml", home+"/sitemap.xml", home+"/wp-sitemap.xml", home+"/post-sitemap.xml")
	for _, c := range cands {
		p, err := fetch(c, 12*time.Second, 4<<20)
		if err != nil {
			continue
		}
		h := strings.ToLower(p.Text[:min(len(p.Text), 2000)])
		if strings.Contains(h, "<urlset") || strings.Contains(h, "<sitemapindex") {
			return c
		}
	}
	return ""
}

func findWPAPI(home, pageText string) string {
	if !strings.Contains(pageText, "wp-json") && !strings.Contains(pageText, "api.w.org") && !strings.Contains(pageText, "wp-content") {
		return ""
	}
	u := home + "/wp-json/wp/v2/posts?per_page=20&_fields=id,date_gmt,link,title,excerpt,jetpack_featured_media_url,yoast_head_json.og_image"
	p, err := fetch(u, 15*time.Second, 0)
	if err != nil || !strings.HasPrefix(strings.TrimSpace(p.Text), "[") {
		return ""
	}
	return u
}

// ───────────────────────── الجلب ─────────────────────────
func fetchRSS(u string) ([]RawItem, error) {
	p, err := fetch(u, 0, 0)
	if err != nil {
		return nil, err
	}
	f, err := parseFeed(p.Text)
	if err != nil {
		return nil, errors.New("تغذية غير صالحة")
	}
	return f.Items, nil
}

func fetchWPAPI(u string) ([]RawItem, error) {
	p, err := fetch(u, 0, 0)
	if err != nil {
		return nil, err
	}
	var posts []struct {
		ID      int64  `json:"id"`
		Date    string `json:"date_gmt"`
		Link    string `json:"link"`
		Title   struct{ Rendered string } `json:"title"`
		Excerpt struct{ Rendered string } `json:"excerpt"`
		Img     string `json:"jetpack_featured_media_url"`
		Yoast   struct {
			OG []struct{ URL string } `json:"og_image"`
		} `json:"yoast_head_json"`
	}
	if err := json.Unmarshal(p.Body, &posts); err != nil {
		return nil, errors.New("استجابة API غير صالحة")
	}
	var out []RawItem
	for _, x := range posts {
		img := x.Img
		if img == "" && len(x.Yoast.OG) > 0 {
			img = x.Yoast.OG[0].URL
		}
		pub := parseDate(x.Date + "Z")
		out = append(out, RawItem{GUID: x.Link, Link: x.Link, Title: stripHTML(x.Title.Rendered),
			Summary: cut(stripHTML(x.Excerpt.Rendered), 1500), Image: img, Published: pub})
	}
	return out, nil
}

// fetchSitemap يقرأ خريطة الموقع (أو فهرسها) ويعيد أحدث الروابط.
func fetchSitemap(u string, depth int) ([]RawItem, error) {
	p, err := fetch(u, 0, 6<<20)
	if err != nil {
		return nil, err
	}
	root, err := parseXML(p.Text)
	if err != nil {
		return nil, errors.New("خريطة موقع غير صالحة")
	}
	var idx []*xnode
	var urls []*xnode
	var walk func(n *xnode)
	walk = func(n *xnode) {
		for _, c := range n.Children {
			switch c.Name {
			case "sitemap":
				idx = append(idx, c)
			case "url":
				urls = append(urls, c)
			default:
				walk(c)
			}
		}
	}
	walk(root)
	if len(urls) == 0 && len(idx) > 0 && depth < 2 {
		// نختار أحدث خريطتين فرعيتين (تفضيل خرائط الأخبار والمقالات)
		type sm struct {
			loc string
			mod float64
		}
		var list []sm
		for _, s := range idx {
			loc, mod := "", 0.0
			for _, c := range s.Children {
				if c.Name == "loc" {
					loc = strings.TrimSpace(c.Text)
				} else if c.Name == "lastmod" {
					mod = parseDate(strings.TrimSpace(c.Text))
				}
			}
			l := strings.ToLower(loc)
			if strings.Contains(l, "news") {
				mod += 1e10
			}
			if strings.Contains(l, "post") || strings.Contains(l, "article") {
				mod += 1e9
			}
			if strings.Contains(l, "tag") || strings.Contains(l, "categor") || strings.Contains(l, "author") || strings.Contains(l, "page-sitemap") {
				mod -= 1e10
			}
			if loc != "" {
				list = append(list, sm{loc, mod})
			}
		}
		sort.Slice(list, func(i, j int) bool { return list[i].mod > list[j].mod })
		var out []RawItem
		for i := 0; i < len(list) && i < 2; i++ {
			if r, err := fetchSitemap(list[i].loc, depth+1); err == nil {
				out = append(out, r...)
			}
		}
		return out, nil
	}
	var out []RawItem
	for _, n := range urls {
		it := RawItem{}
		for _, c := range n.Children {
			switch c.Name {
			case "loc":
				it.Link = strings.TrimSpace(c.Text)
			case "lastmod":
				if it.Published == 0 {
					it.Published = parseDate(strings.TrimSpace(c.Text))
				}
			case "news":
				for _, g := range c.Children {
					if g.Name == "title" {
						it.Title = strings.TrimSpace(html.UnescapeString(g.Text))
					} else if g.Name == "publication_date" {
						it.Published = parseDate(strings.TrimSpace(g.Text))
					}
				}
			case "image":
				for _, g := range c.Children {
					if g.Name == "loc" && it.Image == "" {
						it.Image = strings.TrimSpace(g.Text)
					}
				}
			}
		}
		if it.Link != "" {
			it.GUID = it.Link
			out = append(out, it)
		}
	}
	// الأحدث أولًا، ونكتفي بآخر 60 رابطًا
	sort.SliceStable(out, func(i, j int) bool { return out[i].Published > out[j].Published })
	if len(out) > 60 {
		out = out[:60]
	}
	return out, nil
}

// مراقبة تغييرات الصفحة: كل فقرة/سطر جديد لم يكن في المرة السابقة يصبح مادة.
func monitorPage(u string, prev []uint32) ([]RawItem, []uint32, error) {
	p, err := fetch(u, 0, 0)
	if err != nil {
		return nil, prev, err
	}
	text := stripHTML(regexp.MustCompile(`(?is)<(nav|footer|header|aside|form)[^>]*>.*?</(nav|footer|header|aside|form)>`).ReplaceAllString(p.Text, " "))
	old := map[uint32]bool{}
	for _, h := range prev {
		old[h] = true
	}
	var hashes []uint32
	var out []RawItem
	seen := map[uint32]bool{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if n := len([]rune(line)); n < 30 || n > 600 {
			continue
		}
		h := fnv.New32a()
		h.Write([]byte(norm(line)))
		v := h.Sum32()
		if seen[v] {
			continue
		}
		seen[v] = true
		hashes = append(hashes, v)
		if len(prev) > 0 && !old[v] {
			out = append(out, RawItem{GUID: "chg:" + u + ":" + itoa(v), Title: firstLine(line), Summary: line, Link: u})
		}
		if len(hashes) >= 1500 {
			break
		}
	}
	return out, hashes, nil
}

func itoa(v uint32) string { return strconv.FormatUint(uint64(v), 10) }

func normLink(l string) string {
	u, err := url.Parse(strings.TrimSpace(l))
	if err != nil {
		return l
	}
	u.Fragment = ""
	q := u.Query()
	for k := range q {
		if strings.HasPrefix(k, "utm_") || k == "fbclid" || k == "amp" {
			q.Del(k)
		}
	}
	u.RawQuery = q.Encode()
	u.Host = strings.TrimPrefix(strings.ToLower(u.Host), "www.")
	u.Scheme = "https"
	return strings.TrimRight(u.String(), "/")
}

// isKnown هل سبق حفظ هذه المادة؟
func (a *App) isKnown(sid int64, guid string) bool {
	a.store.mu.RLock()
	defer a.store.mu.RUnlock()
	return a.store.guidIndex[guidKey(sid, cut(guid, 500))] || a.store.linkIndex[guidKey(sid, normLink(guid))]
}

// enrich يجلب العنوان والوصف والصورة من صفحة المقال للروابط الجديدة التي تنقصها.
func (a *App) enrich(sid int64, items []RawItem, limit int) {
	n := 0
	for i := range items {
		it := &items[i]
		if it.Summary != "" && it.Title != "" && it.Image != "" {
			continue
		}
		if a.isKnown(sid, it.GUID) || n >= limit {
			continue
		}
		n++
		p, err := fetch(it.Link, 12*time.Second, 1500000)
		if err != nil {
			continue
		}
		m := pageMeta(p.Text, p.FinalURL)
		if it.Title == "" {
			it.Title = firstNonEmpty(m.Props["og:title"], m.Props["twitter:title"], m.Name)
		}
		if it.Summary == "" {
			it.Summary = cut(firstNonEmpty(m.Props["og:description"], m.Props["description"]), 1500)
		}
		if it.Image == "" {
			it.Image = m.OGImage
		}
		if it.Published == 0 {
			it.Published = parseDate(firstNonEmpty(m.Props["article:published_time"], m.Props["datepublished"], m.Props["og:updated_time"]))
		}
	}
}

func slugTitle(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return link
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	s, _ := url.PathUnescape(parts[len(parts)-1])
	s = regexp.MustCompile(`\.(html?|php|aspx?)$`).ReplaceAllString(s, "")
	s = strings.NewReplacer("-", " ", "_", " ").Replace(s)
	if regexp.MustCompile(`^\d+$`).MatchString(s) || s == "" {
		return u.Host + u.Path
	}
	return s
}

// fetchSite ينفّذ الطبقات ويحدّث حالة كل طبقة.
func (a *App) fetchSite(src *Source) ([]RawItem, []Method, []uint32, error) {
	ms := append([]Method{}, src.Methods...)
	hashes := src.PageHashes
	merged := map[string]RawItem{}
	var order []string
	add := func(items []RawItem) {
		for _, it := range items {
			k := normLink(firstNonEmpty(it.Link, it.GUID))
			if old, ok := merged[k]; ok { // دمج: نكمل الحقول الناقصة
				if old.Title == "" {
					old.Title = it.Title
				}
				if old.Summary == "" {
					old.Summary = it.Summary
				}
				if old.Image == "" {
					old.Image = it.Image
				}
				if old.Published == 0 {
					old.Published = it.Published
				}
				merged[k] = old
				continue
			}
			it.GUID = k
			merged[k] = it
			order = append(order, k)
		}
	}
	run := func(i int) {
		m := &ms[i]
		var items []RawItem
		var err error
		switch m.Kind {
		case "rss":
			items, err = fetchRSS(m.URL)
		case "api":
			items, err = fetchWPAPI(m.URL)
		case "sitemap":
			items, err = fetchSitemap(m.URL, 0)
			if err == nil {
				// نُثري الروابط الجديدة فقط (حتى 10 في كل فحص)
				for j := range items {
					items[j].GUID = normLink(items[j].Link)
				}
				a.enrich(src.ID, items, 10)
			}
		case "scrape":
			items, err = fetchHTMLHeadlines(m.URL)
			if err == nil {
				for j := range items {
					items[j].GUID = normLink(items[j].Link)
				}
				a.enrich(src.ID, items, 8)
			}
		case "monitor":
			items, hashes, err = monitorPage(m.URL, hashes)
		}
		m.Checked = now()
		if err != nil {
			m.OK, m.Err, m.Count = false, cut(err.Error(), 200), 0
			return
		}
		m.OK, m.Err, m.Count = true, "", len(items)
		add(items)
	}
	primary := 0
	for i := range ms {
		if k := ms[i].Kind; k == "rss" || k == "sitemap" || k == "api" {
			run(i)
			if ms[i].OK && ms[i].Count > 0 {
				primary++
			}
		}
	}
	// الاحتياط: قراءة الصفحة إن لم تنجح الطبقات الأساسية، ثم مراقبة التغييرات
	for i := range ms {
		if ms[i].Kind != "scrape" {
			continue
		}
		if primary == 0 {
			run(i)
			if ms[i].OK && ms[i].Count > 0 {
				primary++
			}
		} else {
			ms[i].OK, ms[i].Err, ms[i].Count, ms[i].Checked = true, "احتياطي — يعمل تلقائيًا عند توقف الطبقات الأساسية", 0, now()
		}
	}
	for i := range ms {
		if ms[i].Kind == "monitor" {
			if primary == 0 || len(hashes) == 0 {
				run(i)
			} else {
				ms[i].Err, ms[i].OK = "احتياطي — يعمل عند توقف الطبقات الأخرى", true
			}
		}
	}
	var out []RawItem
	for _, k := range order {
		it := merged[k]
		if it.Title == "" {
			it.Title = slugTitle(it.Link)
		}
		out = append(out, it)
	}
	anyOK := false
	for _, m := range ms {
		if m.OK && m.Kind != "monitor" {
			anyOK = true
		}
	}
	if !anyOK && len(out) == 0 {
		msg := "تعذر الوصول للموقع"
		for _, m := range ms {
			if m.Err != "" {
				msg = m.Err
				break
			}
		}
		return nil, ms, hashes, errors.New(msg)
	}
	return out, ms, hashes, nil
}
