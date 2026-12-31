# mini_web 文件服务器

轻量级跨平台 **HTTP / FTP / TFTP** 一体化文件服务器，完全基于 Go 标准库编写（**零第三方依赖**），前端页面与程序图标均通过 `go:embed` 内嵌，编译后仅需单个可执行文件即可独立运行。

- **Windows 10/11（`x86_64` / `aarch64`）**：原生 Win32 独立桌面窗口 + 系统托盘运行（无 cmd 命令行黑框），内置高 DPI 与 Win11 现代控件清单，支持界面内热切换共享目录、设置自定义主页、一键启停 FTP / TFTP 服务、开机自启动与实时运行日志。
- **Linux（`x86_64` / `aarch64`）**：无桌面环境依赖，开箱即用的轻量级 HTTP / FTP / TFTP 文件传输与断点续传服务。

---

## 核心特性

### 1. Windows 独立桌面主界面与系统托盘
- **无 cmd 黑框 & 多分辨率图标**：采用 `-ldflags="-s -w -H=windowsgui"` 编译，通过 `gen_syso.go` 内嵌多分辨率 `appicon.ico`（`16×16` 至 `256×256` 共 7 档，作为 `.exe` 外壳、窗口标题栏、任务栏、系统托盘及网页 `/favicon.ico` 图标）与 `Common Controls v6` / `PerMonitorV2` 高 DPI 清单。
- **独立管理主界面**：双击 `mini_web.exe` 直接打开主界面，集中展示服务运行状态、本机与局域网 HTTP 访问地址、数据目录、自定义主页、FTP / TFTP 开关与端口、启动与托盘选项以及实时运行日志。
- **单实例唤起 & 关闭最小化到托盘**：点击右上角关闭按钮（`×`）自动隐藏到系统托盘并在后台持续运行；重复启动程序会自动唤起已有主界面窗口，避免端口冲突。
- **系统托盘菜单**：
  - 左键单击 / 双击托盘图标：恢复/前置主界面
  - 右键菜单：显示主界面、打开主页、设置主页、恢复默认主页、设置数据目录、打开数据目录、复制访问地址、启用 FTP 服务、启用 TFTP 服务、开机自动启动、退出服务器
- **开机自动启动**：主界面复选框与托盘菜单双向同步，写入当前用户注册表 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`（项名 `WinWebFileServer`，无需管理员权限），自动附带 `-minimized` 参数随系统静默驻留托盘。

### 2. 共享目录热切换、自定义主页与配置持久化
- **多协议共享目录热切换**：在主界面或托盘通过 Windows 原生现代文件夹选择器（`IFileOpenDialog`）切换数据目录后，HTTP、FTP、TFTP 立即生效，无需重启服务。
- **自定义主页与静态资源托管**：
  - 默认 `/` 提供内置 Web 文件管理与断点续传页面，`/favicon.ico` 自动提供内嵌程序图标。
  - 可指定任意本地 `.html` / `.htm` 文件或 `http(s)://` URL 作为 `/` 主页；本地 HTML 同目录下的 CSS / JS / 图片及自定义 `favicon.ico` 会自动提供访问。
  - 启用自定义主页后仍可通过 **`/files`** 访问内置文件管理界面，且可随时一键恢复默认主页。
- **原子配置持久化（`config.json`）**：数据目录、主页设置、最小化启动、FTP/TFTP 开关与端口修改后自动原子写入同目录 `config.json`。

### 3. HTTP 文件管理与断点续传
- **零外部依赖前端**：内置单文件网页（`web/index.html`），不依赖任何外部 CDN，局域网离线环境即开即用。
- **完整展示文件信息**：超长文件名自动换行不截断；Windows 下通过 `syscall.Win32FileAttributeData.CreationTime` 读取真实 NTFS/exFAT 创建时间；文件大小按 1024 进制自适应格式化（`B`–`PB`）。
- **断点续传下载**：基于 `http.ServeContent`，原生支持 `Accept-Ranges: bytes`、`Range`、`If-Range`（强 `ETag` 校验）、`206 Partial Content`、`416`、`HEAD` 及 RFC 5987 中文/长文件名下载头，兼容浏览器、IDM、aria2、`curl -C -`。
- **分片断点续传上传**：默认 `8 MB` 分片（可配置 `1`–`64 MB`），客户端纯 JS 计算局部 SHA-256 指纹（局域网纯 `http://` 下无需 HTTPS 即可运行），支持进度/速率/ETA 显示、暂停/继续、刷新或重启后继续续传、多文件排队、拖拽上传、同名冲突处理（默认自动重命名，可选覆盖）及过期临时分片自动清理。

