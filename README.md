# Service Dock · 服务工作台

一个 Go 可执行文件管理 Windows / Linux 本机开发服务。浏览器界面、图标、动效、Agent skill 全部内嵌，运行无需 Python、Node、systemd 或互联网。

点顶栏「本机统计」查看 CPU、内存、物理磁盘容量、磁盘读写和网络收发速率。每块物理磁盘显示可归属到该盘的文件系统已用量和整盘容量。无法读取已用量或卷跨多块磁盘时，已用量显示为「—」。Linux 显示 1 分钟系统负载，Windows 显示 CPU 等待队列。面板可见时每两秒刷新，CPU 和速率需要两次采样。网络速率合计已启用的非回环接口。

## 安装

从 `dist/` 解压对应平台的 ZIP。Linux 执行 `./service-dock serve`，Windows 在 PowerShell 执行 `.\service-dock.exe serve`（也可双击）。默认监听所有 IPv4 接口。本机打开 **http://127.0.0.1:9764**，同一局域网的设备可用 `http://主机IP:9764` 访问。保留管理器进程；关闭浏览器不影响服务。Ctrl+C 会停止受管服务再退出。

另开终端，在解压目录执行 `./service-dock install-skill` 或 `.\service-dock.exe install-skill`，新开 Agent 会话。如果二进制不在 PATH，请把绝对路径告诉 Agent。安装仅写入 `~/.agents/skills/service-dock/SKILL.md`，不同内容不会被覆盖。其他兼容客户端可复制该文件至其 skill 目录。

## 登记与控制

在项目里告诉 Agent：「启动本项目的预览服务，登记项目的启动和停止命令」。Agent 从项目脚本、README 查找两条命令。也可手动执行（以下假设二进制在 PATH）：

```sh
service-dock run web-preview -- ./scripts/serve.sh --stop-cmd ./scripts/stop.sh
service-dock list
service-dock restart web-preview
service-dock stop web-preview
```

Windows 示例：`service-dock run web-preview -- powershell.exe -NoProfile -File .\serve.ps1 --stop-cmd powershell.exe -NoProfile -File .\stop.ps1`。示例脚本由项目提供。若没有专用停止命令，省略整个 `--stop-cmd ...`，例如 `service-dock run docs -- python3 -m http.server 8123 --bind 127.0.0.1`。

Web 服务登记后，可执行 `service-dock url docs http://127.0.0.1:8123` 保存访问地址。点击服务名下的地址可在新标签页打开。地址应使用 HTTP 或 HTTPS，请勿包含密码或令牌。执行 `service-dock url docs -` 可清除地址。

在服务行点「定时」，分别填写每日启动、停止时间，留空即取消对应操作。也可执行 `service-dock schedule web-preview 09:00 18:30`；只保留定时停止用 `service-dock schedule web-preview - 18:30`，全部取消用 `service-dock schedule web-preview - -`。按管理器本机时间执行，两个时间不能相同。设置随登记保存，关闭浏览器不影响执行；管理器退出期间错过的操作不会补跑。定时操作失败时，错误输出在管理器终端。

点「取消管理」并确认，或执行 `service-dock delete web-preview`。此操作只移除登记和定时设置，不执行启停命令，也不删除项目文件或日志。运行中的实例会继续运行，退出管理器也不会停止它；之后请使用项目自身的方式控制该实例。再次执行 `run` 会尝试启动新实例，不会接管旧进程。

- 启动命令必须在前台持续运行，停止命令必须只针对该实例。两者都按参数列表执行，不自动经 shell；可执行文件在登记时解析，脚本在登记的工作目录运行，环境来自管理器。不要在参数中放密钥。
- 项目停止命令优先。该命令失败、超过 8 秒或完成后 4 秒主进程仍在运行时，会报告失败且不重启；不会偷偷换成强杀。若未提供停止命令，Linux 向独立进程组发送 TERM，3 秒后必要时 KILL；Windows 关闭 Job Object 来终止受管树。退出整个管理器时会兜底清理。
- Linux 数据位于 `${XDG_CONFIG_HOME:-~/.config}/service-dock`，Windows 为 `%AppData%\service-dock`。每个服务一份 JSON、一个本次启动的日志。相同定义可重复登记，不同定义不覆盖。关闭管理器后可编辑或移除定义。重启后保留目录、不自动重启服务。不要在 Linux 强杀管理器，异常退出后先核查遗留进程再启动服务。
- 可设置 `SERVICE_DOCK_HOME`（私有本地目录，支持硬链接的文件系统）、`SERVICE_DOCK_PORT`（默认 9764），管理器和 CLI 要一致。面板没有登录验证，仅在可信网络使用，不要暴露到公网。网页没有命令编辑入口，跨来源操作会被拒绝。

## 从 Python 版升级

不自动导入、停止或删除旧 systemd 服务。先记录旧 unit 的目录和命令，再停止对应 unit：`systemctl --user stop service-dock-NAME.service`；退出旧 Python 面板后启动新版并重新登记。若旧 skill 是符号链接，先确认链接目的地，再移除该链接后安装独立副本。

## 开发与打包

Go 1.23+：`go test -race ./...`；`go build -o service-dock-bin .`。`sh release.sh` 在 Linux/macOS 构建机生成 Linux/Windows 的 amd64 和 arm64 ZIP 及 SHA-256 清单（需 Go、zip、sha256sum）。Windows 使用 `golang.org/x/sys/windows` 管理 Job Object。Linux 不链接 libc。无前端构建步骤。

界面使用 Pico CSS 2.1.1 的弹窗内容与表单组件、Lucide 0.468.0 图标、Animate.css 4.1.1 的用户触发动效，支持减少动态效果。第三方原始许可证在 `service-dock/web/vendor/`；发布包也包含许可证。
