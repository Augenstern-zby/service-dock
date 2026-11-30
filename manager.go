package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var validName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

type spec struct {
	Name     string        `json:"name"`
	Dir      string        `json:"cwd"`
	Start    []string      `json:"start"`
	Stop     []string      `json:"stop,omitempty"`
	URL      string        `json:"url,omitempty"`
	Schedule dailySchedule `json:"schedule"`
}

type dailySchedule struct {
	Start string `json:"start"`
	Stop  string `json:"stop"`
}

func (d dailySchedule) validate() error {
	for _, clock := range []string{d.Start, d.Stop} {
		if clock != "" {
			parsed, err := time.Parse("15:04", clock)
			if err != nil || parsed.Format("15:04") != clock {
				return errors.New("时间必须为 24 小时制 HH:MM")
			}
		}
	}
	if d.Start != "" && d.Start == d.Stop {
		return errors.New("启动和停止时间不能相同")
	}
	return nil
}

type status struct {
	Name     string        `json:"name"`
	Dir      string        `json:"cwd"`
	State    string        `json:"state"`
	PID      int           `json:"pid"`
	Custom   bool          `json:"customStop"`
	URL      string        `json:"url,omitempty"`
	Schedule dailySchedule `json:"schedule"`
}

func (s spec) validate() error {
	if !validName.MatchString(s.Name) || !filepath.IsAbs(s.Dir) || len(s.Start) == 0 || s.Start[0] == "" || (len(s.Stop) > 0 && s.Stop[0] == "") {
		return errors.New("无效的名称、工作目录或命令")
	}
	if s.URL != "" {
		address, err := url.Parse(s.URL)
		if err != nil || (address.Scheme != "http" && address.Scheme != "https") || address.Hostname() == "" || address.User != nil {
			return errors.New("请指定不含用户名或密码的完整 HTTP/HTTPS 地址")
		}
		if port := address.Port(); port != "" {
			if _, err := strconv.ParseUint(port, 10, 16); err != nil {
				return errors.New("访问地址的端口超出范围")
			}
		}
	}
	return s.Schedule.validate()
}

func resolve(argv []string) error {
	if len(argv) == 0 {
		return nil
	}
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return err
	}
	argv[0], err = filepath.Abs(path)
	return err
}

func register(root string, s spec) error {
	if err := s.validate(); err != nil {
		return err
	}
	if err := resolve(s.Start); err != nil {
		return err
	}
	if err := resolve(s.Stop); err != nil {
		return err
	}
	path := filepath.Join(root, s.Name+".json")
	data, err := os.ReadFile(path)
	if err == nil {
		var old spec
		if json.Unmarshal(data, &old) == nil {
			s.Schedule = old.Schedule
			s.URL = old.URL
			if reflect.DeepEqual(old, s) {
				return nil
			}
		}
		return errors.New("同名服务已有不同定义，未覆盖；请更换服务名")
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return writeSpec(path, s, false)
}

func writeSpec(path string, s spec, replace bool) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".register-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(s)
	cerr := file.Close()
	if err != nil {
		return err
	}
	if cerr != nil {
		return cerr
	}
	if replace {
		return os.Rename(file.Name(), path)
	}
	return os.Link(file.Name(), path)
}

type process struct {
	cmd     *exec.Cmd
	mu      sync.Mutex
	tree    *processTree
	done    chan struct{}
	err     error
	stopped bool
}

func launch(dir string, argv []string, log *os.File) (*process, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Stdout = log
	cmd.Stderr = log
	tree, err := startTree(cmd)
	if err != nil {
		return nil, err
	}
	proc := &process{cmd: cmd, tree: tree, done: make(chan struct{})}
	go func() { proc.err = cmd.Wait(); proc.kill(); close(proc.done) }()
	return proc, nil
}

func (p *process) kill() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.tree != nil {
		p.tree.kill()
		p.tree = nil
	}
}