### 4. 内置 FTP 服务端（纯标准库）
- **标准协议与客户端兼容**：支持 RFC 959 / 2389 / 2428 / 3659，兼容 Windows 资源管理器、FileZilla、WinSCP、`curl`、`lftp` 与网络设备。
- **完整功能集**：
  - UTF-8 中文文件名（`OPTS UTF8 ON` / `FEAT`）
  - 被动模式 `PASV` / `EPSV`（支持 `-ftp-pasv-ports` 固定端口范围与 `-ftp-public-ip` NAT 外网 IP 宣告）
  - 主动模式 `PORT` / `EPRT`（内置对端 IP 校验，防止 FTP 反弹攻击）
  - 目录与元信息：`LIST`（兼容 `-a` / `-la` 参数）、`NLST`、`MLSD`、`MLST`、`SIZE`、`MDTM`、`PWD`/`CWD`/`CDUP`
  - 文件操作与断点续传：`RETR`、`STOR`、`APPE`、`REST` 断点续传下载/上传、`MKD`、`RNFR`/`RNTO`、`DELE`、`RMD`
- **认证与权限**：留空 `-ftp-auth` 允许匿名登录，配置 `用户名:密码` 时采用恒定时间比对认证；统一遵守 `-read-only` 只读与 `-allow-delete` 删除开关。

### 5. 内置 TFTP 服务端（纯标准库）
- **协议与选项协商**：实现 RFC 1350 `RRQ`（下载）/ `WRQ`（上传）、独立临时 UDP 端口（TID）、`octet` 与 `netascii` 模式、超时重传及重复 ACK 防护；支持 RFC 2347 / 2348 / 2349 选项协商（`blksize` `8`–`65464`、`tsize`、`timeout` `1`–`255` 秒）。
- **大文件与安全落盘**：支持 16 位块号回绕传输大于 32 MB 的文件；上传先写入临时文件并 `Sync` 后原子重命名，失败自动清理残留；`-read-only` 模式下拒绝 `WRQ` 写入请求。
- **适用场景**：Windows/Linux `tftp`、`curl`、PXE/iPXE 网络引导以及路由器/交换机/嵌入式设备固件传输。

### 6. 安全与路径防护
- **严格目录沙箱**：HTTP、FTP、TFTP 统一经过 `resolveSafePath` 校验，拦截 `..` 路径穿越与指向共享根目录之外的符号链接/联接点。
- **临时目录隔离**：`uploads_tmp` 在 HTTP 列表、FTP `LIST`/`MLSD` 及 TFTP 路径解析中自动隐藏并禁止直接读写。
- **Windows 命名校验**：创建文件夹与上传/重命名时统一校验非法字符、结尾空格/句点、系统保留设备名（`CON`、`NUL`、`COM1` 等）以及 255 个 UTF-16 字符单级名限制。

---

## 默认运行配置与 `config.json`

配置优先级：**命令行显式传参 > 同目录 `config.json` > 内置默认值**。

首次启动若未指定目录，将按**可执行文件所在目录**自动创建默认目录：

| 项目 | 默认值 | 说明 |
| --- | --- | --- |
| 数据目录 | `<软件目录>/www` | HTTP / FTP / TFTP 共享根目录，支持运行中热切换 |
| 断点临时目录 | `<软件目录>/uploads_tmp` | 存放未完成上传的分片（`*.json` / `*.part`），与 `www` 同盘时合并为瞬时原子移动 |
| HTTP 监听地址 | `:8080` | 监听所有网卡 IPv4/IPv6 的 `8080` 端口 |
| FTP 监听地址 | `:21`（默认关闭） | 可通过主界面/托盘勾选或 `-ftp` 开启，支持匿名或 `-ftp-auth` 认证 |
| TFTP 监听地址 | `:69`（默认关闭） | UDP 协议，可通过主界面/托盘勾选或 `-tftp` 开启 |
| 主页 | 默认内置文件管理页面 | 可指定本地 HTML 文件或 URL，内置管理页始终保留于 `/files` |
| 上传分片大小 | `8 MB` | 可通过 `-chunk-mb` 在 `1`–`64` 之间调整 |
| 日志文件 | `<软件目录>/server.log` | 同时输出到主界面实时日志框（命令行模式下亦输出到 `stderr`） |
| 配置文件 | `<软件目录>/config.json` | 持久化界面与服务配置 |

