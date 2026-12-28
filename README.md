# mini_web 文件服务器

轻量级跨平台 Web 文件服务器，使用纯 Go 标准库编写（**零第三方依赖**），前端页面与程序图标均通过 `go:embed` 内嵌，编译后仅需单个可执行文件即可运行。

- **Windows 10/11（`x86_64` / `aarch64`）**：原生独立桌面窗口 + 系统托盘运行（无 cmd 命令行黑框），支持界面内热切换数据目录、设置自定义主页、开机自动启动与实时运行日志。
- **Linux（`x86_64` / `aarch64`）**：无桌面依赖，开箱即用的高性能轻量文件与断点续传服务。

---

## 核心特性

### 1. Windows 独立桌面主界面与系统托盘
- **无 cmd 黑框运行**：默认采用 `-ldflags="-s -w -H=windowsgui"` 编译，内嵌 `appicon.ico` 与 Windows 11 Common Controls v6 / `PerMonitorV2` 高 DPI 清单，高分屏下字体与控件清晰锐利。
- **独立主界面**：双击 `mini_web.exe` 直接打开主界面，集中展示服务运行状态、本机与局域网访问地址、数据目录、主页配置、启动选项及实时运行日志。
- **关闭最小化到托盘 & 单实例唤起**：点击主界面右上角关闭按钮（`×`）自动隐藏到系统托盘，服务继续在后台运行；重复双击 exe 会直接唤起已有主界面窗口，避免端口冲突。
- **系统托盘菜单**：
  - 左键单击 / 双击托盘图标：快速显示主界面
  - 右键菜单：显示主界面、打开主页、设置主页、恢复默认主页、设置数据目录、打开数据目录、复制访问地址、开机自动启动（勾选同步）、退出服务器

### 2. 热切换数据目录、自定义主页与配置持久化
- **动态切换数据目录**：通过 Windows 原生现代文件夹选择器（`IFileOpenDialog`）实时切换共享目录，立即生效，无需重启服务。
- **自定义主页功能**：
  - 默认 `/` 显示内置文件管理与断点续传界面。
  - 可在主界面或托盘菜单中选择任意本地 `.html` / `.htm` 文件（或通过 `-homepage` 指定 URL）作为 `/` 主页；自定义 HTML 同目录下的 CSS / JS / 图片等静态资源会自动提供访问。
  - 随时支持一键**恢复默认主页**；即使启用了自定义主页，依然可以通过 **`/files`** 访问内置文件管理页面。
- **配置持久化（`config.json`）**：在界面或托盘修改的数据目录、自定义主页及“启动时最小化到托盘”设置会自动保存到程序同目录的 `config.json`，下次启动或开机自启自动生效。

### 3. 开机自动启动（Windows）
- 主界面复选框与托盘右键菜单双向同步，写入当前用户注册表 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`（无需管理员权限）。
- 开机自启动会自动附加 `-minimized` 参数，随系统静默启动并驻留托盘，不打扰桌面。

### 4. 文件管理与断点续传
- **完整显示超长文件名**：文件列表不截断、不省略，自动换行展示完整文件名（内置 Windows 255 UTF-16 字符单级名与系统保留设备名校验）。
- **原生文件创建时间**：Windows 下通过 `syscall.Win32FileAttributeData.CreationTime` 读取真实的 NTFS/exFAT 文件创建时间（悬停显示修改时间）。
- **自适应文件大小**：按 1024 进制自动格式化 `B / KB / MB / GB / TB / PB`（悬停查看精确字节数）。
- **断点续传下载**：基于 `http.ServeContent`，原生支持 `Accept-Ranges: bytes`、`Range`、`If-Range`（强 `ETag` 校验）、`206 Partial Content`、`416`、`HEAD` 及 RFC 5987 中文/长文件名下载头，兼容主流浏览器、IDM、aria2 与 `curl -C -`。
- **分片断点续传上传**：默认 `8 MB` 分片，纯 JS SHA-256 局部内容指纹（局域网纯 `http://` 下无需 HTTPS 即可使用），支持实时进度/速率/ETA、暂停/继续、网络波动指数退避重试、刷新页面或重启服务端后继续续传、多文件排队、拖拽上传与同名冲突处理（默认自动重命名，可选覆盖）。

