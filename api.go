package main

import (
	"bytes"
	"encoding/base64"
	"embed"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed static
var staticFS embed.FS

// ───────────────────────── إشعار المواد الجديدة ─────────────────────────
type Events struct {
	mu sync.Mutex
	ch chan struct{}
}

func NewEvents() *Events { return &Events{ch: make(chan struct{})} }
func (e *Events) Wait() <-chan struct{} {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ch
}
func (e *Events) Broadcast() {
	e.mu.Lock()
	close(e.ch)
	e.ch = make(chan struct{})
	e.mu.Unlock()
}

// ───────────────────────── أدوات ─────────────────────────
func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func readBody(r *http.Request) map[string]interface{} {
	m := map[string]interface{}{}
	json.NewDecoder(r.Body).Decode(&m)
	return m
}

func str(m map[string]interface{}, k string) string {
	switch v := m[k].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		if v {
			return "1"
		}
		return "0"
	}
	return ""
}

func num(m map[string]interface{}, k string) int {
	switch v := m[k].(type) {
	case float64:
		return int(v)
	case string:
		n, _ := strconv.Atoi(v)
		return n
	case bool:
		if v {
			return 1
		}
	}
	return 0
}

func truthy(m map[string]interface{}, k string, def bool) bool {
	v, ok := m[k]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != "" && x != "0" && x != "false"
	}
	return def
}

