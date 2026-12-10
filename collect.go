package main

import (
	"html"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var PLATFORM_NAMES = map[string]string{
	"website": "موقع إلكتروني", "rss": "تغذية RSS", "telegram": "تيليجرام", "youtube": "يوتيوب",
	"facebook": "فيسبوك", "x": "منصة X", "instagram": "إنستغرام", "tiktok": "تيك توك", "gnews": "Google News",
}

func detectPlatform(u string) string {
	l := strings.ToLower(u)
	switch {
	case strings.Contains(l, "t.me/") || strings.Contains(l, "telegram.me/"):
		return "telegram"
	case strings.Contains(l, "youtube.com") || strings.Contains(l, "youtu.be"):
		return "youtube"
	case strings.Contains(l, "facebook.com") || strings.Contains(l, "fb.com") || strings.Contains(l, "fb.me"):
		return "facebook"
	case strings.Contains(l, "twitter.com") || strings.Contains(l, "://x.com") || strings.Contains(l, "www.x.com"):
		return "x"
	case strings.Contains(l, "instagram.com"):
		return "instagram"
	case strings.Contains(l, "tiktok.com"):
		return "tiktok"
	case strings.HasPrefix(l, "gnews:") || strings.Contains(l, "news.google."):
		return "gnews"
	}
	return "website"
}

func pathUser(raw string) string {
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	var parts []string
	for _, p := range strings.Split(u.Path, "/") {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	if parts[0] == "profile.php" {
		return u.Query().Get("id")
	}
	if (parts[0] == "pages" || parts[0] == "pg") && len(parts) > 1 {
		return parts[len(parts)-1]
	}
	return strings.TrimPrefix(parts[0], "@")
}

func normalizeURL(u string) string {
	u = strings.TrimSpace(u)
	if u == "" {
		return ""
	}
	if strings.HasPrefix(u, "@") && len(u) > 1 {
		return "https://t.me/" + u[1:]
	}
	if strings.EqualFold(u, "gnews") || strings.EqualFold(u, "gnews:") {
		return "gnews:"
	}
	if !regexp.MustCompile(`(?i)^[a-z]+:`).MatchString(u) {
		u = "https://" + u
	}
	return strings.TrimRight(u, "/")
}

// ───────────────────────── الصور الرمزية ─────────────────────────
func (a *App) saveAvatar(id int64, imgURL string) string {
	if imgURL == "" {
		return ""
	}
	p, err := fetch(imgURL, 20*time.Second, 3<<20)
	if err != nil || len(p.Body) < 60 {
		return ""
	}
	b, ct := p.Body, strings.ToLower(p.Type)
	ext := ".png"
	switch {
	case strings.Contains(ct, "jpeg") || strings.Contains(ct, "jpg") || bytesHasPrefix(b, "\xff\xd8\xff"):
		ext = ".jpg"
	case strings.Contains(ct, "svg") || bytesHasPrefix(b, "<svg"):
		ext = ".svg"
	case strings.Contains(ct, "icon") || bytesHasPrefix(b, "\x00\x00\x01\x00"):
		ext = ".ico"
	case strings.Contains(ct, "webp") || (len(b) > 12 && string(b[8:12]) == "WEBP"):
		ext = ".webp"
	case strings.Contains(ct, "gif"):
		ext = ".gif"
	case strings.Contains(ct, "html"):
		return ""
	}
	dir := filepath.Join(a.dataDir, "avatars")
	old, _ := filepath.Glob(filepath.Join(dir, fmt.Sprintf("%d.*", id)))
	for _, f := range old {
		os.Remove(f)
	}
	fn := fmt.Sprintf("%d%s", id, ext)
	if os.WriteFile(filepath.Join(dir, fn), b, 0o644) != nil {
		return ""
	}
	return fmt.Sprintf("/avatars/%s?v=%d", fn, time.Now().Unix())
}

// ───────────────────────── اكتشاف المصدر ─────────────────────────
type Discovery struct {
	Platform, Name, Username, Description, FeedURL, FetchMode, AvatarSrc string
	Methods                                                              []Method
}

var reYTAvatar = regexp.MustCompile(`"avatar":\{"thumbnails":\[\{"url":"([^"]+)"`)
var reLinkImage = regexp.MustCompile(`<link rel="image_src" href="([^"]+)"`)

// ytAvatar صورة القناة من بيانات الصفحة عند غياب og:image
func ytAvatar(text string) string {
	if m := reLinkImage.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	if m := reYTAvatar.FindStringSubmatch(text); m != nil {
		u := strings.ReplaceAll(m[1], `\u0026`, "&")
		if strings.HasPrefix(u, "//") {
			u = "https:" + u
		}
		return u
	}
	return ""
}

var reInvisible = regexp.MustCompile(`[\x{200e}\x{200f}\x{202a}-\x{202e}\x{2066}-\x{2069}]`)

// cleanSocialName ينظف عنوان صفحة الحساب ليبقى اسم الحساب فقط
func cleanSocialName(nm, user string) string {
	nm = reInvisible.ReplaceAllString(html.UnescapeString(nm), "")
	if i := strings.Index(nm, "•"); i >= 0 {
		nm = nm[:i]
	}
	nm = reSocialSuffix.ReplaceAllString(nm, "")
	nm = regexp.MustCompile(`\(\s*@[^)]*\)`).ReplaceAllString(nm, "")
	nm = strings.TrimSpace(strings.Trim(strings.TrimSpace(nm), "|-–·"))
	if nm == "" || strings.EqualFold(nm, "@"+user) {
		return user
	}
	return nm
}

var reYTChannel = regexp.MustCompile(`"(?:channelId|externalId)":"(UC[\w-]{20,})"`)
var reYTChannel2 = regexp.MustCompile(`channel/(UC[\w-]{20,})`)
var reSocialSuffix = regexp.MustCompile(`(?i)(\s*\(@[^)]*\))?\s*([|\-–]\s*(Facebook|X|Instagram|TikTok|Twitter).*|(على|on)\s+(X|Twitter|Instagram|TikTok|فيسبوك|Facebook))\s*$`)

func (a *App) discover(raw string) (*Discovery, error) {
	d := &Discovery{Platform: detectPlatform(raw)}
	switch d.Platform {
	case "gnews":
		d.Name, d.FetchMode = "Google News — بحث بالكلمات المفتاحية", "gnews"
		d.AvatarSrc = "https://www.google.com/s2/favicons?domain=news.google.com&sz=128"
		return d, nil
	case "telegram":
		ch := tgChannel(raw)
		if ch == "" {
			return nil, errors.New("رابط تيليجرام غير صحيح")
		}
		meta, _, err := fetchTelegram(ch)
		if err != nil {
			return nil, err
		}
		d.Username, d.FetchMode = "@"+ch, "telegram"
		d.Name = firstNonEmpty(meta.Props["og:title"], meta.Name, ch)
		d.Description, d.AvatarSrc = meta.Description, meta.OGImage
		return d, nil
	case "youtube":
		// يقبل رابط القناة (@handle أو /channel/ أو /c/) أو رابط فيديو
		p, err := fetch(raw, 0, 0)
		if err != nil {
			return nil, err
		}
		meta := pageMeta(p.Text, p.FinalURL)
		m := reYTChannel.FindStringSubmatch(p.Text)
		if m == nil {
			m = reYTChannel2.FindStringSubmatch(p.Text)
		}
		if m == nil {
			return nil, errors.New("لم أتمكن من التعرف على قناة يوتيوب — استخدم رابط القناة مثل youtube.com/@اسم_القناة")
		}
		cid := m[1]
		d.FeedURL, d.FetchMode = "https://www.youtube.com/feeds/videos.xml?channel_id="+cid, "rss"
		isVideo := strings.Contains(raw, "watch?") || strings.Contains(raw, "youtu.be/") || strings.Contains(raw, "/shorts/")
		if isVideo { // صفحة القناة تعطي الاسم والصورة الصحيحة
			if cp, err := fetch("https://www.youtube.com/channel/"+cid, 0, 0); err == nil {
				meta = pageMeta(cp.Text, cp.FinalURL)
			}
		}
		d.Name = firstNonEmpty(meta.Props["og:title"], meta.Name)
		if d.Name == "" || isVideo && d.Name == "YouTube" {
			if f, err := fetch(d.FeedURL, 0, 0); err == nil {
				if fd, err := parseFeed(f.Text); err == nil {
					d.Name = fd.Title
				}
			}
		}
		d.Description, d.AvatarSrc = meta.Description, firstNonEmpty(meta.OGImage, ytAvatar(p.Text))
		if u := pathUser(raw); strings.HasPrefix(strings.TrimPrefix(u, "@"), "") && !isVideo && u != "channel" && u != "c" {
			d.Username = "@" + strings.TrimPrefix(u, "@")
		}
		return d, nil
	case "facebook", "x", "instagram", "tiktok":
		user := pathUser(raw)
		d.Username = user
		if user != "" && !isDigits(user) {
			d.Username = "@" + user
		}
		d.Name = firstNonEmpty(user, raw)
		d.FetchMode = "browser"
		if p, err := fetch(raw, 15*time.Second, 0); err == nil {
			meta := pageMeta(p.Text, p.FinalURL)
			nm := meta.Props["og:title"]
			bad := map[string]bool{"facebook": true, "x": true, "instagram": true, "tiktok": true, "log in or sign up to view": true, "log into facebook": true}
			if nm != "" && !bad[strings.ToLower(nm)] {
				d.Name = cleanSocialName(nm, user)
			}
			d.Description = meta.Description
			if meta.OGImage != "" && !strings.Contains(meta.OGImage, "static") && !strings.Contains(meta.OGImage, "rsrc.php") {
				d.AvatarSrc = meta.OGImage
			}
		}
		if d.AvatarSrc == "" && user != "" && !isDigits(user) {
			d.AvatarSrc = "https://unavatar.io/" + d.Platform + "/" + user + "?fallback=false"
		}
		return d, nil
	}
	// موقع إلكتروني أو رابط RSS مباشر
	p, err := fetch(raw, 0, 0)
	if err != nil {
		return nil, err
	}
	fu, _ := url.Parse(p.FinalURL)
	home := fu.Scheme + "://" + fu.Host
	if strings.Contains(p.Type, "xml") || isFeed(p.Text) {
		f, err := parseFeed(p.Text)
		if err != nil {
			return nil, errors.New("تغذية RSS غير صالحة")
		}
		d.Platform, d.FeedURL, d.FetchMode = "rss", p.FinalURL, "site"
		d.Name, d.AvatarSrc = firstNonEmpty(f.Title, fu.Host), f.Image
		homeText := ""
		if hp, err := fetch(home+"/", 15*time.Second, 0); err == nil {
			hm := pageMeta(hp.Text, hp.FinalURL)
			homeText = hp.Text
			if d.AvatarSrc == "" {
				d.AvatarSrc = firstNonEmpty(hm.Icon, hm.OGImage, hm.Favicon)
			}
		}
		d.Methods = discoverSite(home, home+"/", homeText, nil, p.FinalURL)
		return d, nil
	}
	meta := pageMeta(p.Text, p.FinalURL)
	d.Name = firstNonEmpty(meta.Name, fu.Host)
	d.Description = meta.Description
	d.AvatarSrc = firstNonEmpty(meta.Icon, meta.Favicon, meta.OGImage)
	d.Methods = discoverSite(home, p.FinalURL, p.Text, meta, "")
	d.FetchMode, d.FeedURL = "site", p.FinalURL
	for _, m := range d.Methods {
		if m.Kind == "rss" {
			d.FeedURL = m.URL
		}
	}
	return d, nil
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// ───────────────────────── الجلب والحفظ ─────────────────────────
func (a *App) gnewsItems() []RawItem {
	region := firstNonEmpty(a.store.Setting("gnews_region"), "YE")
	var out []RawItem
	for _, p := range a.store.ActiveProfiles() {
		words := splitWords(p.IncludeWords)
		if len(words) == 0 {
			continue
		}
		if len(words) > 8 {
			words = words[:8]
		}
		q := make([]string, len(words))
		for i, w := range words {
			q[i] = `"` + w + `"`
		}
		sep := " OR "
		if p.Mode == "all" {
			sep = " "
		}
		u := "https://news.google.com/rss/search?q=" + url.QueryEscape(strings.Join(q, sep)) + "&hl=ar&gl=" + region + "&ceid=" + region + ":ar"
		if pg, err := fetch(u, 0, 0); err == nil {
			if f, err := parseFeed(pg.Text); err == nil {
				out = append(out, f.Items...)
			}
		}
	}
	return out
}

// profilesFor يعيد ملفات الرصد المطبّقة على المصدر: العامة (عدا المستبعدة) + كلماته الخاصة.
func profilesFor(src *Source, all []*Profile) []*Profile {
	var out []*Profile
	for _, p := range all {
		skip := false
		for _, x := range src.ExcludedProfiles {
			if x == p.ID {
				skip = true
				break
			}
		}
		if !skip {
			out = append(out, p)
		}
	}
	if strings.TrimSpace(src.CustomWords) != "" {
		out = append(out, &Profile{ID: 0, Name: "كلمات المصدر", IncludeWords: src.CustomWords,
			ExcludeWords: src.CustomExclude, Mode: firstNonEmpty(src.CustomMode, "any"), Active: 1})
	} else if strings.TrimSpace(src.CustomExclude) != "" {
		// كلمات مستبعدة خاصة بالمصدر تُضاف إلى كل الملفات
		for i, p := range out {
			c := *p
			c.ExcludeWords = p.ExcludeWords + "\n" + src.CustomExclude
			out[i] = &c
		}
	}
	return out
}

func matchForSource(src *Source, title, summary string, all []*Profile) ([]string, []int64, bool) {
	ps := profilesFor(src, all)
	m, pids := matchItem(title, summary, ps)
	var clean []int64
	for _, id := range pids {
		if id != 0 {
			clean = append(clean, id)
		}
	}
	keep := len(m) > 0 || len(ps) == 0
	if src.ReceiveAll == 1 {
		// استقبال كل ما ينشره الحساب، مع احترام الكلمات المستبعدة الخاصة بالمصدر
		keep = true
		t := norm(title + " " + summary)
		for _, w := range splitWords(src.CustomExclude) {
			if strings.Contains(t, norm(w)) {
				keep = false
				break
			}
		}
	}
	return m, clean, keep
}

// ingest يحفظ المواد المطابقة ويعيد عدد الجديد منها.
func (a *App) ingest(sid int64, items []RawItem) int {
	profiles := a.store.ActiveProfiles()
	s := a.store
	src := s.GetSource(sid)
	if src == nil {
		return 0
	}
	t := now()
	added := 0
	var newest float64
	var fresh []*Item
	s.mu.Lock()
	for _, it := range items {
		if it.GUID == "" {
			continue
		}
		key := guidKey(sid, cut(it.GUID, 500))
		lkey := ""
		if it.Link != "" && !strings.HasPrefix(it.GUID, "chg:") {
			lkey = guidKey(sid, normLink(it.Link))
		}
		if s.guidIndex[key] || (lkey != "" && s.linkIndex[lkey]) {
			continue
		}
		matched, pids, keep := matchForSource(src, it.Title, it.Summary, profiles)
		if !keep {
			continue
		}
		pub := it.Published
		if pub == 0 || pub > t+3600 {
			pub = t
		}
		item := &Item{ID: s.newID(), SourceID: sid, GUID: cut(it.GUID, 500), Title: cut(it.Title, 500),
			Summary: it.Summary, Link: it.Link, Image: it.Image, Published: pub, Fetched: t,
			Matched: strings.Join(matched, "، "), ProfileIDs: pids, Important: src.Priority}
		s.Items = append(s.Items, item)
		s.itemByID[item.ID] = item
		s.guidIndex[key] = true
		if lkey != "" {
			s.linkIndex[lkey] = true
		}
		added++
		if pub > newest {
			newest = pub
		}
		fresh = append(fresh, item)
	}
	if real := s.Sources[sid]; real != nil && newest > real.LastItem {
		real.LastItem = newest
	}
	if added > 0 {
		s.itemDirty, s.metaDirty = true, true
	}
	s.mu.Unlock()
	if added > 0 {
		a.events.Broadcast()
	}
	return added
}

func (a *App) checkSource(sid int64) {
	src := a.store.GetSource(sid)
	if src == nil || src.Status == "paused" || src.Status == "deleted" || src.Status == "purged" || src.FetchMode == "browser" {
		return
	}
	a.store.UpdateSource(sid, func(s *Source) { s.Status, s.LastCheck = "updating", now() })
	var items []RawItem
	var err error
	if (src.FetchMode == "rss" || src.FetchMode == "html") && (src.Platform == "website" || src.Platform == "rss") {
		// ترقية المصادر القديمة إلى الرصد متعدد الطبقات
		pu, _ := url.Parse(src.URL)
		home := pu.Scheme + "://" + pu.Host
		text := ""
		if hp, e := fetch(home+"/", 15*time.Second, 0); e == nil {
			text = hp.Text
		}
		direct := ""
		if src.FetchMode == "rss" {
			direct = src.FeedURL
		}
		ms := discoverSite(home, firstNonEmpty(map[bool]string{true: src.URL, false: home + "/"}[src.Platform == "website"]), text, pageMeta(text, home+"/"), direct)
		a.store.UpdateSource(sid, func(s *Source) { s.Methods, s.FetchMode = ms, "site" })
		src.Methods, src.FetchMode = ms, "site"
	}
	switch src.FetchMode {
	case "site":
		var ms []Method
		var hashes []uint32
		items, ms, hashes, err = a.fetchSite(src)
		a.store.UpdateSource(sid, func(s *Source) { s.Methods, s.PageHashes = ms, hashes })
	case "telegram":
		_, items, err = fetchTelegram(tgChannel(src.URL))
	case "gnews":
		items = a.gnewsItems()
	case "html":
		items, err = fetchHTMLHeadlines(firstNonEmpty(src.FeedURL, src.URL))
	case "rss":
		var p *Page
		if p, err = fetch(src.FeedURL, 0, 0); err == nil {
			var f *Feed
			if f, err = parseFeed(p.Text); err == nil {
				items = f.Items
			}
		}
	default:
		err = errors.New("لا توجد طريقة جلب لهذا المصدر — جرّب «تحديث الاسم والصورة»")
	}
	if err != nil {
		st, msg := "error", err.Error()
		var he *HTTPError
		if errors.As(err, &he) && (he.Code == 401 || he.Code == 403) {
			st, msg = "expired", fmt.Sprintf("رفض الوصول (%d) — قد يحتاج المصدر تسجيل دخول", he.Code)
		}
		a.store.UpdateSource(sid, func(s *Source) {
			if s.Status == "updating" {
				s.Status = st
			}
			s.LastError = cut(msg, 400)
		})
		return
	}
	a.ingest(sid, items)
	a.store.UpdateSource(sid, func(s *Source) {
		if s.Status == "updating" {
			s.Status = "active"
		}
		s.LastSuccess, s.LastError = now(), ""
	})
	a.retryAvatar(src)
}

var inflight sync.Map

func (a *App) submitCheck(sid int64) {
	if _, busy := inflight.LoadOrStore(sid, true); busy {
		return
	}
	a.sem <- struct{}{}
	go func() {
		defer func() { <-a.sem; inflight.Delete(sid) }()
		a.checkSource(sid)
	}()
}

func (a *App) scheduler() {
	for {
		t := now()
		var due []int64
		a.store.mu.Lock()
		for _, s := range a.store.Sources {
			if s.Status == "paused" && s.PausedUntil > 0 && s.PausedUntil <= t {
				s.Status, s.PausedUntil, s.LastCheck = "active", 0, 0
				a.store.logLocked(s.ID, "استئناف تلقائي", "انتهت مدة الإيقاف المجدول")
			}
			if (s.Status == "active" || s.Status == "error" || s.Status == "expired") && s.FetchMode != "browser" {
				iv := s.IntervalMin
				if iv < 1 {
					iv = 1
				}
				if t-s.LastCheck >= float64(iv*60) {
					due = append(due, s.ID)
				}
			}
		}
		a.store.mu.Unlock()
		for _, id := range due {
			go a.submitCheck(id)
		}
		if rd, _ := strconv.Atoi(a.store.Setting("retention_days")); rd > 0 {
			a.purgeOld(t - float64(rd*86400))
		}
		time.Sleep(20 * time.Second)
	}
}

func (a *App) purgeOld(before float64) {
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.Items[:0]
	removed := 0
	for _, it := range s.Items {
		if it.Saved == 0 && it.Published < before {
			delete(s.itemByID, it.ID)
			removed++
			continue // نُبقي المعرّف في فهرس التكرار حتى لا يعود الخبر القديم
		}
		kept = append(kept, it)
	}
	s.Items = kept
	if removed > 0 {
		s.itemDirty = true
	}
}

// ───────────────────────── إضافة مصدر ─────────────────────────
type SourceOpts struct {
	Category, CustomWords, CustomExclude, CustomMode string
	Interval                                         int
	ReceiveAll                                       bool
	Excluded                                         []int64
}

func (a *App) addSource(raw string, o SourceOpts) (int64, string, error) {
	category, interval, receiveAll := o.Category, o.Interval, o.ReceiveAll
	u := normalizeURL(raw)
	if u == "" {
		return 0, "", errors.New("الرابط فارغ")
	}
	s := a.store
	s.mu.Lock()
	for _, x := range s.Sources {
		if strings.EqualFold(x.URL, u) {
			id := x.ID
			if x.Status == "deleted" || x.Status == "purged" {
				x.Status, x.DeletedAt, x.LastCheck = "active", 0, 0
				s.logLocked(id, "استعادة", "أعيدت إضافته")
				s.metaDirty = true
				s.mu.Unlock()
				return id, "restored", nil
			}
			s.mu.Unlock()
			return id, "duplicate", nil
		}
	}
	if interval <= 0 {
		interval, _ = strconv.Atoi(s.Settings["default_interval"])
		if interval <= 0 {
			interval = 5
		}
	}
	if category == "" {
		category = "مصادر إخبارية"
	}
	host := u
	if pu, err := url.Parse(u); err == nil && pu.Host != "" {
		host = pu.Host
	}
	src := &Source{ID: s.newID(), URL: u, Category: category, IntervalMin: interval, Status: "updating",
		Platform: detectPlatform(u), Name: host, Created: now(), Notify: 1}
	if receiveAll {
		src.ReceiveAll = 1
	}
	src.ExcludedProfiles, src.CustomWords, src.CustomExclude, src.CustomMode = o.Excluded, o.CustomWords, o.CustomExclude, o.CustomMode
	s.Sources[src.ID] = src
	s.logLocked(src.ID, "إضافة", u)
	s.metaDirty = true
	s.mu.Unlock()
	go a.discoverInto(src.ID, u, true)
	return src.ID, "added", nil
}

func (a *App) discoverInto(id int64, u string, first bool) {
	d, err := a.discover(u)
	if err != nil {
		a.store.UpdateSource(id, func(s *Source) {
			s.Status, s.LastError, s.LastCheck = "error", cut("تعذر التعرف على المصدر: "+err.Error(), 400), now()
		})
		return
	}
	av := a.saveAvatar(id, d.AvatarSrc)
	if av == "" && (d.Platform == "website" || d.Platform == "rss") {
		if pu, err := url.Parse(u); err == nil {
			av = a.saveAvatar(id, "https://www.google.com/s2/favicons?domain="+pu.Host+"&sz=128")
		}
	}
	a.store.UpdateSource(id, func(s *Source) {
		s.Platform = d.Platform
		if d.Name != "" {
			s.Name = cut(d.Name, 120)
		}
		s.Username, s.Description = d.Username, d.Description
		if d.FeedURL != "" || d.FetchMode != "" {
			s.FeedURL, s.FetchMode = d.FeedURL, d.FetchMode
		}
		if d.Methods != nil {
			s.Methods, s.PageHashes = d.Methods, nil
		}
		if av != "" {
			s.Avatar = av
		}
		s.Status, s.LastCheck = "active", 0
	})
	if !first {
		a.store.Log(id, "تحديث بيانات المصدر", "")
	}
	a.submitCheck(id)
}

func (a *App) sourceAction(ids []int64, action string, minutes int, keepItems bool) int {
	done := 0
	for _, id := range ids {
		if a.store.GetSource(id) == nil {
			continue
		}
		switch action {
		case "pause":
			a.store.UpdateSource(id, func(s *Source) {
				s.Status = "paused"
				s.PausedUntil = 0
				if minutes > 0 {
					s.PausedUntil = now() + float64(minutes*60)
				}
			})
			if minutes > 0 {
				a.store.Log(id, "إيقاف", fmt.Sprintf("لمدة %d دقيقة", minutes))
			} else {
				a.store.Log(id, "إيقاف", "حتى الاستئناف اليدوي")
			}
		case "resume":
			a.store.UpdateSource(id, func(s *Source) { s.Status, s.PausedUntil, s.LastCheck = "active", 0, 0 })
			a.store.Log(id, "استئناف", "")
			go a.submitCheck(id)
		case "delete", "purge":
			a.deleteSource(id)
		case "refresh":
			a.store.UpdateSource(id, func(s *Source) {
				if s.Status != "paused" && s.Status != "deleted" {
					s.Status, s.LastCheck = "active", 0
				}
			})
			go a.submitCheck(id)
		case "rediscover":
			src := a.store.GetSource(id)
			a.store.UpdateSource(id, func(s *Source) { s.Status = "updating" })
			go a.discoverInto(id, src.URL, false)
		case "pin", "unpin":
			a.store.UpdateSource(id, func(s *Source) {
				s.Pinned = 0
				if action == "pin" {
					s.Pinned = 1
				}
			})
		}
		done++
	}
	return done
}

// deleteSource يحذف المصدر نهائيًا مع كل مواده وصورته.
func (a *App) deleteSource(id int64) {
	st := a.store
	st.mu.Lock()
	name := ""
	if s := st.Sources[id]; s != nil {
		name = s.Name
	}
	kept := st.Items[:0]
	for _, it := range st.Items {
		if it.SourceID == id {
			delete(st.itemByID, it.ID)
			delete(st.guidIndex, guidKey(id, it.GUID))
			delete(st.linkIndex, guidKey(id, normLink(it.Link)))
			continue
		}
		kept = append(kept, it)
	}
	for i := len(kept); i < len(st.Items); i++ {
		st.Items[i] = nil
	}
	st.Items = kept
	delete(st.Sources, id)
	st.logLocked(id, "حذف", name)
	st.itemDirty, st.metaDirty = true, true
	st.mu.Unlock()
	old, _ := filepath.Glob(filepath.Join(a.dataDir, "avatars", fmt.Sprintf("%d.*", id)))
	for _, f := range old {
		os.Remove(f)
	}
	a.events.Broadcast()
}

// cleanupDeleted يزيل المصادر المحذوفة من الإصدارات السابقة مع موادها.
func (a *App) cleanupDeleted() {
	var ids []int64
	a.store.mu.RLock()
	for _, s := range a.store.Sources {
		if s.Status == "deleted" || s.Status == "purged" {
			ids = append(ids, s.ID)
		}
	}
	a.store.mu.RUnlock()
	for _, id := range ids {
		a.deleteSource(id)
	}
}

func sortSources(l []*Source) {
	sort.Slice(l, func(i, j int) bool {
		if l[i].Pinned != l[j].Pinned {
			return l[i].Pinned > l[j].Pinned
		}
		return l[i].Created > l[j].Created
	})
}

// retryAvatar يعيد محاولة جلب صورة المصدر إن كانت مفقودة (مرة كل 6 ساعات على الأكثر)
func (a *App) retryAvatar(src *Source) {
	if src.Avatar != "" || now()-src.AvatarTry < 6*3600 {
		return
	}
	a.store.UpdateSource(src.ID, func(s *Source) { s.AvatarTry = now() })
	go func() {
		d, err := a.discover(src.URL)
		if err != nil || d.AvatarSrc == "" {
			return
		}
		if av := a.saveAvatar(src.ID, d.AvatarSrc); av != "" {
			a.store.UpdateSource(src.ID, func(s *Source) {
				s.Avatar = av
				if d.Name != "" && (s.Name == "" || strings.Contains(s.Name, "•") || s.Name == s.URL) {
					s.Name = cut(d.Name, 120)
				}
			})
		}
	}()
}
