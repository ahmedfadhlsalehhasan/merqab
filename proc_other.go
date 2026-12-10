//go:build !windows

package main

import "os/exec"

func hideProcess(cmd *exec.Cmd, hide bool) {}

func openExternal(u string) error { return exec.Command("xdg-open", u).Start() }
