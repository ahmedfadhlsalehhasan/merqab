package main

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const cdpPort = 9333

// ───────────────────────── عميل WebSocket مبسّط ─────────────────────────
type wsConn struct {
	c  net.Conn
	r  *bufio.Reader
	id int
}

func wsDial(raw string) (*wsConn, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	c, err := net.DialTimeout("tcp", u.Host, 10*time.Second)
	if err != nil {
		return nil, err
	}
	k := make([]byte, 16)
	rand.Read(k)
	key := base64.StdEncoding.EncodeToString(k)
	fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n", u.RequestURI(), u.Host, key)
	r := bufio.NewReader(c)
	line, err := r.ReadString('\n')
	if err != nil || !strings.Contains(line, " 101 ") {
		c.Close()
		return nil, errors.New("رفض المتصفح الاتصال")
	}
	for {
		l, err := r.ReadString('\n')
		if err != nil {
			c.Close()
			return nil, err
		}
		if l == "\r\n" {
			break
		}
	}
	return &wsConn{c: c, r: r}, nil
}

func (w *wsConn) send(b []byte) error {
	h := []byte{0x81}
	n := len(b)
	switch {
	case n < 126:
		h = append(h, byte(0x80|n))
	case n < 65536:
		h = append(h, 0x80|126, byte(n>>8), byte(n))
	default:
		h = append(h, 0x80|127)
		var l [8]byte
		binary.BigEndian.PutUint64(l[:], uint64(n))
		h = append(h, l[:]...)
	}
	mask := make([]byte, 4)
	rand.Read(mask)
	h = append(h, mask...)
	p := make([]byte, n)
	for i := range b {
		p[i] = b[i] ^ mask[i%4]
	}
	_, err := w.c.Write(append(h, p...))
	return err
}

func (w *wsConn) recv() ([]byte, error) {
	var msg []byte
	for {
		var hd [2]byte
		if _, err := io.ReadFull(w.r, hd[:]); err != nil {
			return nil, err
		}
		fin, op := hd[0]&0x80 != 0, hd[0]&0x0f
		n := uint64(hd[1] & 0x7f)
		if n == 126 {
			var l [2]byte
			io.ReadFull(w.r, l[:])
			n = uint64(binary.BigEndian.Uint16(l[:]))
		} else if n == 127 {
			var l [8]byte
			io.ReadFull(w.r, l[:])
			n = binary.BigEndian.Uint64(l[:])
		}
		var mask []byte
		if hd[1]&0x80 != 0 {
			mask = make([]byte, 4)
			io.ReadFull(w.r, mask)
		}
		p := make([]byte, n)
		if _, err := io.ReadFull(w.r, p); err != nil {
			return nil, err
		}
		for i := range mask {
			_ = i
		}
		if mask != nil {
			for i := range p {
				p[i] ^= mask[i%4]
			}
		}
		if op == 8 {
			return nil, errors.New("أُغلق الاتصال")
		}
		if op == 9 || op == 10 {
			continue
		}
		msg = append(msg, p...)
		if fin {
			return msg, nil
		}
	}
}

