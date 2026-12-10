package main

// توليد تقارير PDF: يفتح صفحة التقرير في متصفح مخفي (Chrome/Edge) ويطبعها PDF.

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	pdfMu      sync.Mutex
	pdfBrowser *Browser
	pdfTimer   *time.Timer
)

func (a *App) makePDF(qs string) (string, error) {
	pdfMu.Lock()
	defer pdfMu.Unlock()
	if pdfBrowser == nil {
		pdfBrowser = &Browser{kind: "", port: 9335, pdf: true, profile: filepath.Join(a.dataDir, "pdf-profile")}
	}
	b := pdfBrowser
	if pdfTimer != nil {
		pdfTimer.Stop()
	}
	if err := b.Start(false, a.store.Setting("browser_path"), nil); err != nil {
		return "", errors.New("لتصدير PDF يلزم وجود Chrome أو Edge على الجهاز")
	}
	// إغلاق المتصفح بعد دقيقتين من آخر تقرير
	defer func() { pdfTimer = time.AfterFunc(2*time.Minute, func() { pdfMu.Lock(); b.Stop(); pdfMu.Unlock() }) }()

	v, err := b.cdpGet("/json/new?"+url.QueryEscape("about:blank"), "PUT")
	if err != nil {
		return "", err
	}
	tab, _ := v.(map[string]interface{})
	wsURL, _ := tab["webSocketDebuggerUrl"].(string)
	tid, _ := tab["id"].(string)
	if wsURL == "" {
		return "", errors.New("تعذر فتح صفحة التقرير")
	}
	defer b.cdpGet("/json/close/"+tid, "GET")
	c, err := wsDial(wsURL)
	if err != nil {
		return "", err
	}
	defer c.close()
	c.call("Page.enable", nil, 10*time.Second)
	if _, err := c.call("Page.navigate", map[string]interface{}{"url": a.url + "report.html?" + qs}, 30*time.Second); err != nil {
		return "", err
	}
	ready := false
	for i := 0; i < 120 && !ready; i++ {
		time.Sleep(500 * time.Millisecond)
		r, err := c.call("Runtime.evaluate", map[string]interface{}{"expression": "window.__ready === true", "returnByValue": true}, 10*time.Second)
		if err == nil {
			if res, ok := r["result"].(map[string]interface{}); ok && res["value"] == true {
				ready = true
			}
		}
	}
	if !ready {
		return "", errors.New("انتهت مهلة تجهيز التقرير")
	}
	footer := `<div style="font-family:Segoe UI,Tahoma,sans-serif;font-size:8px;color:#94a3b8;width:100%;text-align:center">مِرْقاب – MERQAB · <span class="pageNumber"></span> / <span class="totalPages"></span></div>`
	r, err := c.call("Page.printToPDF", map[string]interface{}{
		"printBackground": true, "preferCSSPageSize": true, "displayHeaderFooter": true,
		"headerTemplate": "<div></div>", "footerTemplate": footer,
	}, 180*time.Second)
	if err != nil {
		return "", err
	}
	data, _ := r["data"].(string)
	pdf, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(pdf) < 100 {
		return "", errors.New("تعذر إنشاء ملف PDF")
	}
	home, _ := os.UserHomeDir()
	dir := filepath.Join(home, "Downloads")
	os.MkdirAll(dir, 0o755)
	name := "Merqab-Report-" + time.Now().Format("2006-01-02-150405") + ".pdf"
	if t := reportFileTitle(qs); t != "" {
		name = t + " " + time.Now().Format("2006-01-02 1504") + ".pdf"
	}
	fn := filepath.Join(dir, name)
	if err := os.WriteFile(fn, pdf, 0o644); err != nil {
		return "", err
	}
	return fn, nil
}

// reportFileTitle اسم ملف آمن من عنوان التقرير
func reportFileTitle(qs string) string {
	v, err := url.ParseQuery(qs)
	if err != nil {
		return ""
	}
	t := strings.TrimSpace(v.Get("title"))
	if t == "" {
		return ""
	}
	t = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`\/:*?"<>|&#'`, r) || r < 32 {
			return -1
		}
		return r
	}, t)
	return cut(strings.TrimSpace(t), 60)
}

func reportLogoPath(dir string) string { return filepath.Join(dir, "report-logo") }

var _ = fmt.Sprint
