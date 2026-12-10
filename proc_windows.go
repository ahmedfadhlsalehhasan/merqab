//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

func hideProcess(cmd *exec.Cmd, hide bool) {
	if hide {
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	}
}

func openExternal(u string) error {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", u).Start()
}