`config.json` 示例：

```json
{
  "data_dir": "D:\\Share\\www",
  "homepage": "",
  "listen_addr": ":8080",
  "start_minimized": false,
  "ftp_enabled": true,
  "ftp_addr": ":21",
  "ftp_auth": "",
  "tftp_enabled": true,
  "tftp_addr": ":69"
}
```

---

## 启动参数

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `-dir` | `config.json` 或 `<软件目录>/www` | 共享数据根目录路径（默认路径不存在时自动创建） |
| `-addr` | `config.json` 或 `:8080` | HTTP 监听地址（`:8080` 监听所有网卡；`0.0.0.0:8080` 仅 IPv4；`127.0.0.1:8080` 仅本机） |
| `-homepage` | `config.json` 或空 | 自定义主页本地 HTML 文件路径或 `http(s)://` URL（留空使用内置文件管理页面） |
| `-temp-dir` | `<软件目录>/uploads_tmp` | 断点续传临时目录（不可与数据目录相同或包含数据目录） |
| `-chunk-mb` | `8` | 默认上传分片大小（MB，范围 `1`–`64`） |
| `-upload-ttl` | `168h` | 未完成上传临时文件保留时长（如 `168h`=7 天，`0` 表示不自动清理） |
| `-read-only` | `false` | 只读模式（HTTP / FTP / TFTP 均禁止上传、新建、重命名与删除） |
| `-allow-delete` | `false` | 允许通过网页和 FTP 删除文件或空文件夹 |
| `-auth` | 空 | 启用 HTTP Basic 认证，格式 `用户名:密码` |
| `-ftp` | `config.json` 或 `false` | 启用 FTP 文件服务（共享当前数据目录） |
| `-ftp-addr` | `config.json` 或 `:21` | FTP TCP 监听地址（如 `:21` 或 `:2121`） |
| `-ftp-auth` | `config.json` 或空 | 可选 FTP 登录认证，格式 `用户名:密码`（留空允许匿名登录） |
| `-ftp-pasv-ports` | 空 | 可选 FTP 被动模式端口范围（如 `50000-50100`，留空自动分配） |
| `-ftp-public-ip` | 空 | 可选 FTP 被动模式对外宣告 IPv4 地址（NAT / 端口映射场景使用） |
| `-tftp` | `config.json` 或 `false` | 启用 TFTP UDP 文件服务（共享当前数据目录） |
| `-tftp-addr` | `config.json` 或 `:69` | TFTP UDP 监听地址（如 `:69` 或 `:6969`） |
| `-minimized` | `config.json` 或 `false` | 启动时隐藏主界面，直接最小化到系统托盘（仅 Windows） |
| `-no-tray` | `false` | 禁用桌面主界面与系统托盘（纯命令行模式运行） |
| `-autostart` | 空 | 命令行管理 Windows 开机自启动：`on` 开启 / `off` 关闭 / `status` 查看状态 |
| `-log-file` | `<软件目录>/server.log` | 指定日志文件路径 |

### 命令行使用示例

```powershell
# Windows：开启 HTTP Basic 认证
.\mini_web.exe -addr ":9000" -auth "admin:123456"

# Windows：同时开启 HTTP + FTP（带认证与固定被动端口段）+ TFTP
.\mini_web.exe -ftp -ftp-addr ":21" -ftp-auth "admin:123456" -ftp-pasv-ports "50000-50100" -tftp -tftp-addr ":69"

# Windows：指定自定义主页并静默启动到系统托盘
.\mini_web.exe -homepage "F:\httpd\www\home.html" -minimized

# Windows：管理开机自启动
.\mini_web.exe -autostart on
.\mini_web.exe -autostart status
.\mini_web.exe -autostart off
```

```bash
# Linux (x86_64 / aarch64)：非 root 用户建议使用高位端口启动 FTP / TFTP
chmod +x dist/mini_web_linux_amd64
./dist/mini_web_linux_amd64 -dir /srv/share -addr :8080 -ftp -ftp-addr :2121 -tftp -tftp-addr :6969 -allow-delete
```

---

## HTTP 接口概览

当配置了 `-auth` 时，以下所有路由均受 HTTP Basic 认证保护：

