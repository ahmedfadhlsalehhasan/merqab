//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/signal"
)

func fatal(msg string) { fmt.Fprintln(os.Stderr, msg) }
func focusWindow()      {}

// على غير ويندوز (للتطوير والاختبار): نطبع الرابط وننتظر Ctrl+C
func runWindow(a *App) {
	fmt.Println("Merqab:", a.url)
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt)
	<-c
}

func quitWindow()        { os.Exit(0) }
func setStartup(on bool) {}

func isPackaged() bool { return false }