func (w *wsConn) call(method string, params map[string]interface{}, timeout time.Duration) (map[string]interface{}, error) {
	w.id++
	id := w.id
	if params == nil {
		params = map[string]interface{}{}
	}
	b, _ := json.Marshal(map[string]interface{}{"id": id, "method": method, "params": params})
	if err := w.send(b); err != nil {
		return nil, err
	}
	w.c.SetReadDeadline(time.Now().Add(timeout))
	defer w.c.SetReadDeadline(time.Time{})
	for {
		raw, err := w.recv()
		if err != nil {
			return nil, err
		}
		var m struct {
			ID     int                    `json:"id"`
			Result map[string]interface{} `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &m) != nil || m.ID != id {
			continue
		}
		if m.Error != nil {
			return nil, errors.New(m.Error.Message)
		}
		return m.Result, nil
	}
}

func (w *wsConn) close() { w.c.Close() }

// ───────────────────────── إدارة المتصفح ─────────────────────────
func findBrowser(custom string) string { return findBrowserKind(custom, "") }

// findBrowserKind يبحث عن متصفح محدد: chrome | edge | firefox | "" (أي متصفح كروميوم)
func findBrowserKind(custom, kind string) string {
	if custom != "" {
		if _, err := os.Stat(custom); err == nil {
			return custom
		}
	}
	var c []string
	if runtime.GOOS == "windows" {
		pf, pf86, la := os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LOCALAPPDATA")
		chrome := []string{filepath.Join(pf, `Google\Chrome\Application\chrome.exe`), filepath.Join(pf86, `Google\Chrome\Application\chrome.exe`), filepath.Join(la, `Google\Chrome\Application\chrome.exe`)}
		edge := []string{filepath.Join(pf86, `Microsoft\Edge\Application\msedge.exe`), filepath.Join(pf, `Microsoft\Edge\Application\msedge.exe`)}
		firefox := []string{filepath.Join(pf, `Mozilla Firefox\firefox.exe`), filepath.Join(pf86, `Mozilla Firefox\firefox.exe`), filepath.Join(la, `Mozilla Firefox\firefox.exe`)}
		switch kind {
		case "chrome":
			c = chrome
		case "edge":
			c = edge
		case "firefox":
			c = firefox
		default:
			c = append(chrome, edge...)
		}
	} else if kind == "firefox" {
		if p, err := exec.LookPath("firefox"); err == nil {
			c = append(c, p)
		}
	} else {
		for _, n := range []string{"google-chrome", "chromium", "chromium-browser", "microsoft-edge"} {
			if p, err := exec.LookPath(n); err == nil {
				c = append(c, p)
			}
		}
	}
	for _, p := range c {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

type Browser struct {
	kind    string // chrome | edge | ""
	port    int    // منفذ DevTools (الافتراضي 9333)
	pdf     bool   // متصفح مخصص لتوليد PDF
	mu      sync.Mutex
	profile string
	cmd     *exec.Cmd
	visible bool
}

func (b *Browser) p() int {
	if b.port == 0 {
		return cdpPort
	}
	return b.port
}

func (b *Browser) cdpGet(path string, method string) (interface{}, error) { return cdpGetP(b.p(), path, method) }

func cdpGetP(port int, path string, method string) (interface{}, error) {
	req, _ := http.NewRequest(method, fmt.Sprintf("http://127.0.0.1:%d%s", port, path), nil)
	c := http.Client{Timeout: 10 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var v interface{}
	b, _ := io.ReadAll(resp.Body)
	json.Unmarshal(b, &v)
	return v, nil
}

func (b *Browser) alive() bool {
	_, err := b.cdpGet("/json/version", "GET")
	return err == nil
}

func (b *Browser) Start(visible bool, custom string, urls []string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cmd != nil && b.alive() && b.visible == visible {
		return nil
	}
	b.stopLocked()
	path := findBrowserKind(custom, b.kind)
	if path == "" {
		return errors.New("لم يُعثر على Chrome أو Edge في الجهاز — حدّد مسار المتصفح من الإعدادات")
	}
	os.MkdirAll(b.profile, 0o755)
	args := []string{fmt.Sprintf("--remote-debugging-port=%d", b.p()), "--user-data-dir=" + b.profile,
		"--remote-allow-origins=*", "--no-first-run", "--no-default-browser-check",
		"--disable-features=Translate,MediaRouter", "--disable-blink-features=AutomationControlled", "--disable-notifications", "--mute-audio", "--lang=ar"}
	if visible {
		args = append(args, "--window-size=1200,900")
		if len(urls) == 0 {
			urls = []string{"about:blank"}
		}
		args = append(args, urls...)
	} else {
		args = append(args, "--headless=new", "--window-size=1280,2200", "--user-agent="+UA, "about:blank")
	}
	cmd := exec.Command(path, args...)
	hideProcess(cmd, !visible)
	if err := cmd.Start(); err != nil {
		return err
	}
	b.cmd, b.visible = cmd, visible
	go cmd.Wait()
	for i := 0; i < 60; i++ {
		if b.alive() {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return errors.New("المتصفح لم يستجب")
}

func (b *Browser) Stop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stopLocked()
}

func (b *Browser) stopLocked() {
	if v, err := b.cdpGet("/json/version", "GET"); err == nil {
		if m, ok := v.(map[string]interface{}); ok {
			if ws, ok := m["webSocketDebuggerUrl"].(string); ok {
				if c, err := wsDial(ws); err == nil {
					c.call("Browser.close", nil, 5*time.Second)
					c.close()
				}
			}
		}
	}
	if b.cmd != nil && b.cmd.Process != nil {
		done := make(chan struct{})
		go func() {
			for i := 0; i < 16 && b.alive(); i++ {
				time.Sleep(500 * time.Millisecond)
			}
			close(done)
		}()
		<-done
		b.cmd.Process.Kill()
	}
	b.cmd = nil
	time.Sleep(700 * time.Millisecond)
}

type ScrapeResult struct {
	Name   string `json:"name"`
	Avatar string `json:"avatar"`
	Login  bool   `json:"login"`
	Items  []struct {
		Text      string `json:"text"`
		Link      string `json:"link"`
		Image     string `json:"image"`
		Published string `json:"published"`
		GUID      string `json:"guid"`
	} `json:"items"`
}

func (b *Browser) Scrape(target string) (*ScrapeResult, error) { return scrapeWith(b, target, extractJS) }

func scrapeWith(b *Browser, target, script string) (*ScrapeResult, error) {
	v, err := b.cdpGet("/json/new?"+url.QueryEscape("about:blank"), "PUT")
	if err != nil {
		return nil, err
	}
	tab, _ := v.(map[string]interface{})
	wsURL, _ := tab["webSocketDebuggerUrl"].(string)
	tid, _ := tab["id"].(string)
	if wsURL == "" {
		return nil, errors.New("تعذر فتح تبويب")
	}
	defer b.cdpGet("/json/close/"+tid, "GET")
	c, err := wsDial(wsURL)
	if err != nil {
		return nil, err
	}
	defer c.close()
	c.call("Page.enable", nil, 10*time.Second)
	if _, err := c.call("Page.navigate", map[string]interface{}{"url": target}, 30*time.Second); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(time.Second)
		r, err := c.call("Runtime.evaluate", map[string]interface{}{"expression": "document.readyState", "returnByValue": true}, 10*time.Second)
		if err == nil {
			if res, ok := r["result"].(map[string]interface{}); ok && res["value"] == "complete" {
				break
			}
		}
	}
	time.Sleep(3500 * time.Millisecond)
	r, err := c.call("Runtime.evaluate", map[string]interface{}{"expression": script, "awaitPromise": true, "returnByValue": true}, 90*time.Second)
	if err != nil {
		return nil, err
	}
	if ex, ok := r["exceptionDetails"].(map[string]interface{}); ok {
		return nil, fmt.Errorf("خطأ في قراءة الصفحة: %v", ex["text"])
	}
	res, _ := r["result"].(map[string]interface{})
	s, _ := res["value"].(string)
	out := &ScrapeResult{}
	if err := json.Unmarshal([]byte(s), out); err != nil {
		return nil, err
	}
	return out, nil
}

// ───────────────────────── جامع فيسبوك و X ─────────────────────────
type BrowserState struct {
	mu      sync.Mutex
	Mode    string  `json:"mode"`
	Error   string  `json:"error"`
	LastRun float64 `json:"last_run"`
	Current string  `json:"current"`
}

func (a *App) browserTargets() []*Source {
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	t := now()
	var all []*Source
	for _, x := range s.Sources {
		if x.FetchMode == "browser" && (x.Status == "active" || x.Status == "error" || x.Status == "expired") {
			iv := x.IntervalMin
			if iv < 1 {
				iv = 1
			}
			if t-x.LastCheck >= float64(iv*60) {
				all = append(all, x)
			}
		}
	}
	sortSources(all)
	if len(all) > 4 {
		all = all[:4]
	}
	var out []*Source
	for _, x := range all {
		x.LastCheck, x.Status = t, "updating"
		c := *x
		out = append(out, &c)
	}
	s.metaDirty = true
	return out
}

func (a *App) browserIngest(src *Source, r *ScrapeResult) {
	if r.Name != "" && (src.Name == "" || src.Name == strings.TrimPrefix(src.Username, "@") || src.Name == src.URL || strings.Contains(src.Name, "(@") || strings.Contains(src.Name, "•") || strings.Contains(src.Name, "Instagram")) {
		a.store.UpdateSource(src.ID, func(s *Source) { s.Name = cut(r.Name, 120) })
	}
	if r.Avatar != "" && src.Avatar == "" {
		if av := a.saveAvatar(src.ID, r.Avatar); av != "" {
			a.store.UpdateSource(src.ID, func(s *Source) { s.Avatar = av })
		}
	}
	var items []RawItem
	for _, it := range r.Items {
		text := strings.TrimSpace(it.Text)
		title := firstLine(text)
		if title == "" {
			title = "(منشور بدون نص)"
		}
		link := firstNonEmpty(it.Link, src.URL)
		if src.Platform == "tiktok" {
			text = cleanTikTok(text)
			title = firstLine(text)
			if title == "" {
				title = "(فيديو بدون وصف)"
			}
		}
		items = append(items, RawItem{GUID: firstNonEmpty(it.GUID, it.Link, title), Title: title, Summary: cut(text, 1500),
			Link: link, Image: it.Image, Published: parseDate(it.Published)})
	}
	a.ingest(src.ID, items)
	msg := ""
	if len(items) == 0 {
		msg = "لم تُقرأ منشورات في هذا الفحص — ستُعاد المحاولة تلقائيًا"
	}
	a.store.UpdateSource(src.ID, func(s *Source) {
		s.Status, s.LastSuccess, s.LastError = "active", now(), msg
	})
}

func (a *App) browserCollector() {
	for {
		a.bstate.mu.Lock()
		mode := a.bstate.Mode
		a.bstate.mu.Unlock()
		if mode == "login" {
			time.Sleep(3 * time.Second)
			continue
		}
		due := a.browserTargets()
		if len(due) == 0 {
			a.bstate.mu.Lock()
			idle := a.bstate.Mode == "running" && now()-a.bstate.LastRun > 600
			a.bstate.mu.Unlock()
			if idle {
				a.engine().Stop()
				a.setBState(func(b *BrowserState) { b.Mode = "off" })
			}
			time.Sleep(15 * time.Second)
			continue
		}
		visible := a.store.Setting("browser_visible") == "1"
		eng := a.engine()
		if err := eng.Start(visible, a.store.Setting("browser_path"), nil); err != nil {
			a.setBState(func(b *BrowserState) { b.Error = err.Error() })
			for _, s := range due {
				a.store.UpdateSource(s.ID, func(x *Source) { x.Status, x.LastError = "error", err.Error() })
			}
			time.Sleep(60 * time.Second)
			continue
		}
		a.setBState(func(b *BrowserState) { b.Mode, b.Error = "running", "" })
		for _, s := range due {
			a.bstate.mu.Lock()
			login := a.bstate.Mode == "login"
			a.bstate.mu.Unlock()
			if login {
				a.store.UpdateSource(s.ID, func(x *Source) { x.Status, x.LastCheck = "active", 0 })
				continue
			}
			a.setBState(func(b *BrowserState) { b.Current = s.URL })
			r, err := a.scrapeSource(eng, s)
			switch {
			case err != nil:
				a.store.UpdateSource(s.ID, func(x *Source) { x.Status, x.LastError = "error", "تعذر قراءة الصفحة: "+err.Error() })
			case r.Login && len(r.Items) == 0 && s.Platform != "tiktok" && (s.ItemCount == 0 || s.LoginMiss >= 2):
				// لا يُطلب تسجيل الدخول إلا إذا تكرر ذلك ثلاث مرات متتالية لمصدر سبق رصده
				a.store.UpdateSource(s.ID, func(x *Source) {
					x.Status, x.LastError, x.LoginMiss = "expired", "يجب تسجيل الدخول — اضغط «تسجيل الدخول» على بطاقة المصدر", x.LoginMiss+1
				})
			default:
				a.store.UpdateSource(s.ID, func(x *Source) {
					if r.Login && len(r.Items) == 0 {
						x.LoginMiss++
					} else if len(r.Items) > 0 {
						x.LoginMiss = 0
					}
				})
				a.browserIngest(s, r)
			}
			time.Sleep(time.Duration(3+s.ID%4) * time.Second)
		}
		a.setBState(func(b *BrowserState) { b.Current, b.LastRun = "", now() })
		time.Sleep(5 * time.Second)
	}
}

func (a *App) setBState(fn func(*BrowserState)) {
	a.bstate.mu.Lock()
	fn(a.bstate)
	a.bstate.mu.Unlock()
}

func (a *App) browserLogin(sites []string) error {
	a.setBState(func(b *BrowserState) { b.Mode = "login" })
	urls := map[string]string{"facebook": "https://www.facebook.com/login", "x": "https://x.com/login",
		"instagram": "https://www.instagram.com/accounts/login/", "tiktok": "https://www.tiktok.com/login"}
	var list []string
	for _, s := range sites {
		if u, ok := urls[s]; ok {
			list = append(list, u)
		}
	}
	if len(list) == 0 {
		list = []string{urls["facebook"], urls["x"]}
	}
	eng := a.engine()
	eng.Stop()
	err := eng.Start(true, a.store.Setting("browser_path"), list)
	if err != nil {
		a.setBState(func(b *BrowserState) { b.Mode, b.Error = "off", err.Error() })
		return err
	}
	// عند إغلاق المستخدم نافذة تسجيل الدخول يُستأنف الرصد تلقائيًا
	go func() {
		time.Sleep(3 * time.Second)
		for eng.LoginOpen() {
			time.Sleep(2 * time.Second)
		}
		a.bstate.mu.Lock()
		still := a.bstate.Mode == "login"
		a.bstate.mu.Unlock()
		if still {
			a.browserDone()
		}
	}()
	return nil
}

func (a *App) browserDone() {
	a.engine().Stop()
	a.store.SetSetting("browser_logged", "1")
	a.setBState(func(b *BrowserState) { b.Mode = "off" })
	a.store.mu.Lock()
	for _, s := range a.store.Sources {
		if s.FetchMode == "browser" && (s.Status == "expired" || s.Status == "error") {
			s.Status, s.LastCheck = "active", 0
		}
	}
	a.store.mu.Unlock()
}

func (b *Browser) LoginOpen() bool { return b.visible && b.alive() }

// scrapeSource يقرأ منشورات الحساب. لمنصة X نبدأ بالخط الزمني العام (لا يحتاج تسجيل دخول)
// ثم صفحة الحساب نفسها (تحتاج تسجيل الدخول) إذا لم تُرجع الأولى شيئًا.
var (
	ttOnce sync.Once
	ttEng  Engine
)

// تيك توك يرفض عرض الفيديوهات للمتصفح المخفي (headless)، فنقرؤه بمتصفح ويندوز المدمج
// (WebView2) الذي يعمل كمتصفح عادي في نافذة خارج الشاشة دون زر في شريط المهام
func (a *App) tiktokEngine() Engine {
	ttOnce.Do(func() { ttEng = newEmbedded(filepath.Join(a.dataDir, "tiktok-browser")) })
	return ttEng
}

func (a *App) scrapeSource(eng Engine, s *Source) (*ScrapeResult, error) {
	if s.Platform == "tiktok" && a.engineKind() != "embedded" && embeddedAvailable() {
		if r, err := a.tiktokEngine().Scrape(s.URL); err == nil && r != nil && len(r.Items) > 0 {
			return r, nil
		}
	}
	r, err := eng.Scrape(s.URL)
	if s.Platform == "x" && (err != nil || len(r.Items) == 0) {
		// احتياط: الخط الزمني العام لـ X (محدود الطلبات)
		if u := strings.TrimPrefix(pathUser(s.URL), "@"); u != "" && !isDigits(u) {
			time.Sleep(2 * time.Second)
			if r2, err2 := eng.Scrape("https://syndication.twitter.com/srv/timeline-profile/screen-name/" + url.PathEscape(u)); err2 == nil && len(r2.Items) > 0 {
				return r2, nil
			}
		}
	}
	return r, err
}

// cleanTikTok يزيل عبارة «تم إنشاء … بواسطة … باستخدام …» التي يضيفها تيك توك لوصف الفيديو
func cleanTikTok(s string) string {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "تم إنشاء"))
	if b := strings.LastIndex(s, "بواسطة"); b > 0 && strings.Contains(s[b:], "باستخدام") {
		s = s[:b]
	}
	if i := strings.Index(strings.ToLower(s), " created by "); i > 0 && strings.Contains(strings.ToLower(s[i:]), " with ") {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// fixTikTokItems ينظّف مواد تيك توك المحفوظة بالإصدارات السابقة
func (a *App) fixTikTokItems() {
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, it := range s.Items {
		src := s.Sources[it.SourceID]
		if src == nil || src.Platform != "tiktok" || !strings.HasPrefix(strings.TrimSpace(it.Title), "تم إنشاء") {
			continue
		}
		it.Summary = cleanTikTok(it.Summary)
		it.Title = firstLine(firstNonEmpty(it.Summary, cleanTikTok(it.Title)))
		s.itemDirty = true
	}
	for _, src := range s.Sources {
		if src.Platform == "tiktok" && src.Status == "expired" {
			src.Status, src.LastError, src.LoginMiss = "active", "", 0
			s.metaDirty = true
		}
		if src.Platform == "tiktok" && strings.Contains(src.Name, "(@") {
			src.Name = cleanSocialName(src.Name, strings.TrimPrefix(src.Username, "@"))
			s.metaDirty = true
		}
	}
}
