package main

import (
	"os/exec"
	"syscall"
)

// hidden runs nuts, a program for the console, without one: nclipd has
// none, and Windows would open a window for it.
func hidden(run *exec.Cmd) {
	run.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000 /* CREATE_NO_WINDOW */}
}
