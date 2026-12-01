package main

import (
	"fmt"
	"net/http/httptest"
	"net/url"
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
	}{
		{"GET", "evil.test", "", "", "", 403},
		{"GET", "127.0.0.1:9764", "", "", "", 200},
		{"GET", "192.168.1.13:9764", "", "", "", 200},
		{"POST", "192.168.1.13:9764", "http://elsewhere.test", "1", "", 403},
		{"POST", "192.168.1.13:9764", "http://192.168.1.13:9764", "1", "", 409},
		{"POST", "127.0.0.1:9764", "", "", "", 403},
		{"POST", "127.0.0.1:9764", "http://127.0.0.1:9764", "1", "", 409},
		{"POST", "127.0.0.1:9764", "", "", "testsecret", 409},
	} {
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

func TestScheduleAndDelete(t *testing.T) {
	root := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s := spec{Name: "preview", Dir: root, Start: []string{exe, "-test.run=TestHelper", "--", "dock-test-helper", "serve", root}}
	if err := register(root, s); err != nil {
		t.Fatal(err)
	}
	m := manager{root: root, processes: map[string]*process{}}
	defer m.close()
	post := func(action, token string, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/services/preview/"+action, nil)
		req.Host = "localhost:9764"
		req.Header.Set("X-Dock-Token", token)
		res := httptest.NewRecorder()
		m.handler("9764", "secret")(res, req)
		if res.Code != want {
			t.Fatalf("%s: %d %s", action, res.Code, res.Body.String())
		}
	}
	post("schedule?start=08:00&stop=18:30", "", 403)
	post("schedule?start=08:00&stop=18:30", "secret", 200)
	post("schedule?start=&stop=25:00", "secret", 409)
	post("schedule?start=08:00&stop=08:00", "secret", 409)
	post("schedule", "secret", 400)
	address := "http://127.0.0.1:8123/docs?view=wide&lang=zh#intro"
	setURL := "url?" + url.Values{"url": {address}}.Encode()
	post(setURL, "", 403)
	post(setURL, "secret", 200)
	post("url?url=javascript%3Aalert%281%29", "secret", 409)
	post("url?url=localhost%3A8123", "secret", 409)
	post("url?url=https%3A%2F%2Fuser%40localhost", "secret", 409)
	post("url?url=https%3A%2F%2Flocalhost%3A65536", "secret", 409)
	post("url", "secret", 400)
	if err := register(root, s); err != nil {
		t.Fatal(err)
	}
	rows, err := m.list()
	if err != nil || len(rows) != 1 || rows[0].URL != address || rows[0].Schedule != (dailySchedule{Start: "08:00", Stop: "18:30"}) {
		t.Fatalf("URL or schedule not preserved: %+v, %v", rows, err)
	}
	morning := time.Date(2026, 11, 22, 8, 0, 0, 0, time.Local)
	m.runDue(morning.Add(-time.Minute))
	if m.processes[s.Name].running() {
		t.Fatal("started early")
	}
	m.runDue(morning)
	if !m.processes[s.Name].running() {
		t.Fatal("expected running service")
	}
	proc := m.processes[s.Name]
	post("url?url=", "secret", 200)
	rows, err = m.list()
	if err != nil || len(rows) != 1 || rows[0].URL != "" || m.processes[s.Name] != proc || !proc.running() {
		t.Fatalf("clearing the URL should leave the running process unchanged: %+v, %v", rows, err)
	}
	m.runDue(morning.Add(10*time.Hour + 30*time.Minute))
	if m.processes[s.Name].running() {
		t.Fatal("scheduled stop failed")
	}
	post("schedule?start=&stop=", "secret", 200)
	m.runDue(morning.AddDate(0, 0, 1))
	if m.processes[s.Name].running() {
		t.Fatal("cancelled start ran")
	}
	post("delete", "", 403)
	post("delete", "secret", 200)
	rows, err = m.list()
	if err != nil || len(rows) != 0 || len(m.processes) != 0 {
		t.Fatalf("deletion incomplete: %+v, %v", rows, err)
	}
	if _, err := os.Stat(filepath.Join(root, s.Name+".log")); err != nil {
		t.Fatal("log not preserved:", err)
	}
	post("delete", "secret", 409)
}

func TestUnmanageRunning(t *testing.T) {
	root := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	helper := func(mode string) []string {
		return []string{exe, "-test.run=TestHelper", "--", "dock-test-helper", mode, root}
	}
	s := spec{Name: "preview", Dir: root, Start: helper("serve"), Stop: helper("stop"), Schedule: dailySchedule{Stop: "09:00"}}
	if err := register(root, s); err != nil {
		t.Fatal(err)
	}
	m := manager{root: root, processes: map[string]*process{}}
	if err := m.act(s.Name, "start"); err != nil {
		t.Fatal(err)
	}
	proc := m.processes[s.Name]
	t.Cleanup(func() {
		if proc.running() {
			proc.cmd.Process.Kill()
			<-proc.done
		}
	})
	deadline := time.Now().Add(4 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(root, "ready")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("service did not become ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := m.act(s.Name, "delete"); err != nil {
		t.Fatal(err)
	}
	m.runDue(time.Date(2026, 11, 22, 9, 0, 0, 0, time.Local))
	m.close()
	rows, err := m.list()
	if err != nil || len(rows) != 0 || len(m.processes) != 0 {
		t.Fatalf("still managed: %+v, %v", rows, err)
	}
	if _, err := os.Stat(filepath.Join(root, "stop")); !os.IsNotExist(err) {
		t.Fatal("unexpected stop hook", err)
	}
	if err := os.WriteFile(filepath.Join(root, "stop"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if !proc.wait(4*time.Second) || proc.err != nil {
		t.Fatal("detached process did not exit normally")
	}
}
