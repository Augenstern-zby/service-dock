package main

import (
	"os"
	"os/exec"
	"syscall"
)

type processTree struct{ pid int }

func startTree(cmd *exec.Cmd) (*processTree, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &processTree{pid: cmd.Process.Pid}, nil
}

func (tree *processTree) kill()                    { syscall.Kill(-tree.pid, syscall.SIGKILL) }
func (tree *processTree) forget(path string) error { return os.Remove(path) }

func softStop(p *process) { syscall.Kill(-p.cmd.Process.Pid, syscall.SIGTERM) }
func lockManager(file *os.File) error {
	return syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}
