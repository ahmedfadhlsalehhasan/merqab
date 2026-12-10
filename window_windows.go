//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
)

var (
	user32              = syscall.NewLazyDLL("user32.dll")
	procMessageBox      = user32.NewProc("MessageBoxW")
	procShowWindow      = user32.NewProc("ShowWindow")
	procSetForeground   = user32.NewProc("SetForegroundWindow")
	procIsIconic        = user32.NewProc("IsIconic")
	mainWV              webview2.WebView
	mainMu              sync.Mutex
)

func msgBox(text, title string, flags uintptr) int {
	t, _ := syscall.UTF16PtrFromString(text)
	c, _ := syscall.UTF16PtrFromString(title)
	r, _, _ := procMessageBox.Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), flags|0x00100000|0x00080000) // RTL reading + right
	return int(r)
}

func fatal(msg string) { msgBox(msg, "مِرْقاب – MERQAB", 0x10) }

func focusWindow() {
	mainMu.Lock()
	w := mainWV
	mainMu.Unlock()
	if w == nil {
		return
	}
	w.Dispatch(func() {
		h := uintptr(w.Window())
		if r, _, _ := procIsIconic.Call(h); r != 0 {
			procShowWindow.Call(h, 9) // SW_RESTORE
		}
		procSetForeground.Call(h)
	})
}

func runWindow(a *App) {
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     false,
		AutoFocus: true,
		DataPath:  filepath.Join(a.dataDir, "webview"),
		WindowOptions: webview2.WindowOptions{
			Title:  windowTitle(a),
			Width:  1380,
			Height: 880,
			IconId: 1,
			Center: true,
		},
	})
	if w == nil {
		// WebView2 غير متوفر: نفتح الواجهة في نافذة Edge كتطبيق مستقل
		edge := filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`)
		if _, err := os.Stat(edge); err != nil {
			edge = filepath.Join(os.Getenv("ProgramFiles"), `Microsoft\Edge\Application\msedge.exe`)
		}
		cmd := exec.Command(edge, "--app="+a.url, "--user-data-dir="+filepath.Join(a.dataDir, "app-window"), "--window-size=1380,880")
		if err := cmd.Run(); err != nil {
			fatal("لم يُعثر على مكوّن WebView2 من مايكروسوفت.\nثبّته مجانًا من:\nhttps://go.microsoft.com/fwlink/p/?LinkId=2124703\nثم أعد تشغيل مرقاب.\n\nWebView2 runtime is required: https://go.microsoft.com/fwlink/p/?LinkId=2124703")
		}
		return
	}
	defer w.Destroy()
	w.SetSize(1000, 640, webview2.HintMin)
	confirmOnClose(uintptr(w.Window()), a)
	mainMu.Lock()
	mainWV = w
	mainMu.Unlock()
	w.Navigate(a.url)
	for _, x := range os.Args[1:] {
		if x == "--minimized" {
			procShowWindow.Call(uintptr(w.Window()), 6) // SW_MINIMIZE
		}
	}
	w.Run()
	mainMu.Lock()
	mainWV = nil
	mainMu.Unlock()
}

func windowTitle(a *App) string {
	return "مِرْقاب – MERQAB"
}

func quitWindow() {
	mainMu.Lock()
	w := mainWV
	mainMu.Unlock()
	if w == nil {
		os.Exit(0)
	}
	quitting = true
	w.Dispatch(func() { w.Terminate() })
}

// setStartup يضيف/يزيل التشغيل التلقائي عند تسجيل الدخول
func setStartup(on bool) {
	if isPackaged() {
		return // نسخة المتجر: التشغيل التلقائي يُدار من إعدادات ويندوز (StartupTask)
	}
	key := `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
	var cmd *exec.Cmd
	if on {
		self, _ := os.Executable()
		cmd = exec.Command("reg", "add", key, "/v", "Merqab", "/t", "REG_SZ", "/d", `"`+self+`" --minimized`, "/f")
	} else {
		cmd = exec.Command("reg", "delete", key, "/v", "Merqab", "/f")
	}
	hideProcess(cmd, true)
	cmd.Run()
}

// ───────────── تأكيد قبل إغلاق النافذة ─────────────
var (
	procCallWindowProc = user32.NewProc("CallWindowProcW")
	procSetWndLongPtr  = user32.NewProc("SetWindowLongPtrW")
	origWndProc        uintptr
	closeApp           *App
	quitting           bool
)

func confirmOnClose(hwnd uintptr, a *App) {
	closeApp = a
	cb := syscall.NewCallback(func(h, msg, wp, lp uintptr) uintptr {
		if msg == 0x0010 && !quitting { // WM_CLOSE
			text, title := "هل تريد إغلاق مِرْقاب؟\n\nسيتوقف الرصد حتى تفتح البرنامج مرة أخرى.", "مِرْقاب – MERQAB"
			if closeApp != nil && closeApp.store.Setting("lang") == "en" {
				text = "Do you want to close Merqab?\n\nMonitoring will stop until you open the program again."
			}
			t, _ := syscall.UTF16PtrFromString(text)
			c, _ := syscall.UTF16PtrFromString(title)
			flags := uintptr(0x4 | 0x20 | 0x100) // YESNO | ICONQUESTION | DEFBUTTON2
			if closeApp == nil || closeApp.store.Setting("lang") != "en" {
				flags |= 0x00100000 | 0x00080000 // RTL
			}
			r, _, _ := procMessageBox.Call(h, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), flags)
			if r != 6 { // IDYES
				return 0
			}
			quitting = true
		}
		ret, _, _ := procCallWindowProc.Call(origWndProc, h, msg, wp, lp)
		return ret
	})
	origWndProc, _, _ = procSetWndLongPtr.Call(hwnd, ^uintptr(3), cb) // GWLP_WNDPROC = -4
}

// isPackaged يعرف إن كان البرنامج يعمل كحزمة MSIX (نسخة متجر مايكروسوفت)
func isPackaged() bool {
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetCurrentPackageFullName")
	if proc.Find() != nil {
		return false
	}
	var n uint32
	r, _, _ := proc.Call(uintptr(unsafe.Pointer(&n)), 0)
	return r != 15700 // APPMODEL_ERROR_NO_PACKAGE
}
