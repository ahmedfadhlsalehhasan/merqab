//go:build windows

package main

// المتصفح المدمج داخل مِرْقاب (WebView2): يعمل مخفيًا للرصد، ويظهر كنافذة لتسجيل الدخول.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	webview2 "github.com/jchv/go-webview2"
)

var (
	procSetWindowPos     = user32.NewProc("SetWindowPos")
	procGetWindowLongPtr = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtr = user32.NewProc("SetWindowLongPtrW")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
)

// park يُبقي النافذة "ظاهرة" للمتصفح (حتى لا يُبطئ الصفحات) لكن خارج الشاشة ودون زر في شريط المهام
func park(h uintptr) {
	ex, _, _ := procGetWindowLongPtr.Call(h, ^uintptr(19)) // GWL_EXSTYLE = -20
	procShowWindow.Call(h, 0)
	procSetWindowLongPtr.Call(h, ^uintptr(19), (ex|0x80)&^0x40000) // +TOOLWINDOW −APPWINDOW
	procSetWindowPos.Call(h, 0, uintptr(0xFFFFFFFFFFFF8300), uintptr(0xFFFFFFFFFFFF8300), 1280, 2000, 0x10|0x4) // -32000, NOACTIVATE|NOZORDER
	procShowWindow.Call(h, 4)                                                                                  // SW_SHOWNOACTIVATE
}

func unpark(h uintptr) {
	ex, _, _ := procGetWindowLongPtr.Call(h, ^uintptr(19))
	procShowWindow.Call(h, 0)
	procSetWindowLongPtr.Call(h, ^uintptr(19), (ex&^0x80)|0x40000)
	sw, _, _ := procGetSystemMetrics.Call(0)
	sh, _, _ := procGetSystemMetrics.Call(1)
	w, hh := uintptr(1150), uintptr(860)
	procSetWindowPos.Call(h, 0, (sw-w)/2, (sh-hh)/2, w, hh, 0x4)
	procShowWindow.Call(h, 5)
	procSetForeground.Call(h)
}

func embeddedAvailable() bool {
	// WebView2 موجود في ويندوز 10/11 المحدّث
	for _, base := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LOCALAPPDATA")} {
		if base == "" {
			continue
		}
		if m, _ := filepath.Glob(filepath.Join(base, `Microsoft\EdgeWebView\Application\*\msedgewebview2.exe`)); len(m) > 0 {
			return true
		}
	}
	return false
}

type Embedded struct {
	mu      sync.Mutex
	startMu sync.Mutex
	dir     string
	w       webview2.WebView
	loaded  chan struct{}
	report  chan string
	visible bool
}

func newEmbedded(dir string) Engine {
	return &Embedded{dir: dir, loaded: make(chan struct{}, 4), report: make(chan string, 1)}
}

// get يعيد نافذة المتصفح المدمج وينشئها عند الحاجة (دون حجز القفل أثناء الإنشاء)
func (e *Embedded) get() (webview2.WebView, error) {
	e.mu.Lock()
	w := e.w
	e.mu.Unlock()
	if w != nil {
		return w, nil
	}
	e.startMu.Lock()
	defer e.startMu.Unlock()
	e.mu.Lock()
	w = e.w
	e.mu.Unlock()
	if w != nil {
		return w, nil
	}
	if err := e.ensure(); err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.w == nil {
		return nil, errors.New("تعذر تشغيل المتصفح المدمج (WebView2)")
	}
	return e.w, nil
}

func (e *Embedded) ensure() error {
	started := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		os.MkdirAll(e.dir, 0o755)
		w := webview2.NewWithOptions(webview2.WebViewOptions{
			DataPath: e.dir,
			WindowOptions: webview2.WindowOptions{Title: "مِرْقاب – MERQAB · متصفح الرصد", Width: 1150, Height: 860, IconId: 1, Center: true},
		})
		if w == nil {
			started <- errors.New("تعذر تشغيل المتصفح المدمج (WebView2)")
			return
		}
		w.Bind("merqabLoaded", func() {
			select {
			case e.loaded <- struct{}{}:
			default:
			}
		})
		w.Bind("merqabReport", func(s string) {
			select {
			case e.report <- s:
			default:
			}
		})
		w.Init(`window.addEventListener('load',function(){try{merqabLoaded()}catch(e){}});`)
		park(uintptr(w.Window()))
		e.mu.Lock()
		e.w = w
		e.mu.Unlock()
		started <- nil
		w.Run()
		w.Destroy()
		e.mu.Lock()
		e.w = nil
		e.visible = false
		e.mu.Unlock()
	}()
	return <-started
}

func (e *Embedded) Start(visible bool, custom string, urls []string) error {
	w, err := e.get()
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.visible = visible
	e.mu.Unlock()
	w.Dispatch(func() {
		h := uintptr(w.Window())
		if visible {
			unpark(h)
			if len(urls) > 0 {
				w.Navigate(urls[0])
			}
		} else {
			park(h)
		}
	})
	return nil
}

func (e *Embedded) Scrape(target string) (*ScrapeResult, error) {
	w, err := e.get()
	if err != nil {
		return nil, err
	}
	for len(e.loaded) > 0 {
		<-e.loaded
	}
	for len(e.report) > 0 {
		<-e.report
	}
	w.Dispatch(func() { w.Navigate(target) })
	select {
	case <-e.loaded:
	case <-time.After(35 * time.Second):
	}
	time.Sleep(3500 * time.Millisecond)
	js := `(async function(){try{var r=await ` + strings.TrimSpace(extractJS) + `;merqabReport(r)}catch(x){merqabReport(JSON.stringify({items:[],error:String(x)}))}})();`
	w.Dispatch(func() { w.Eval(js) })
	select {
	case s := <-e.report:
		out := &ScrapeResult{}
		if err := json.Unmarshal([]byte(s), out); err != nil {
			return nil, err
		}
		return out, nil
	case <-time.After(90 * time.Second):
		return nil, errors.New("انتهت مهلة قراءة الصفحة")
	}
}

// Stop يخفي النافذة ويبقي الجلسة (تسجيل الدخول محفوظ في مجلد المتصفح)
func (e *Embedded) Stop() {
	e.mu.Lock()
	w := e.w
	e.mu.Unlock()
	if w != nil {
		w.Dispatch(func() { park(uintptr(w.Window())) })
	}
}

func (e *Embedded) LoginOpen() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.w != nil && e.visible
}