| 路径 | 方法 | 说明 |
| --- | --- | --- |
| `/` | `GET` | 自定义主页（或重定向 URL），未配置时返回内置文件管理页面 |
| `/files` | `GET` | 始终返回内置文件管理与断点续传界面 |
| `/favicon.ico` | `GET` | 返回内嵌 `appicon.ico`（自定义主页目录自带 `favicon.ico` 时优先使用） |
| `/api/list?dir=<相对路径>` | `GET` | 获取目录列表、面包屑导航、文件元信息与服务端模式配置 |
| `/api/download?path=<相对路径>` | `GET` / `HEAD` | 断点续传文件下载（支持 `Range`、`If-Range`、`ETag`） |
| `/api/mkdir` | `POST` | 在指定目录新建文件夹（JSON：`{"dir","name"}`） |
| `/api/delete?path=<相对路径>` | `DELETE` | 删除文件或空文件夹（需启用 `-allow-delete`） |
| `/api/upload/init` | `POST` | 初始化或恢复分片上传任务 |
| `/api/upload/status` | `GET` | 查询指定 `upload_id` 已上传分片状态 |
| `/api/upload/chunk` | `PUT` / `POST` | 上传单个文件分片 |
| `/api/upload/complete` | `POST` | 校验并合并完成上传（自动处理重命名或覆盖冲突） |
| `/api/upload/cancel` | `DELETE` / `POST` | 取消并清理未完成上传任务 |
| `/api/upload/pending` | `GET` | 查询当前未完成的断点上传任务列表 |

---

## 目录结构

```text
mini_web/
├── go.mod                   # Go 模块定义（Go 1.21+，零第三方依赖）
├── main.go                  # 程序入口、参数与配置合并、HTTP/FTP/TFTP 生命周期管理与优雅退出
├── config.go                # config.json 原子持久化读写
├── handlers.go              # HTTP 路由、目录列表、断点续传下载、自定义主页、/favicon.ico 与 Basic 认证
├── upload.go                # 分片断点续传管理、并发锁控制与过期临时文件清理
├── ftp.go                   # 纯标准库 FTP 服务端（PASV/EPSV/PORT/EPRT/MLSD/REST/UTF-8）
├── tftp.go                  # 纯标准库 TFTP 服务端（RFC 1350 + blksize/tsize/timeout 选项协商）
├── ftp_tftp_test.go         # FTP / TFTP 协议、权限、路径安全与目录热切换集成测试
├── pathutil.go              # 路径穿越/符号链接越界拦截、Windows 文件名校验、RFC 5987 编码与安全移动
├── tray_windows.go          # Windows 独立 GUI 主窗口、高 DPI 适配、FTP/TFTP 控制面板与系统托盘菜单
├── tray_other.go            # 非 Windows 平台桌面与托盘占位实现
├── autostart_windows.go     # Windows 注册表开机自动启动管理
├── filetime_windows.go      # Windows 原生文件创建时间读取
├── filetime_other.go        # 非 Windows 平台文件时间回退实现
├── gen_syso.go              # 纯 Go 生成 Windows amd64 / arm64 图标与 Win11 清单资源 (.syso)
├── appicon.ico              # 多分辨率程序与托盘图标（16×16 ~ 256×256）
├── rsrc_windows_amd64.syso  # 预生成的 Windows amd64 图标与清单资源文件
├── rsrc_windows_arm64.syso  # 预生成的 Windows arm64 图标与清单资源文件
├── web/
│   └── index.html           # 内嵌零外部依赖 Web 文件管理前端
├── build.bat                # Windows 一键编译四平台脚本（输出至本地 dist/）
├── start.bat                # Windows 快捷启动脚本
├── .gitignore               # 忽略本地编译产物 dist/ 及运行时文件
├── mini_web.exe             # 预编译 Windows x86_64 可执行文件
├── win-web-fileserver.exe   # 与 mini_web.exe 同步的兼容启动副本（供 start.bat 使用）
└── LICENSE                  # MIT 开源协议
```

> 正式发布的 Windows（`amd64` / `arm64`）与 Linux（`amd64` / `arm64`）压缩包均提供于仓库的 **GitHub Releases** 页面；本地运行 `build.bat` 会在 `dist/` 目录生成四平台二进制（已加入 `.gitignore`，不再纳入代码库跟踪）。

---

## 编译与测试

环境要求：**Go 1.21 或更高版本**（无需安装 MinGW / gcc / windres）。

