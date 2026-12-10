package main

// محركات متصفح الرصد لفيسبوك و X وإنستغرام وتيك توك:
//   embedded — متصفح مدمج داخل البرنامج (WebView2)
//   chrome / edge — عبر بروتوكول DevTools
//   firefox — عبر بروتوكول WebDriver BiDi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

type Engine interface {
	Start(visible bool, custom string, urls []string) error
	Scrape(url string) (*ScrapeResult, error)
	Stop()
	LoginOpen() bool // هل ما زالت نافذة تسجيل الدخول مفتوحة؟
}

var (
	engMu   sync.Mutex
	engines = map[string]Engine{}
)

// engineKind متصفح الرصد المختار. الافتراضي "auto" = Chrome ثم Edge (الطريقة المجرّبة)
func (a *App) engineKind() string {
	k := a.store.Setting("monitor_browser")
	switch k {
	case "chrome", "edge", "firefox":
		return k
	case "embedded":
		if embeddedAvailable() {
			return k
		}
	}
	return "auto"
}

func (a *App) engine() Engine {
	k := a.engineKind()
	engMu.Lock()
	defer engMu.Unlock()
	if e := engines[k]; e != nil {
		return e
	}
	var e Engine
	switch k {
	case "embedded":
		e = newEmbedded(filepath.Join(a.dataDir, "embedded-browser"))
	case "firefox":
		e = &Firefox{profile: filepath.Join(a.dataDir, "firefox-profile")}
	case "edge":
		e = &Browser{kind: "edge", profile: filepath.Join(a.dataDir, "edge-profile")}
	case "chrome":
		e = &Browser{kind: "chrome", profile: filepath.Join(a.dataDir, "browser-profile")}
	default: // auto — نفس ملف الدخول المستخدم سابقًا
		e = &Browser{kind: "", profile: filepath.Join(a.dataDir, "browser-profile")}
	}
	engines[k] = e
	return e
}

func (a *App) stopEngines() {
	engMu.Lock()
	defer engMu.Unlock()
	for _, e := range engines {
		e.Stop()
	}
}

func availableEngines(custom string) map[string]bool {
	return map[string]bool{
		"auto":     findBrowserKind("", "") != "",
		"embedded": embeddedAvailable(),
		"chrome":   findBrowserKind("", "chrome") != "",
		"edge":     findBrowserKind("", "edge") != "",
		"firefox":  findBrowserKind("", "firefox") != "",
	}
}

// ───────────────────────── Firefox (WebDriver BiDi) ─────────────────────────
const bidiPort = 9334

type Firefox struct {
	mu      sync.Mutex
	profile string
	cmd     *exec.Cmd
	visible bool
	ws      *wsConn
	id      int
}

func (f *Firefox) alive() bool {
	c := http.Client{Timeout: 2 * time.Second}
	r, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/json", bidiPort))
	if err != nil {
		return false
	}
	r.Body.Close()
	return true
}

func (f *Firefox) Start(visible bool, custom string, urls []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cmd != nil && f.ws != nil && f.visible == visible && len(urls) == 0 {
		return nil
	}
	f.stopLocked()
	path := findBrowserKind(custom, "firefox")
	if path == "" {
		return errors.New("لم يُعثر على Firefox في الجهاز")
	}
	os.MkdirAll(f.profile, 0o755)
	userJS := `user_pref("browser.shell.checkDefaultBrowser", false);
user_pref("browser.aboutwelcome.enabled", false);
user_pref("datareporting.policy.dataSubmissionEnabled", false);
user_pref("toolkit.telemetry.reportingpolicy.firstRun", false);
user_pref("browser.startup.homepage_override.mstone", "ignore");
user_pref("media.autoplay.default", 5);
user_pref("dom.webnotifications.enabled", false);
`
	os.WriteFile(filepath.Join(f.profile, "user.js"), []byte(userJS), 0o644)
	args := []string{"--remote-debugging-port", fmt.Sprint(bidiPort), "--profile", f.profile, "--no-remote"}
	if !visible {
		args = append(args, "--headless", "--width=1280", "--height=2200")
	}
	args = append(args, urls...)
	cmd := exec.Command(path, args...)
	hideProcess(cmd, !visible)
	if err := cmd.Start(); err != nil {
		return err
	}
	f.cmd, f.visible = cmd, visible
	go cmd.Wait()
	var err error
	for i := 0; i < 60; i++ {
		time.Sleep(500 * time.Millisecond)
		if f.ws, err = wsDial(fmt.Sprintf("ws://127.0.0.1:%d/session", bidiPort)); err == nil {
			if _, err = f.call("session.new", map[string]interface{}{"capabilities": map[string]interface{}{}}, 15*time.Second); err == nil {
				return nil
			}
			f.ws.close()
			f.ws = nil
		}
	}
	return errors.New("Firefox لم يستجب: " + fmt.Sprint(err))
}

func (f *Firefox) call(method string, params map[string]interface{}, timeout time.Duration) (map[string]interface{}, error) {
	if f.ws == nil {
		return nil, errors.New("Firefox غير متصل")
	}
	f.id++
	id := f.id
	b, _ := json.Marshal(map[string]interface{}{"id": id, "method": method, "params": params})
	if err := f.ws.send(b); err != nil {
		return nil, err
	}
	f.ws.c.SetReadDeadline(time.Now().Add(timeout))
	defer f.ws.c.SetReadDeadline(time.Time{})
	for {
		raw, err := f.ws.recv()
		if err != nil {
			return nil, err
		}
		var m map[string]interface{}
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		if mid, ok := m["id"].(float64); !ok || int(mid) != id {
			continue
		}
		if m["type"] == "error" {
			return nil, fmt.Errorf("%v: %v", m["error"], m["message"])
		}
		r, _ := m["result"].(map[string]interface{})
		return r, nil
	}
}

func (f *Firefox) Scrape(target string) (*ScrapeResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, err := f.call("browsingContext.create", map[string]interface{}{"type": "tab"}, 20*time.Second)
	if err != nil {
		return nil, err
	}
	ctx, _ := r["context"].(string)
	defer f.call("browsingContext.close", map[string]interface{}{"context": ctx}, 10*time.Second)
	if _, err := f.call("browsingContext.navigate", map[string]interface{}{"context": ctx, "url": target, "wait": "complete"}, 45*time.Second); err != nil {
		return nil, err
	}
	time.Sleep(3500 * time.Millisecond)
	r, err = f.call("script.evaluate", map[string]interface{}{"expression": extractJS, "target": map[string]interface{}{"context": ctx},
		"awaitPromise": true, "resultOwnership": "none"}, 90*time.Second)
	if err != nil {
		return nil, err
	}
	if r["type"] == "exception" {
		return nil, errors.New("خطأ في قراءة الصفحة")
	}
	res, _ := r["result"].(map[string]interface{})
	s, _ := res["value"].(string)
	out := &ScrapeResult{}
	if err := json.Unmarshal([]byte(s), out); err != nil {
		return nil, err
	}
	return out, nil
}

func (f *Firefox) Stop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopLocked()
}

func (f *Firefox) stopLocked() {
	if f.ws != nil {
		f.call("browser.close", map[string]interface{}{}, 5*time.Second)
		f.ws.close()
		f.ws = nil
	}
	if f.cmd != nil && f.cmd.Process != nil {
		time.Sleep(800 * time.Millisecond)
		f.cmd.Process.Kill()
	}
	f.cmd = nil
}

func (f *Firefox) LoginOpen() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cmd != nil && f.visible && f.cmd.ProcessState == nil && f.ws != nil
}
