package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

//go:embed service-dock/web service-dock/SKILL.md
var assets embed.FS

func jsonReply(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(value)
}

func (m *manager) handler(port, token string) http.HandlerFunc {
	web, _ := fs.Sub(assets, "service-dock/web")
	static := http.FileServerFS(web)
	host := hostMonitor{}
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		hostname, hostPort, err := net.SplitHostPort(r.Host)
		if err != nil || hostPort != port || (hostname != "localhost" && net.ParseIP(hostname).To4() == nil) {
			jsonReply(w, 403, map[string]string{"error": "请使用 IPv4 地址或 localhost 访问"})
			return
		}
		if r.Method == "GET" && r.URL.Path == "/api/services" {
			rows, err := m.list()
			if err != nil {
				jsonReply(w, 500, map[string]string{"error": err.Error()})
				return
			}
			w.Header().Set("X-Dock-OS", runtime.GOOS)
			jsonReply(w, 200, rows)
			return
		}
		if r.Method == "GET" && r.URL.Path == "/api/host" {
			jsonReply(w, 200, host.stats())
			return
		}
		if r.Method == "POST" {
			localUI := r.Header.Get("Origin") == "http://"+r.Host && r.Header.Get("X-Dock-Action") == "1"
			cli := r.Header.Get("Origin") == "" && token != "" && subtle.ConstantTimeCompare([]byte(token), []byte(r.Header.Get("X-Dock-Token"))) == 1
			if !localUI && !cli {
				jsonReply(w, 403, map[string]string{"error": "操作必须来自本机面板或 CLI"})
				return
			}
			parts := strings.Split(r.URL.Path, "/")
			if len(parts) == 5 && parts[1] == "api" && parts[2] == "services" {
				var err error
				switch parts[4] {
				case "schedule":
					params, parseErr := url.ParseQuery(r.URL.RawQuery)
					if parseErr != nil || len(params) != 2 || len(params["start"]) != 1 || len(params["stop"]) != 1 {
						jsonReply(w, 400, map[string]string{"error": "请分别指定启动和停止时间，留空表示关闭"})
						return
					}
					err = m.setSchedule(parts[3], dailySchedule{Start: params.Get("start"), Stop: params.Get("stop")})
				case "url":
					params, parseErr := url.ParseQuery(r.URL.RawQuery)
					if parseErr != nil || len(params) != 1 || len(params["url"]) != 1 {
						jsonReply(w, 400, map[string]string{"error": "请指定一个访问地址，留空表示清除"})
						return
					}
					err = m.setURL(parts[3], params.Get("url"))
				default:
					err = m.act(parts[3], parts[4])
				}
				if err != nil {
					jsonReply(w, 409, map[string]string{"error": err.Error()})
					return
				}
				jsonReply(w, 200, map[string]bool{"ok": true})
				return
			}
		}
		if r.Method == "GET" && (r.URL.Path == "/" || (!strings.HasSuffix(r.URL.Path, "/") && fs.ValidPath(strings.TrimPrefix(r.URL.Path, "/")))) {
			static.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	}
}

func serve(root, port string) error {
	lock, err := os.OpenFile(filepath.Join(root, "manager.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = lockManager(lock); err != nil {
		return errors.New("此数据目录已有管理器在运行")
	}
	listener, err := net.Listen("tcp4", "0.0.0.0:"+port)
	if err != nil {
		return err
	}
	defer listener.Close()
	port = strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	key := make([]byte, 32)
	if _, err = rand.Read(key); err != nil {
		return err
	}
	token := hex.EncodeToString(key)
	path := filepath.Join(root, "manager.token")
	if err = os.WriteFile(path, []byte(token), 0600); err != nil {
		return err
	}
	defer os.Remove(path)
	m := manager{root: root, processes: make(map[string]*process)}
	defer m.close()
	server := http.Server{Handler: m.handler(port, token), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	fmt.Printf("Service Dock: http://127.0.0.1:%s (listening on 0.0.0.0:%s)\n", port, port)
	for {
		next := time.Now().Truncate(time.Minute).Add(time.Minute)
		select {
		case err = <-done:
			return err
		case <-ctx.Done():
			return server.Shutdown(context.Background())
		case <-time.After(time.Until(next)):
			m.runDue(time.Now())
		}
	}
}

func installSkill() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, ".agents", "skills", "service-dock")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, "SKILL.md")
	body, _ := assets.ReadFile("service-dock/SKILL.md")
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, body) {
		fmt.Println(path)
		return nil
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fmt.Errorf("未覆盖已有 skill：%w", err)
	}
	_, err = file.Write(body)
	cerr := file.Close()
	if err != nil {
		return err
	}
	if cerr != nil {
		return cerr
	}
	fmt.Println(path)
	return nil
}

