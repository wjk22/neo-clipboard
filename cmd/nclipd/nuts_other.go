//go:build !windows

package main

import "os/exec"

// hidden: only Windows opens a window for a program of the console.
func hidden(*exec.Cmd) {}