func dayStart(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

func dateRange(key string) (float64, float64) {
	today := dayStart(time.Now())
	switch key {
	case "today":
		return float64(today.Unix()), 0
	case "yesterday":
		return float64(today.AddDate(0, 0, -1).Unix()), float64(today.Unix())
	case "week":
		return float64(today.AddDate(0, 0, -6).Unix()), 0
	case "month":
		return float64(today.AddDate(0, 0, -29).Unix()), 0
	}
	if t, err := time.ParseInLocation("2006-01-02", key, time.Local); err == nil {
		return float64(t.Unix()), float64(t.AddDate(0, 0, 1).Unix())
	}
	return 0, 0
}

type itemView struct {
	*Item
	SourceName   string `json:"source_name"`
	SourceAvatar string `json:"source_avatar"`
	Platform     string `json:"platform"`
	Username     string `json:"username"`
	Category     string `json:"category"`
}

func hasPID(l []int64, id int64) bool {
	for _, x := range l {
		if x == id {
			return true
		}
	}
	return false
}

func (a *App) queryItems(q map[string]string) ([]itemView, int) {
	s := a.store
	s.mu.RLock()
	defer s.mu.RUnlock()
	words := strings.Fields(q["q"])
	for i := range words {
		words[i] = norm(words[i])
	}
	srcIDs := map[int64]bool{}
	for _, v := range strings.Split(q["source"], ",") {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			srcIDs[n] = true
		}
	}
	prof, _ := strconv.ParseInt(q["profile"], 10, 64)
	since, _ := strconv.ParseInt(q["since_id"], 10, 64)
	from, to := dateRange(q["date"])
	if q["from"] != "" {
		if t, err := time.ParseInLocation("2006-01-02", q["from"], time.Local); err == nil {
			from = float64(t.Unix())
		}
	}
	if q["to"] != "" {
		if t, err := time.ParseInLocation("2006-01-02", q["to"], time.Local); err == nil {
			to = float64(t.AddDate(0, 0, 1).Unix())
		}
	}
	var res []itemView
	for i := len(s.Items) - 1; i >= 0; i-- {
		it := s.Items[i]
		src := s.Sources[it.SourceID]
		if src == nil {
			continue
		}
		if len(srcIDs) > 0 && !srcIDs[it.SourceID] {
			continue
		}
		if q["platform"] != "" && src.Platform != q["platform"] && !(q["platform"] == "website" && src.Platform == "rss") {
			continue
		}
		if q["category"] != "" && src.Category != q["category"] {
			continue
		}
		if prof > 0 && !hasPID(it.ProfileIDs, prof) {
			continue
		}
		if q["saved"] == "1" && it.Saved == 0 || q["unread"] == "1" && it.Read == 1 || q["important"] == "1" && it.Important == 0 {
			continue
		}
		if since > 0 && it.ID <= since {
			continue
		}
		if from > 0 && it.Published < from || to > 0 && it.Published >= to {
			continue
		}
		if len(words) > 0 {
			t := norm(it.Title + " " + it.Summary)
			ok := true
			for _, w := range words {
				if !strings.Contains(t, w) {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
		}
		res = append(res, itemView{Item: it, SourceName: src.Name, SourceAvatar: src.Avatar, Platform: src.Platform, Username: src.Username, Category: src.Category})
	}
	if q["sort"] == "source" {
		sort.SliceStable(res, func(i, j int) bool {
			if res[i].SourceName != res[j].SourceName {
				return res[i].SourceName < res[j].SourceName
			}
			return res[i].Published > res[j].Published
		})
	} else if q["order"] == "asc" {
		sort.SliceStable(res, func(i, j int) bool { return res[i].Published < res[j].Published })
	} else {
		sort.SliceStable(res, func(i, j int) bool { return res[i].Published > res[j].Published })
	}
	return res, len(res)
}

func qmap(r *http.Request) map[string]string {
	m := map[string]string{}
	for k, v := range r.URL.Query() {
		if len(v) > 0 {
			m[k] = v[0]
		}
	}
	return m
}

func (a *App) stats() map[string]interface{} {
	s := a.store
	s.mu.RLock()
	defer s.mu.RUnlock()
	today := float64(dayStart(time.Now()).Unix())
	st := map[string]interface{}{}
	var nToday, unread, saved int
	var maxID int64
	plat := map[string]int{}
	top := map[int64]int{}
	profCount, profToday := map[int64]int{}, map[int64]int{}
	start := dayStart(time.Now())
	days := make([]int, 7)
	for _, it := range s.Items {
		src := s.Sources[it.SourceID]
		if it.Published >= today {
			nToday++
			top[it.SourceID]++
		}
		if it.Read == 0 {
			unread++
		}
		if it.Saved == 1 {
			saved++
		}
		if it.ID > maxID {
			maxID = it.ID
		}
		if src != nil {
			plat[src.Platform]++
		}
		for _, p := range it.ProfileIDs {
			profCount[p]++
			if it.Published >= today {
				profToday[p]++
			}
		}
		for d := 0; d < 7; d++ {
			ds := float64(start.AddDate(0, 0, d-6).Unix())
			de := float64(start.AddDate(0, 0, d-5).Unix())
			if it.Published >= ds && it.Published < de {
				days[d]++
				break
			}
		}
	}
	var nSrc, active, paused, problems, browserSrc int
	for _, x := range s.Sources {
		if x.Status == "deleted" || x.Status == "purged" {
			continue
		}
		nSrc++
		switch x.Status {
		case "active", "updating":
			active++
		case "paused":
			paused++
		case "error", "expired":
			problems++
		}
		if x.FetchMode == "browser" {
			browserSrc++
		}
	}
	kw := 0
	var profs []map[string]interface{}
	for _, p := range s.Profiles {
		if p.Active == 1 {
			kw += len(splitWords(p.IncludeWords))
			profs = append(profs, map[string]interface{}{"id": p.ID, "name": p.Name, "color": p.Color, "count": profCount[p.ID], "today": profToday[p.ID]})
		}
	}
	var dl []map[string]interface{}
	for d := 0; d < 7; d++ {
		dl = append(dl, map[string]interface{}{"date": start.AddDate(0, 0, d-6).Format("2006-01-02"), "count": days[d]})
	}
	var pl []map[string]interface{}
	for k, v := range plat {
		pl = append(pl, map[string]interface{}{"platform": k, "c": v})
	}
	sort.Slice(pl, func(i, j int) bool { return pl[i]["c"].(int) > pl[j]["c"].(int) })
	var ts []map[string]interface{}
	for id, c := range top {
		if src := s.Sources[id]; src != nil {
			ts = append(ts, map[string]interface{}{"id": id, "name": src.Name, "avatar": src.Avatar, "platform": src.Platform, "c": c})
		}
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i]["c"].(int) > ts[j]["c"].(int) })
	if len(ts) > 8 {
		ts = ts[:8]
	}
	st["today"], st["total"], st["sources"], st["active"], st["paused"], st["problems"] = nToday, len(s.Items), nSrc, active, paused, problems
	st["keywords"], st["unread"], st["saved"], st["max_id"] = kw, unread, saved, maxID
	st["browser_sources"], st["browser_logged"] = browserSrc, s.Settings["browser_logged"] == "1"
	st["days"], st["platforms"], st["top_sources"], st["profiles"] = dl, nz(pl), nz(ts), nz(profs)
	return st
}

