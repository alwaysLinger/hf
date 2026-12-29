//go:build unix

package main

import (
	"os"
	"os/exec"
	"syscall"
)

func prepareApplication(cmd *exec.Cmd) {
	// A program reading from an interactive terminal must remain in its
	// foreground group. Builds and piped commands can own a separate group.
	if cmd.Stdin == os.Stdin {
		if info, err := os.Stdin.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
			if null, err := os.Stat(os.DevNull); err != nil || !os.SameFile(info, null) {
				return
			}
		}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func signalApplication(cmd *exec.Cmd, sig os.Signal) {
	if cmd.SysProcAttr != nil && cmd.SysProcAttr.Setpgid {
		_ = syscall.Kill(-cmd.Process.Pid, sig.(syscall.Signal))
		return
	}
	_ = cmd.Process.Signal(sig)
}

func applicationStatus(state *os.ProcessState) int {
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	return state.ExitCode()
}