func (p *process) forget(path string) error {
	if p == nil {
		return os.Remove(path)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.tree == nil {
		return os.Remove(path)
	}
	if err := p.tree.forget(path); err != nil {
		return err
	}
	p.tree = nil
	return nil
}

func (p *process) running() bool {
	if p == nil {
		return false
	}
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}
func (p *process) wait(limit time.Duration) bool {
	select {
	case <-p.done:
		return true
	case <-time.After(limit):
		return false
	}
}

type manager struct {
	root      string
	mu        sync.Mutex
	processes map[string]*process
}

func (m *manager) read(name string) (spec, error) {
	var s spec
	if !validName.MatchString(name) {
		return s, errors.New("无效服务名")
	}
	data, err := os.ReadFile(filepath.Join(m.root, name+".json"))
	if err != nil {
		return s, err
	}
	if err = json.Unmarshal(data, &s); err != nil {
		return s, err
	}
	if s.Name != name {
		return s, errors.New("登记名称不匹配")
	}
	return s, s.validate()
}

func (m *manager) list() ([]status, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := []status{}
	files, err := os.ReadDir(m.root)
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		ext := filepath.Ext(file.Name())
		if ext != ".json" {
			continue
		}
		s, err := m.read(file.Name()[:len(file.Name())-len(ext)])
		if err != nil {
			return nil, err
		}
		state := status{Name: s.Name, Dir: s.Dir, State: "inactive", Custom: len(s.Stop) > 0, URL: s.URL, Schedule: s.Schedule}
		p := m.processes[s.Name]
		if p.running() {
			state.State = "active"
			state.PID = p.cmd.Process.Pid
		} else if p != nil && !p.stopped && p.err != nil {
			state.State = "failed"
		}
		result = append(result, state)
	}
	return result, nil
}

func (m *manager) act(name, verb string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.read(name)
	if err != nil {
		return err
	}
	if verb == "delete" {
		if err := m.processes[name].forget(filepath.Join(m.root, name+".json")); err != nil {
			return err
		}
		delete(m.processes, name)
		return nil
	}
	return m.control(s, verb)
}

func (m *manager) setSchedule(name string, schedule dailySchedule) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := schedule.validate(); err != nil {
		return err
	}
	s, err := m.read(name)
	if err != nil {
		return err
	}
	s.Schedule = schedule
	return writeSpec(filepath.Join(m.root, name+".json"), s, true)
}

func (m *manager) setURL(name, address string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.read(name)
	if err != nil {
		return err
	}
	s.URL = address
	if err := s.validate(); err != nil {
		return err
	}
	return writeSpec(filepath.Join(m.root, name+".json"), s, true)
}

func (m *manager) runDue(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	files, err := os.ReadDir(m.root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取定时设置：", err)
		return
	}
	clock := now.Format("15:04")
	for _, file := range files {
		name, ok := strings.CutSuffix(file.Name(), ".json")
		if !ok {
			continue
		}
		s, err := m.read(name)
		if err == nil {
			switch clock {
			case s.Schedule.Start:
				err = m.control(s, "start")
			case s.Schedule.Stop:
				err = m.control(s, "stop")
			}
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, clock, name, err)
		}
	}
}

func (m *manager) control(s spec, verb string) error {
	p := m.processes[s.Name]
	if verb != "start" && verb != "stop" && verb != "restart" {
		return errors.New("未知操作")
	}
	if verb == "start" && p.running() {
		return nil
	}
	if verb != "start" && p.running() {
		if err := m.stop(s, p); err != nil {
			return err
		}
	}
	if verb == "stop" {
		return nil
	}
	log, err := os.OpenFile(filepath.Join(m.root, s.Name+".log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	p, err = launch(s.Dir, s.Start, log)
	if err != nil {
		failed := &process{err: err, done: make(chan struct{})}
		close(failed.done)
		m.processes[s.Name] = failed
		return err
	}
	m.processes[s.Name] = p
	return nil
}

func (m *manager) stop(s spec, p *process) error {
	if len(s.Stop) > 0 {
		log, err := os.OpenFile(filepath.Join(m.root, s.Name+".log"), os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		defer log.Close()
		hook, err := launch(s.Dir, s.Stop, log)
		if err != nil {
			return err
		}
		if !hook.wait(8 * time.Second) {
			hook.kill()
			<-hook.done
			return errors.New("项目停止命令超时，未重启")
		}
		if hook.err != nil {
			return fmt.Errorf("项目停止命令失败：%w", hook.err)
		}
		if !p.wait(4 * time.Second) {
			return errors.New("停止命令已完成，但服务仍在运行，未重启")
		}
	} else {
		softStop(p)
		if !p.wait(3 * time.Second) {
			p.kill()
			<-p.done
		}
	}
	p.stopped = true
	return nil
}

func (m *manager) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for name, p := range m.processes {
		if p.running() {
			s, err := m.read(name)
			if err == nil {
				err = m.stop(s, p)
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, name, err)
				p.kill()
				<-p.done
			}
		}
	}
}