func nz(v []map[string]interface{}) []map[string]interface{} {
	if v == nil {
		return []map[string]interface{}{}
	}
	return v
}

func (a *App) listSources(status string) []*Source {
	s := a.store
	s.mu.RLock()
	counts := map[int64]int{}
	for _, it := range s.Items {
		counts[it.SourceID]++
	}
	out := []*Source{}
	for _, x := range s.Sources {
		ok := false
		switch status {
		case "deleted":
			ok = x.Status == "deleted"
		case "paused":
			ok = x.Status == "paused"
		case "active":
			ok = x.Status == "active" || x.Status == "updating"
		case "problems":
			ok = x.Status == "error" || x.Status == "expired"
		default:
			ok = x.Status != "deleted" && x.Status != "purged"
		}
		if ok {
			c := *x
			c.ItemCount = counts[x.ID]
			out = append(out, &c)
		}
	}
	s.mu.RUnlock()
	sortSources(out)
	return out
}

var reSrcID = regexp.MustCompile(`^/api/sources/(\d+)$`)
var reProfDel = regexp.MustCompile(`^/api/profiles/(\d+)/delete$`)
var reItemAct = regexp.MustCompile(`^/api/items/(\d+)/(save|read|important)$`)

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(staticFS, "static")
	files := http.FileServer(http.FS(sub))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/avatars/") {
			http.ServeFile(w, r, filepath.Join(a.dataDir, "avatars", filepath.Base(r.URL.Path)))
			return
		}
		if r.URL.Path == "/" {
			b, _ := staticFS.ReadFile("static/index.html")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Write(b)
			return
		}
		files.ServeHTTP(w, r)
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if e := recover(); e != nil {
				w.WriteHeader(500)
				writeJSON(w, map[string]string{"error": fmt.Sprint(e)})
			}
		}()
		if r.Method == "POST" {
			a.post(w, r)
		} else {
			a.get(w, r)
		}
	})
	return mux
}

