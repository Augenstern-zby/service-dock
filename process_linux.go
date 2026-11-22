package main

import (
	"os"
	"os/exec"
	"sync"
	"syscall"
)

func startTree(cmd *exec.Cmd) (func(), error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	pid := cmd.Process.Pid
	return sync.OnceFunc(func() { syscall.Kill(-pid, syscall.SIGKILL) }), nil
}

func softStop(p *process) { syscall.Kill(-p.cmd.Process.Pid, syscall.SIGTERM) }
func lockManager(file *os.File) error {
	return syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}