### 5. 内置 FTP 与 TFTP 文件服务（纯标准库实现）
- **共享同一数据目录**：FTP 与 TFTP 与 HTTP 共享当前数据目录，并在主界面/托盘切换数据目录时实时热生效，同时复用防路径穿越、符号链接越界拦截与隐藏 `uploads_tmp` 机制。
- **FTP 服务端（默认 TCP `:21`）**：支持 UTF-8 文件名、被动模式（`PASV`/`EPSV`，支持自定义被动端口范围与 NAT 公网 IP 宣告）、主动模式（`PORT`/`EPRT`）、`MLSD`/`MLST`/`LIST`/`NLST`、`REST` 断点续传下载与上传、可选账号密码认证（`-ftp-auth`）或匿名登录、`-read-only` 只读与 `-allow-delete` 删除权限控制。
- **TFTP 服务端（默认 UDP `:69`）**：支持 RFC 1350 `RRQ`/`WRQ`、`octet`/`netascii` 模式、RFC 2347/2348/2349 选项协商（`blksize`、`tsize`、`timeout`）、大文件块号回绕与原子落盘写入，兼容 Windows/Linux `tftp`、`curl`、PXE 启动以及路由器/交换机固件传输。
- **桌面界面一键启停**：可在 Windows 主界面或系统托盘右键菜单随时勾选启停 FTP / TFTP、修改端口并一键复制访问地址，开关与端口自动持久化至 `config.json`。

---

## 默认运行配置

配置优先级：**命令行显式传参 > 同目录 `config.json` > 内置默认值**。

首次启动时，若未指定目录则按**可执行文件所在目录**自动创建：

| 项目 | 默认值 | 说明 |
| --- | --- | --- |
| 数据目录 | `<软件目录>/www` | 共享文件根目录，可在界面或托盘中随时热切换 |
| 断点临时目录 | `<软件目录>/uploads_tmp` | 存放未完成上传的分片，与 `www` 同盘时合并为瞬时原子移动；网页列表自动隐藏 |
| 监听地址 | `:8080` | 监听所有网卡 IPv4/IPv6 的 `8080` 端口 |
| 主页 | 默认内置文件管理页面 | 可在界面/托盘自定义 HTML 文件，内置文件管理始终保留于 `/files` |
| 上传分片大小 | `8 MB` | 可通过 `-chunk-mb` 在 `1`–`64` 之间调整 |
| 日志文件 | `<软件目录>/server.log` | 同时输出到主界面实时日志框（命令行模式下也输出到 stderr） |
| 配置文件 | `<软件目录>/config.json` | 界面修改数据目录、主页、最小化启动选项后自动保存 |

---

## 目录结构

```text
mini_web/
├── go.mod                  # 模块定义（Go 1.21+，零第三方依赖）
├── main.go                 # 启动入口、配置合并、实时日志分发、HTTP 服务与优雅退出
├── config.go               # config.json 持久化读写（原子替换）
├── handlers.go             # 文件列表、断点下载、自定义主页与静态资源路由、目录创建/删除、Basic 认证
├── upload.go               # 分片断点续传管理、线程安全目录引用与过期临时文件清理
├── ftp.go                  # 纯标准库 FTP 服务端（PASV/EPSV/PORT/MLSD/REST/UTF-8）
├── tftp.go                 # 纯标准库 TFTP 服务端（RFC 1350 + blksize/tsize/timeout 选项协商）
├── ftp_tftp_test.go        # FTP / TFTP 协议与安全集成测试
├── pathutil.go             # 防路径穿越/符号链接越界、Windows 文件名校验、RFC 5987 编码
├── tray_windows.go         # Windows 独立 GUI 主窗口、高 DPI 适配、系统托盘菜单、原生目录/文件选择器
├── tray_other.go           # 非 Windows 平台占位实现（保证 Linux 跨平台编译）
├── autostart_windows.go    # Windows 注册表开机自动启动管理
├── filetime_windows.go     # Windows 原生文件创建时间读取
├── filetime_other.go       # 非 Windows 平台文件时间回退实现
├── gen_syso.go             # 纯 Go 生成 Windows amd64 / arm64 图标与 Win11 控件清单资源 (.syso)
├── appicon.ico             # 程序与托盘图标
├── web/
│   └── index.html          # 内嵌零外部 CDN 依赖的 Web 文件管理前端
├── build.bat               # Windows 一键编译四平台（Win/Linux × x86_64/aarch64）脚本
├── start.bat               # Windows 快捷启动脚本
├── LICENSE                 # MIT 开源协议
└── dist/                   # build.bat 生成的四平台可执行文件输出目录
```