### 1. 运行自动化测试

```bash
go test -v -race ./...
go vet ./...
GOOS=windows GOARCH=amd64 go vet ./...
```

### 2. Windows 一键编译四平台

双击运行 `build.bat`，自动重新生成 `.syso` 资源并编译全部 4 个平台二进制文件至 `dist\`（同时同步根目录 `mini_web.exe`）：

- `dist\mini_web_windows_amd64.exe`（Windows x86_64）
- `dist\mini_web_windows_arm64.exe`（Windows aarch64 / ARM64）
- `dist\mini_web_linux_amd64`（Linux x86_64）
- `dist\mini_web_linux_arm64`（Linux aarch64 / ARM64）

### 3. 手动交叉编译（Windows PowerShell / Linux Bash）

```powershell
# 1. 生成 Windows 图标与 Win11 清单资源（amd64 & arm64）
$env:CGO_ENABLED="0"
go run gen_syso.go appicon.ico rsrc_windows_amd64.syso amd64
go run gen_syso.go appicon.ico rsrc_windows_arm64.syso arm64

# 2. Windows x86_64（无黑框 GUI）
$env:GOOS="windows"; $env:GOARCH="amd64"
go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist\mini_web_windows_amd64.exe .

# 3. Windows aarch64（无黑框 GUI）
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

## 局域网防火墙与联调验证

### 防火墙放行示例

Windows（管理员 PowerShell）：

```powershell
# HTTP (TCP 8080)
New-NetFirewallRule -DisplayName "mini_web-HTTP" -Direction Inbound -Protocol TCP -LocalPort 8080 -Action Allow -Profile Private
# FTP 控制端口 + 被动端口段（如指定 -ftp-pasv-ports 50000-50100）
New-NetFirewallRule -DisplayName "mini_web-FTP"  -Direction Inbound -Protocol TCP -LocalPort 21,50000-50100 -Action Allow -Profile Private
# TFTP (UDP 69)
New-NetFirewallRule -DisplayName "mini_web-TFTP" -Direction Inbound -Protocol UDP -LocalPort 69 -Action Allow -Profile Private
```

Linux（firewalld）：

```bash
sudo firewall-cmd --permanent --add-port=8080/tcp
sudo firewall-cmd --permanent --add-port=21/tcp --add-port=50000-50100/tcp
sudo firewall-cmd --permanent --add-port=69/udp
sudo firewall-cmd --reload
```

### 传输验证示例

```bash
# HTTP 断点续传下载（中断后重跑自动返回 206 Partial Content）
curl -C - -O -J "http://<服务器IP>:8080/api/download?path=<相对路径>"

# FTP 上传、列目录与下载（匿名可省略 -u）
curl -u "admin:123456" -T local.bin "ftp://<服务器IP>:21/local.bin"
curl -u "admin:123456" "ftp://<服务器IP>:21/"
curl -u "admin:123456" -O "ftp://<服务器IP>:21/local.bin"

# TFTP 上传与下载
curl -T firmware.bin "tftp://<服务器IP>:69/firmware.bin"
curl -O "tftp://<服务器IP>:69/firmware.bin"
```

---

## 注意事项

- **Windows 长路径支持**：若共享目录下存在总长度超过 260 字符的路径，建议在管理员 PowerShell 中启用系统长路径：
  ```powershell
  Set-ItemProperty -Path "HKLM:\SYSTEM\CurrentControlSet\Control\FileSystem" -Name "LongPathsEnabled" -Value 1
  ```
- **跨盘合并**：当数据目录与 `uploads_tmp` 位于不同磁盘分区时，上传合并会自动回退为安全复制后清理临时文件；若需大文件瞬时原子合并，可通过 `-temp-dir` 将临时目录设置在数据目录同盘符下。
- **Windows 图标缓存**：替换新版 `mini_web.exe` 后若资源管理器短暂显示旧图标，可执行 `ie4uinit.exe -show` 或重启资源管理器刷新缓存。
- **公网安全**：本程序面向局域网轻量化场景，未内置 TLS / FTPS 加密；TFTP 协议本身无认证机制，请勿直接暴露至不可信公网。如需公网提供 HTTP 服务，建议前置 Nginx / Caddy 启用 HTTPS 并配合 `-auth` 使用。

---

## 开源协议

本项目基于 [MIT License](LICENSE) 开源，版权归 `Mr.Zhang` 所有。
