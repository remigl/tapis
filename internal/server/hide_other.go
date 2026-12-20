//go:build !windows

package server

import "os/exec"

func hide(c *exec.Cmd) {}