---

## 编译指南（支持四平台交叉编译）

环境要求：Go 1.21 或更高版本（无需安装 MinGW / gcc / windres）。

### 方式一：Windows 一键编译四平台
直接双击运行 `build.bat`，将在 `dist\` 目录下自动生成全部四个平台的静态二进制文件（并同步生成根目录 `mini_web.exe`）：

- `dist\mini_web_windows_amd64.exe`（Windows x86_64，同时复制为 `mini_web.exe`）
- `dist\mini_web_windows_arm64.exe`（Windows aarch64 / ARM64）
- `dist\mini_web_linux_amd64`（Linux x86_64）
- `dist\mini_web_linux_arm64`（Linux aarch64 / ARM64）

### 方式二：手动交叉编译

```powershell
# 1. 生成 Windows 图标与 Win11 清单资源（amd64 & arm64）
$env:CGO_ENABLED="0"
go run gen_syso.go appicon.ico rsrc_windows_amd64.syso amd64
go run gen_syso.go appicon.ico rsrc_windows_arm64.syso arm64

# 2. Windows x86_64（独立窗口无黑框）
$env:GOOS="windows"; $env:GOARCH="amd64"
go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist\mini_web_windows_amd64.exe .

# 3. Windows aarch64（独立窗口无黑框）
$env:GOOS="windows"; $env:GOARCH="arm64"
go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist\mini_web_windows_arm64.exe .

# 4. Linux x86_64
$env:GOOS="linux"; $env:GOARCH="amd64"
go build -trimpath -ldflags="-s -w" -o dist\mini_web_linux_amd64 .

# 5. Linux aarch64
$env:GOOS="linux"; $env:GOARCH="arm64"
go build -trimpath -ldflags="-s -w" -o dist\mini_web_linux_arm64 .
```

---

## 启动参数

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `-dir` | `config.json` 或 `<软件目录>/www` | 共享数据根目录路径（默认不存在时自动创建） |
| `-homepage` | `config.json` 或空 | 自定义主页本地 HTML 文件路径或 `http(s)://` URL（留空使用内置文件管理主页） |
| `-temp-dir` | `<软件目录>/uploads_tmp` | 断点续传临时目录（不存在时自动创建） |
| `-addr` | `config.json` 或 `:8080` | HTTP 监听地址（`:8080` 监听所有网卡；仅 IPv4 用 `0.0.0.0:8080`；仅本机用 `127.0.0.1:8080`） |
| `-chunk-mb` | `8` | 上传分片大小（MB，范围 `1`–`64`） |
| `-upload-ttl` | `168h` | 未完成上传临时文件保留时长（`0` 表示不自动清理） |
| `-read-only` | `false` | 只读模式（禁用上传、新建文件夹与删除） |
| `-allow-delete` | `false` | 允许通过网页/FTP 删除文件或空文件夹 |
| `-auth` | 空 | 启用 HTTP Basic 认证，格式 `用户名:密码` |
| `-ftp` | `config.json` 或 `false` | 启用 FTP 文件服务（共享当前数据目录） |
| `-ftp-addr` | `config.json` 或 `:21` | FTP 监听地址（如 `:21` 或 `:2121`） |
| `-ftp-auth` | `config.json` 或空 | 可选 FTP 登录认证，格式 `用户名:密码`（留空允许匿名登录） |
| `-ftp-pasv-ports` | 空 | 可选 FTP 被动模式端口范围（如 `50000-50100`，留空自动分配） |
| `-ftp-public-ip` | 空 | 可选 FTP 被动模式对外宣告 IPv4 地址（NAT/端口映射场景使用） |
| `-tftp` | `config.json` 或 `false` | 启用 TFTP UDP 文件服务（共享当前数据目录） |
| `-tftp-addr` | `config.json` 或 `:69` | TFTP UDP 监听地址（如 `:69` 或 `:6969`） |
| `-minimized` | `config.json` 或 `false` | 启动时隐藏主界面，直接最小化到系统托盘（仅 Windows） |
| `-no-tray` | `false` | 禁用桌面主界面与系统托盘（纯命令行模式运行） |
| `-autostart` | 空 | 命令行管理 Windows 开机自启动：`on` 开启 / `off` 关闭 / `status` 查看状态 |
| `-log-file` | `<软件目录>/server.log` | 指定日志文件路径 |