func (a *App) get(w http.ResponseWriter, r *http.Request) {
	p, q := r.URL.Path, qmap(r)
	switch p {
	case "/api/ping":
		writeJSON(w, map[string]string{"app": "merqab"})
	case "/api/stats":
		writeJSON(w, a.stats())
	case "/api/items":
		items, total := a.queryItems(q)
		limit, _ := strconv.Atoi(q["limit"])
		maxL := 500
		if q["report"] == "1" {
			maxL = 5000
		}
		if limit <= 0 || limit > maxL {
			limit = 60
		}
		off, _ := strconv.Atoi(q["offset"])
		if off > len(items) {
			off = len(items)
		}
		end := off + limit
		if end > len(items) {
			end = len(items)
		}
		writeJSON(w, map[string]interface{}{"items": append([]itemView{}, items[off:end]...), "total": total})
	case "/api/sources":
		writeJSON(w, a.listSources(q["status"]))
	case "/api/profiles":
		a.store.mu.RLock()
		l := []*Profile{}
		for _, p := range a.store.Profiles {
			l = append(l, p)
		}
		a.store.mu.RUnlock()
		sort.Slice(l, func(i, j int) bool { return l[i].ID < l[j].ID })
		writeJSON(w, l)
	case "/api/categories":
		writeJSON(w, a.categories())
	case "/api/settings":
		a.store.mu.RLock()
		m := map[string]string{}
		for k, v := range a.store.Settings {
			m[k] = v
		}
		a.store.mu.RUnlock()
		writeJSON(w, m)
	case "/api/log":
		sid, _ := strconv.ParseInt(q["source"], 10, 64)
		a.store.mu.RLock()
		out := []LogEntry{}
		for i := len(a.store.Logs) - 1; i >= 0 && len(out) < 200; i-- {
			l := *a.store.Logs[i]
			if sid > 0 && l.SourceID != sid {
				continue
			}
			if src := a.store.Sources[l.SourceID]; src != nil {
				l.Name = src.Name
			}
			out = append(out, l)
		}
		a.store.mu.RUnlock()
		writeJSON(w, out)
	case "/api/wait":
		select {
		case <-a.events.Wait():
		case <-time.After(25 * time.Second):
		case <-r.Context().Done():
			return
		}
		writeJSON(w, map[string]interface{}{"max_id": a.stats()["max_id"]})
	case "/api/report/logo":
		if _, err := os.Stat(reportLogoPath(a.dataDir)); err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFile(w, r, reportLogoPath(a.dataDir))
	case "/api/browser/status":
		a.bstate.mu.Lock()
		st := map[string]interface{}{"mode": a.bstate.Mode, "error": a.bstate.Error, "last_run": a.bstate.LastRun, "current": a.bstate.Current}
		a.bstate.mu.Unlock()
		st["path"] = findBrowser(a.store.Setting("browser_path"))
		st["engine"] = a.engineKind()
		st["engines"] = availableEngines(a.store.Setting("browser_path"))
		writeJSON(w, st)
	case "/api/export/sources":
		var rows []map[string]interface{}
		for _, s := range a.listSources("") {
			rows = append(rows, map[string]interface{}{"url": s.URL, "name": s.Name, "platform": s.Platform, "category": s.Category, "interval_min": s.IntervalMin})
		}
		b, _ := json.MarshalIndent(rows, "", " ")
		a.download(w, "merqab-sources.json", "application/json", b)
	case "/api/export/items.csv":
		items, _ := a.queryItems(q)
		if len(items) > 5000 {
			items = items[:5000]
		}
		var buf bytes.Buffer
		buf.WriteString("\xEF\xBB\xBF")
		cw := csv.NewWriter(&buf)
		cw.Write([]string{"التاريخ", "المصدر", "المنصة", "العنوان", "النص", "الكلمات المطابقة", "الرابط"})
		for _, it := range items {
			cw.Write([]string{time.Unix(int64(it.Published), 0).Format("2006-01-02 15:04"), it.SourceName, PLATFORM_NAMES[it.Platform], it.Title, it.Summary, it.Matched, it.Link})
		}
		cw.Flush()
		a.download(w, "merqab-items.csv", "text/csv; charset=utf-8", buf.Bytes())
	default:
		http.NotFound(w, r)
	}
}

// download يحفظ الملف في مجلد التنزيلات ويفتحه (يعمل داخل نافذة البرنامج)
func (a *App) download(w http.ResponseWriter, name, ctype string, b []byte) {
	home, _ := os.UserHomeDir()
	dir := filepath.Join(home, "Downloads")
	os.MkdirAll(dir, 0o755)
	base := strings.TrimSuffix(name, filepath.Ext(name))
	fn := filepath.Join(dir, fmt.Sprintf("%s-%s%s", base, time.Now().Format("2006-01-02-1504"), filepath.Ext(name)))
	if err := os.WriteFile(fn, b, 0o644); err != nil {
		writeJSON(w, map[string]string{"error": err.Error()})
		return
	}
	openExternal(dir)
	writeJSON(w, map[string]string{"saved": fn})
}

