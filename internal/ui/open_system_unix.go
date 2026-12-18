//go:build !windows

package coveui

import (
	"os/exec"
	"runtime"
)

func openSystemTarget(target string) {
	program := "xdg-open"
	if runtime.GOOS == "darwin" {
		program = "open"
	}
	go func() {
		cmd := exec.Command(program, target)
		if cmd.Start() == nil {
			_ = cmd.Wait()
		}
	}()
}