### 命令行使用示例

```powershell
# Windows：指定端口与 Basic 认证启动
.\mini_web.exe -addr ":9000" -auth "admin:123456"

# Windows：同时开启 HTTP + FTP（带认证）+ TFTP
.\mini_web.exe -ftp -ftp-addr ":21" -ftp-auth "admin:123456" -tftp -tftp-addr ":69"

# Windows：指定自定义主页并静默启动到托盘
.\mini_web.exe -homepage "F:\httpd\www\home.html" -minimized

# Windows：命令行开关开机自启动
.\mini_web.exe -autostart on
.\mini_web.exe -autostart status
.\mini_web.exe -autostart off
```

```bash
# Linux (x86_64 / aarch64)：赋权并运行（非 root 可使用高位端口开启 FTP/TFTP）
chmod +x mini_web_linux_arm64
./mini_web_linux_arm64 -dir /srv/share -addr :8080 -ftp -ftp-addr :2121 -tftp -tftp-addr :6969 -allow-delete
```

---

## 局域网访问与防火墙

在 Windows 上如需允许局域网内其他设备访问，可在管理员 PowerShell 中放行对应 TCP 端口（以 `8080` 为例）：

```powershell
New-NetFirewallRule -DisplayName "mini_web-8080" -Direction Inbound -Protocol TCP -LocalPort 8080 -Action Allow -Profile Private
```

在 Linux（firewalld）上放行端口：

```bash
sudo firewall-cmd --permanent --add-port=8080/tcp
sudo firewall-cmd --reload
```

---

## 验证断点续传

- **下载断点续传**：在网页中点击文件旁的“复制链接”，使用 `curl` 测试：
  ```bash
  curl -C - -O -J "http://<服务器IP>:8080/api/download?path=<相对路径>"
  ```
  下载中途按 `Ctrl+C` 中断后重新执行同一命令，服务端会返回 `HTTP/1.1 206 Partial Content` 并从断点处继续下载。
- **上传断点续传**：在网页选择大文件上传，中途点击“暂停”或刷新页面后，重新选择同一文件即可自动识别已上传分片并继续传输。

---

## 注意事项

- **Windows 长路径支持**：若共享目录下存在总长度超过 260 字符的路径，建议在管理员 PowerShell 中启用系统长路径：
  ```powershell
  Set-ItemProperty -Path "HKLM:\SYSTEM\CurrentControlSet\Control\FileSystem" -Name "LongPathsEnabled" -Value 1
  ```
- **跨盘合并**：当数据目录切换至与 `uploads_tmp` 不同的磁盘分区时，上传合并会自动回退为安全复制后清理临时文件；若需大文件秒级原子合并，可通过 `-temp-dir` 将临时目录指定在数据目录同盘符下。
- **公网安全**：本程序未内置 TLS 加密；如需暴露到公网，建议前置 Nginx / Caddy 启用 HTTPS 并配合 `-auth` 参数使用。

---

## 开源协议

本项目基于 [MIT License](LICENSE) 开源，版权归 `Mr.Zhang` 所有。
