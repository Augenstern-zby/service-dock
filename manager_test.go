package main

import (
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestHelper(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-3] != "dock-test-helper" {
		return
	}
	mode, dir := os.Args[len(os.Args)-2], os.Args[len(os.Args)-1]
	ready := filepath.Join(dir, "ready")
	stop := filepath.Join(dir, "stop")
	switch mode {
	case "serve":
		os.Remove(stop)
		if err := os.WriteFile(ready, []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
			os.Exit(2)
		}
		for {
			if _, err := os.Stat(stop); err == nil {
				os.Exit(0)
			}
			time.Sleep(10 * time.Millisecond)
		}
	case "stop":
		if err := os.WriteFile(stop, []byte("done"), 0600); err != nil {
			os.Exit(2)
		}
		os.Exit(0)
	default:
		os.Exit(3)
	}
}

func TestLifecycle(t *testing.T) {
	root := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	helper := func(mode string) []string {
		return []string{exe, "-test.run=TestHelper", "--", "dock-test-helper", mode, root}
	}
	for _, custom := range []bool{true, false} {
		t.Run(fmt.Sprint(custom), func(t *testing.T) {
			s := spec{Name: "docs-" + fmt.Sprint(custom), Dir: root, Start: helper("serve")}
			if custom {
				s.Stop = helper("stop")
			}
			m := manager{root: root, processes: map[string]*process{}}
			defer m.close()
			for count := 0; count < 2; count++ {
				if err := register(root, s); err != nil {
					t.Fatal(err)
				}
			}
			changed := s
			changed.Start = helper("different")
			if register(root, changed) == nil {
				t.Fatal("conflict was accepted")
			}
			for _, verb := range []string{"start", "restart"} {
				if err := m.act(s.Name, verb); err != nil {
					t.Fatal(err)
				}
				pid := m.processes[s.Name].cmd.Process.Pid
				limit := time.Now().Add(4 * time.Second)
				for {
					data, _ := os.ReadFile(filepath.Join(root, "ready"))
					if string(data) == strconv.Itoa(pid) {
						break
					}
					if time.Now().After(limit) {
						t.Fatal("process did not become ready")
					}
					time.Sleep(20 * time.Millisecond)
				}
			}
			if err := m.act(s.Name, "stop"); err != nil {
				t.Fatal(err)
			}
			if m.processes[s.Name].running() {
				t.Fatal("still running")
			}
			if custom {
				if _, err := os.Stat(filepath.Join(root, "stop")); err != nil {
					t.Fatal("stop command not run")
				}
			}
		})
	}
}

func TestBrowserBoundary(t *testing.T) {
	m := manager{root: t.TempDir(), processes: map[string]*process{}}
	handler := m.handler("9764", "testsecret")
	for _, test := range []struct {
		method, host, origin, header, token string
		want                                int
	}{{"GET", "evil.test", "", "", "", 403}, {"GET", "127.0.0.1:9764", "", "", "", 200}, {"POST", "127.0.0.1:9764", "http://elsewhere.test", "1", "", 403}, {"POST", "127.0.0.1:9764", "", "", "", 403}, {"POST", "127.0.0.1:9764", "http://127.0.0.1:9764", "1", "", 409}, {"POST", "127.0.0.1:9764", "", "", "testsecret", 409}} {
		path := "/api/services"
		if test.method == "POST" {
			path += "/unknown/start"
		}
		req := httptest.NewRequest(test.method, path, nil)
		req.Host = test.host
		req.Header.Set("Origin", test.origin)
		req.Header.Set("X-Dock-Action", test.header)
		req.Header.Set("X-Dock-Token", test.token)
		res := httptest.NewRecorder()
		handler(res, req)
		if res.Code != test.want {
			t.Fatalf("%+v: %d", test, res.Code)
		}
	}
}