func (a *App) post(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	b := readBody(r)
	switch p {
	case "/api/open":
		u := str(b, "url")
		if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
			openExternal(u)
		}
		writeJSON(w, map[string]bool{"ok": true})
	case "/api/sources":
		id, res, err := a.addSource(str(b, "url"), optsFrom(b))
		if err != nil {
			writeJSON(w, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, map[string]interface{}{"id": id, "result": res})
	case "/api/sources/bulk", "/api/import/sources":
		res := map[string]int{"added": 0, "duplicate": 0, "restored": 0, "failed": 0}
		var list []map[string]interface{}
		if urls, ok := b["urls"].([]interface{}); ok {
			for _, u := range urls {
				if s, ok := u.(string); ok {
					list = append(list, map[string]interface{}{"url": s, "category": b["category"], "interval_min": b["interval"]})
				}
			}
		}
		if srcs, ok := b["sources"].([]interface{}); ok {
			for _, x := range srcs {
				if m, ok := x.(map[string]interface{}); ok {
					list = append(list, m)
				}
			}
		}
		for _, m := range list {
			o := optsFrom(b)
			if c := str(m, "category"); c != "" {
				o.Category = c
			}
			if n := num(m, "interval_min"); n > 0 {
				o.Interval = n
			}
			if _, st, err := a.addSource(str(m, "url"), o); err != nil {
				res["failed"]++
			} else {
				res[st]++
			}
		}
		writeJSON(w, res)
	case "/api/sources/action":
		var ids []int64
		if l, ok := b["ids"].([]interface{}); ok {
			for _, x := range l {
				if f, ok := x.(float64); ok {
					ids = append(ids, int64(f))
				}
			}
		}
		n := a.sourceAction(ids, str(b, "action"), num(b, "minutes"), truthy(b, "keep_items", true))
		writeJSON(w, map[string]int{"done": n})
	case "/api/profiles":
		id := int64(num(b, "id"))
		a.store.mu.Lock()
		pr := a.store.Profiles[id]
		if pr == nil {
			pr = &Profile{ID: a.store.newID(), Created: now()}
			a.store.Profiles[pr.ID] = pr
		}
		pr.Name, pr.IncludeWords, pr.ExcludeWords = str(b, "name"), str(b, "include_words"), str(b, "exclude_words")
		pr.Mode, pr.Color = firstNonEmpty(str(b, "mode"), "any"), firstNonEmpty(str(b, "color"), "#3b82f6")
		pr.Active = 0
		if truthy(b, "active", true) {
			pr.Active = 1
		}
		a.store.metaDirty = true
		a.store.mu.Unlock()
		writeJSON(w, map[string]int64{"id": pr.ID})
	case "/api/profiles/rescan":
		profiles := a.store.ActiveProfiles()
		a.store.mu.Lock()
		for _, it := range a.store.Items {
			src := a.store.Sources[it.SourceID]
			if src == nil {
				continue
			}
			m, pids, _ := matchForSource(src, it.Title, it.Summary, profiles)
			it.Matched, it.ProfileIDs = strings.Join(m, "، "), pids
		}
		n := len(a.store.Items)
		a.store.itemDirty = true
		a.store.mu.Unlock()
		writeJSON(w, map[string]int{"rescanned": n})
	case "/api/items/read_all":
		a.store.mu.Lock()
		for _, it := range a.store.Items {
			it.Read = 1
		}
		a.store.itemDirty = true
		a.store.mu.Unlock()
		writeJSON(w, map[string]bool{"ok": true})
	case "/api/settings":
		for k, v := range b {
			a.store.SetSetting(k, fmt.Sprint(v))
			if k == "monitor_browser" {
				a.stopEngines()
				a.setBState(func(b *BrowserState) { b.Mode = "off" })
			}
			if k == "startup" {
				setStartup(fmt.Sprint(v) == "1")
			}
		}
		writeJSON(w, map[string]bool{"ok": true})
	case "/api/browser/login":
		var sites []string
		if l, ok := b["sites"].([]interface{}); ok {
			for _, x := range l {
				sites = append(sites, fmt.Sprint(x))
			}
		}
		if err := a.browserLogin(sites); err != nil {
			writeJSON(w, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, map[string]bool{"ok": true})
	case "/api/categories":
		writeJSON(w, a.categoriesAction(b))
		return
	case "/api/report/pdf":
		fn, err := a.makePDF(str(b, "qs"))
		if err != nil {
			writeJSON(w, map[string]string{"error": err.Error()})
			return
		}
		openExternal(fn)
		writeJSON(w, map[string]string{"saved": fn})
	case "/api/report/logo":
		d := str(b, "data")
		if d == "" {
			os.Remove(reportLogoPath(a.dataDir))
			writeJSON(w, map[string]bool{"ok": true})
			return
		}
		if i := strings.Index(d, ","); i >= 0 {
			d = d[i+1:]
		}
		raw, err := base64.StdEncoding.DecodeString(d)
		if err != nil || len(raw) > 3<<20 {
			writeJSON(w, map[string]string{"error": "صورة غير صالحة"})
			return
		}
		os.WriteFile(reportLogoPath(a.dataDir), raw, 0o644)
		writeJSON(w, map[string]bool{"ok": true})
	case "/api/browser/done":
		a.browserDone()
		writeJSON(w, map[string]bool{"ok": true})
	default:
		if m := reSrcID.FindStringSubmatch(p); m != nil {
			id, _ := strconv.ParseInt(m[1], 10, 64)
			a.store.UpdateSource(id, func(s *Source) {
				if _, ok := b["name"]; ok {
					s.Name = str(b, "name")
				}
				if _, ok := b["category"]; ok {
					s.Category = str(b, "category")
				}
				if _, ok := b["interval_min"]; ok && num(b, "interval_min") > 0 {
					s.IntervalMin = num(b, "interval_min")
				}
				if _, ok := b["receive_all"]; ok {
					s.ReceiveAll = num(b, "receive_all")
				}
				if _, ok := b["notify"]; ok {
					s.Notify = num(b, "notify")
				}
				if _, ok := b["priority"]; ok {
					s.Priority = num(b, "priority")
				}
				if _, ok := b["excluded_profiles"]; ok {
					s.ExcludedProfiles = ids(b["excluded_profiles"])
				}
				if _, ok := b["custom_words"]; ok {
					s.CustomWords = str(b, "custom_words")
				}
				if _, ok := b["custom_exclude"]; ok {
					s.CustomExclude = str(b, "custom_exclude")
				}
				if _, ok := b["custom_mode"]; ok {
					s.CustomMode = str(b, "custom_mode")
				}
			})
			a.store.Log(id, "تعديل الإعدادات", "")
			writeJSON(w, map[string]bool{"ok": true})
			return
		}
		if m := reProfDel.FindStringSubmatch(p); m != nil {
			id, _ := strconv.ParseInt(m[1], 10, 64)
			a.store.mu.Lock()
			delete(a.store.Profiles, id)
			a.store.metaDirty = true
			a.store.mu.Unlock()
			writeJSON(w, map[string]bool{"ok": true})
			return
		}
		if m := reItemAct.FindStringSubmatch(p); m != nil {
			id, _ := strconv.ParseInt(m[1], 10, 64)
			a.store.mu.Lock()
			it := a.store.itemByID[id]
			if it == nil {
				a.store.mu.Unlock()
				http.NotFound(w, r)
				return
			}
			var f *int
			switch m[2] {
			case "save":
				f = &it.Saved
			case "read":
				f = &it.Read
			default:
				f = &it.Important
			}
			if _, ok := b["value"]; ok && b["value"] != nil {
				*f = 0
				if truthy(b, "value", false) {
					*f = 1
				}
			} else {
				*f = 1 - *f
			}
			a.store.itemDirty = true
			out := map[string]int{"saved": it.Saved, "read": it.Read, "important": it.Important}
			a.store.mu.Unlock()
			writeJSON(w, out)
			return
		}
		http.NotFound(w, r)
	}
}

// ───────────────────────── التصنيفات ─────────────────────────
type Category struct {
	Name  string `json:"name"`
	Color string `json:"color"`
	Count int    `json:"count"`
}

var defaultCategories = []Category{
	{Name: "مصادر إخبارية", Color: "#3b82f6"}, {Name: "مصادر حكومية", Color: "#10b981"},
	{Name: "شخصيات عامة", Color: "#a855f7"}, {Name: "أحزاب ومكونات", Color: "#f59e0b"},
	{Name: "منظمات", Color: "#06b6d4"}, {Name: "مصادر دولية", Color: "#ef4444"},
}

func (a *App) categories() []Category {
	var cats []Category
	if json.Unmarshal([]byte(a.store.Setting("categories")), &cats) != nil || len(cats) == 0 {
		cats = append([]Category{}, defaultCategories...)
	}
	a.store.mu.RLock()
	for i := range cats {
		for _, s := range a.store.Sources {
			if s.Category == cats[i].Name && s.Status != "deleted" && s.Status != "purged" {
				cats[i].Count++
			}
		}
	}
	a.store.mu.RUnlock()
	return cats
}

func (a *App) saveCategories(c []Category) {
	for i := range c {
		c[i].Count = 0
	}
	b, _ := json.Marshal(c)
	a.store.SetSetting("categories", string(b))
}

func (a *App) categoriesAction(b map[string]interface{}) map[string]interface{} {
	cats := a.categories()
	name := strings.TrimSpace(str(b, "name"))
	idx := -1
	for i, c := range cats {
		if c.Name == name {
			idx = i
		}
	}
	switch str(b, "action") {
	case "add":
		if name == "" {
			return map[string]interface{}{"error": "اكتب اسم التصنيف"}
		}
		if idx >= 0 {
			return map[string]interface{}{"error": "التصنيف موجود مسبقًا"}
		}
		cats = append(cats, Category{Name: name, Color: firstNonEmpty(str(b, "color"), "#64748b")})
	case "edit":
		if idx < 0 {
			return map[string]interface{}{"error": "التصنيف غير موجود"}
		}
		nn := strings.TrimSpace(str(b, "new_name"))
		if nn != "" && nn != name {
			for _, c := range cats {
				if c.Name == nn {
					return map[string]interface{}{"error": "يوجد تصنيف بهذا الاسم"}
				}
			}
			cats[idx].Name = nn
			a.store.mu.Lock()
			for _, s := range a.store.Sources {
				if s.Category == name {
					s.Category = nn
				}
			}
			a.store.metaDirty = true
			a.store.mu.Unlock()
		}
		if c := str(b, "color"); c != "" {
			cats[idx].Color = c
		}
	case "delete":
		if idx < 0 {
			return map[string]interface{}{"error": "التصنيف غير موجود"}
		}
		move := str(b, "move_to")
		cats = append(cats[:idx], cats[idx+1:]...)
		a.store.mu.Lock()
		for _, s := range a.store.Sources {
			if s.Category == name {
				s.Category = move
			}
		}
		a.store.metaDirty = true
		a.store.mu.Unlock()
	case "reorder":
		if l, ok := b["order"].([]interface{}); ok {
			var out []Category
			for _, n := range l {
				for _, c := range cats {
					if c.Name == fmt.Sprint(n) {
						out = append(out, c)
					}
				}
			}
			if len(out) == len(cats) {
				cats = out
			}
		}
	}
	a.saveCategories(cats)
	return map[string]interface{}{"ok": true, "categories": a.categories()}
}

func ids(v interface{}) []int64 {
	var out []int64
	if l, ok := v.([]interface{}); ok {
		for _, x := range l {
			switch n := x.(type) {
			case float64:
				out = append(out, int64(n))
			case string:
				if i, err := strconv.ParseInt(n, 10, 64); err == nil {
					out = append(out, i)
				}
			}
		}
	}
	return out
}

func optsFrom(b map[string]interface{}) SourceOpts {
	return SourceOpts{Category: str(b, "category"), Interval: num(b, "interval"), ReceiveAll: truthy(b, "receive_all", false),
		Excluded: ids(b["excluded_profiles"]), CustomWords: str(b, "custom_words"), CustomExclude: str(b, "custom_exclude"), CustomMode: str(b, "custom_mode")}
}
