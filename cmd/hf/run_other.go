//go:build !unix

package main

import (
	"os"
	"os/exec"
)

func prepareApplication(cmd *exec.Cmd) {}
func signalApplication(cmd *exec.Cmd, sig os.Signal) {
	if err := cmd.Process.Signal(sig); err != nil {
		_ = cmd.Process.Kill()
	}
}
func applicationStatus(state *os.ProcessState) int { return state.ExitCode() }
