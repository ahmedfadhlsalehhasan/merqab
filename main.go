package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var appVersion = "1.0.0"

type App struct {
	store   *Store
	dataDir string
	events  *Events
	sem     chan struct{}
	browser *Browser
	bstate  *BrowserState
	url     string
}

func exeDir() string {
	self, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(self)
}

func appDataDir() string {
	if d := os.Getenv("MERQAB_DATA"); d != "" {
		return d
	}
	if _, err := os.Stat(filepath.Join(exeDir(), "portable")); err == nil {
		return filepath.Join(exeDir(), "data") // نسخة محمولة: البيانات بجانب البرنامج
	}
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	dir := filepath.Join(base, "Merqab")
	// ترحيل بيانات الإصدارات السابقة (مرصد)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		if _, err := os.Stat(filepath.Join(base, "Marsad")); err == nil {
			os.Rename(filepath.Join(base, "Marsad"), dir)
		}
	}
	return dir
}

// خيارات يمرّرها المثبّت ثم يخرج البرنامج
func handleInstallFlags() bool {
	args := os.Args[1:]
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "-install-options":
		portable, startup, lang := false, false, ""
		for _, a := range args[1:] {
			switch {
			case a == "-portable":
				portable = true
			case a == "-startup=1":
				startup = true
			case strings.HasPrefix(a, "-lang="):
				lang = strings.TrimPrefix(a, "-lang=")
			}
		}
		flag := filepath.Join(exeDir(), "portable")
		if portable {
			os.WriteFile(flag, []byte("1"), 0o644)
		} else {
			os.Remove(flag)
		}
		setStartup(startup)
		if lang != "" {
			dir := appDataDir()
			os.MkdirAll(dir, 0o755)
			st := NewStore(dir)
			if lang == "1" {
				st.SetSetting("lang", "en")
			} else {
				st.SetSetting("lang", "ar")
			}
			st.Save()
		}
		return true
	case "-uninstall-options":
		setStartup(false)
		return true
	}
	return false
}

func pingExisting(port int) bool {
	c := http.Client{Timeout: 2 * time.Second}
	r, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/api/ping", port))
	if err != nil {
		return false
	}
	defer r.Body.Close()
	b := make([]byte, 64)
	n, _ := r.Body.Read(b)
	return strings.Contains(string(b[:n]), "merqab") || strings.Contains(string(b[:n]), "marsad")
}

func main() {
	if handleInstallFlags() {
		return
	}
	const port = 8765
	// نسخة واحدة فقط: إذا كان البرنامج يعمل نُظهر نافذته
	if pingExisting(port) {
		http.Post(fmt.Sprintf("http://127.0.0.1:%d/api/focus", port), "application/json", strings.NewReader("{}"))
		return
	}
	dir := appDataDir()
	os.MkdirAll(dir, 0o755)
	a := &App{dataDir: dir, events: NewEvents(), sem: make(chan struct{}, 6), bstate: &BrowserState{Mode: "off"}}
	a.store = NewStore(dir)
	a.browser = &Browser{profile: filepath.Join(dir, "browser-profile")}
	a.cleanupDeleted()
	a.fixTikTokItems()

	host := "127.0.0.1"
	if a.store.Setting("lan_access") == "1" {
		host = "0.0.0.0"
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("%s:%d", host, port))
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			fatal("تعذر تشغيل محرك الرصد: " + err.Error())
			return
		}
	}
	a.url = fmt.Sprintf("http://127.0.0.1:%d/", ln.Addr().(*net.TCPAddr).Port)
	go http.Serve(ln, a.routesWithFocus())
	go a.scheduler()
	go a.browserCollector()

	runWindow(a) // تبقى حتى إغلاق النافذة
	a.store.Save()
	a.stopEngines()
	_ = runtime.GOOS
}

func (a *App) routesWithFocus() http.Handler {
	base := a.routes()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/focus" {
			focusWindow()
			writeJSON(w, map[string]bool{"ok": true})
			return
		}
		if r.URL.Path == "/api/quit" {
			writeJSON(w, map[string]bool{"ok": true})
			go func() { time.Sleep(200 * time.Millisecond); quitWindow() }()
			return
		}
		if r.URL.Path == "/api/version" {
			writeJSON(w, map[string]any{"version": appVersion, "data": a.dataDir, "packaged": isPackaged()})
			return
		}
		base.ServeHTTP(w, r)
	})
}
