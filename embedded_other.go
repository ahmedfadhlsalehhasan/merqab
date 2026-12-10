//go:build !windows

package main

func embeddedAvailable() bool       { return false }
func newEmbedded(dir string) Engine { return &Browser{kind: "chrome", profile: dir} }