const usage = `Service Dock · 本机服务台
  service-dock serve                       启动面板（默认监听 0.0.0.0:9764）
  service-dock install-skill               为当前用户安装 Agent skill
  service-dock run NAME -- CMD ARG... [--stop-cmd CMD ARG...]
  service-dock start|stop|restart NAME     操作已登记服务
  service-dock delete NAME                 取消管理并清除定时，不改变服务运行状态
  service-dock schedule NAME HH:MM HH:MM   每日启动、停止时间，用 - 关闭对应定时
  service-dock url NAME URL                设置 Web 访问地址，用 - 清除
  service-dock list                        列出状态
可设置 SERVICE_DOCK_PORT 和 SERVICE_DOCK_HOME。`

func run(args []string) error {
	if len(args) == 0 {
		args = []string{"serve"}
	}
	if args[0] == "--help" || args[0] == "help" {
		fmt.Println(usage)
		return nil
	}
	if args[0] == "install-skill" {
		return installSkill()
	}
	root := os.Getenv("SERVICE_DOCK_HOME")
	if root == "" {
		config, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		root = filepath.Join(config, "service-dock")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	port := os.Getenv("SERVICE_DOCK_PORT")
	if port == "" {
		port = "9764"
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 {
		return errors.New("SERVICE_DOCK_PORT 应为 1–65535")
	}
	port = strconv.Itoa(number)
	if args[0] == "serve" {
		return serve(root, port)
	}
	method, path := "GET", "/api/services"
	if args[0] != "list" {
		if len(args) < 2 || !validName.MatchString(args[1]) {
			return errors.New(usage)
		}
		verb := args[0]
		if verb == "run" {
			if len(args) < 4 || args[2] != "--" {
				return errors.New(usage)
			}
			cwd, err := os.Getwd()
			if err != nil {
				return err
			}
			s := spec{Name: args[1], Dir: cwd, Start: args[3:]}
			for idx, arg := range s.Start {
				if arg == "--stop-cmd" {
					s.Stop = s.Start[idx+1:]
					s.Start = s.Start[:idx]
					if len(s.Stop) == 0 {
						return errors.New("--stop-cmd 缺少命令")
					}
					break
				}
			}
			if err := register(root, s); err != nil {
				return err
			}
			verb = "start"
		}
		method = "POST"
		path += "/" + args[1] + "/" + verb
		switch verb {
		case "schedule":
			if len(args) != 4 {
				return errors.New(usage)
			}
			schedule := dailySchedule{Start: args[2], Stop: args[3]}
			if schedule.Start == "-" {
				schedule.Start = ""
			}
			if schedule.Stop == "-" {
				schedule.Stop = ""
			}
			if err := schedule.validate(); err != nil {
				return err
			}
			path += "?" + url.Values{"start": {schedule.Start}, "stop": {schedule.Stop}}.Encode()
		case "url":
			if len(args) != 3 {
				return errors.New(usage)
			}
			address := args[2]
			if address == "-" {
				address = ""
			}
			path += "?" + url.Values{"url": {address}}.Encode()
		case "delete":
			if len(args) != 2 {
				return errors.New(usage)
			}
		case "start", "stop", "restart":
		default:
			return errors.New(usage)
		}
	}
	req, err := http.NewRequest(method, "http://127.0.0.1:"+port+path, nil)
	if err != nil {
		return err
	}
	if method == "POST" {
		token, err := os.ReadFile(filepath.Join(root, "manager.token"))
		if err != nil {
			return fmt.Errorf("请先运行 service-dock serve：%w", err)
		}
		req.Header.Set("X-Dock-Token", string(token))
	}
	client := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("无法连接管理器，请先运行 service-dock serve：%w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s: %s", resp.Status, body)
	}
	fmt.Print(string(body))
	return nil
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
