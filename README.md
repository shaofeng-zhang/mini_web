# Windows 11 Go Web 文件服务器

纯 Go 标准库编写（**零外部依赖**），前端页面通过 `go:embed` 内嵌，编译后仅生成一个独立的 `win-web-fileserver.exe`。

## 默认运行配置

直接双击 `win-web-fileserver.exe` 或 `start.bat` 即可启动，默认目录按**可执行文件所在目录**解析（若使用 `go run .` 调试则自动回退为当前工作目录），缺失时自动创建：

- **数据目录**：`<软件目录>\www`
- **断点临时目录**：`<软件目录>\uploads_tmp`（与 `www` 同盘同级，完成上传后直接原子移动合并；网页列表天然不包含临时目录）
- **监听地址**：`:8080`（监听所有网卡 IPv4/IPv6 的 `8080` 端口）
- **上传分片大小**：`8 MB`（可通过 `-chunk-mb` 在 `1`–`64` 间调整）

## 核心功能

- **完整显示超长文件名**：文件列表取消单行截断与省略号，长文件名自动换行完整展示（同时对 Windows 255 UTF-16 字符单级名与系统保留设备名做校验）。
- **Windows 原生创建时间**：通过 `syscall.Win32FileAttributeData.CreationTime` 读取真实的 NTFS/exFAT 文件创建时间（悬停可查看修改时间）。
- **自适应文件大小**：按 1024 进制自动显示 `B / KB / MB / GB / TB / PB`（悬停可查看精确字节数）。
- **断点续传下载**：基于 Go 标准库 `http.ServeContent`，原生支持 `Accept-Ranges: bytes`、`Range`、`If-Range`（强 `ETag` 防文件变更串数据）、`206 Partial Content`、`416`、`HEAD`，兼容 Edge/Chrome/IDM/aria2/`curl -C -`。下载响应头使用 RFC 5987 `filename*=UTF-8''...` 保留完整中文/长文件名。
- **断点续传上传**：前端分片上传（默认 `8 MB`），使用纯 JS SHA-256 局部内容指纹（局域网纯 `http://` 下无需 HTTPS 也可使用），支持：
  - 实时 byte 级进度条、速度与剩余时间估算
  - 随时**暂停 / 继续**
  - 网络波动自动指数退避重试
  - 刷新页面、关闭浏览器或重启服务端后，重新选择/拖入同一文件即可从已确认断点续传
  - 临时文件存放在 `<软件目录>\uploads_tmp`（与 `www` 同盘可瞬时原子 `Rename` 合并，过期自动清理）
  - 支持多文件排队、拖拽上传、同名冲突处理（默认自动重命名，可选覆盖）

## 目录结构

```text
win-web-fileserver/
├── go.mod                 # 模块定义（Go 1.21+，零第三方依赖）
├── main.go                # 启动入口、默认路径解析、局域网 IP 打印、优雅退出
├── filetime_windows.go    # Windows 创建时间读取
├── filetime_other.go      # 非 Windows 编译兜底
├── pathutil.go            # 防路径穿越/符号链接越界、Windows 文件名校验、RFC5987 编码
├── handlers.go            # 文件列表、断点下载、新建文件夹、删除（默认关闭）、Basic 认证
├── upload.go              # 断点续传分片管理与后台过期清理
├── web/
│   └── index.html         # 内嵌无外部 CDN 依赖的 Web 页面
├── build.bat              # Windows 11 一键编译脚本
├── start.bat              # Windows 11 一键启动脚本（支持把文件夹拖到脚本上覆盖共享目录）
├── www/                   # 首次运行自动创建的默认数据目录
└── uploads_tmp/           # 首次运行自动创建的默认断点临时目录
```

## 编译与运行（Windows 11）

1. 将解压后的目录放到任意本地路径，确保已安装 Go 1.21+（`go version`）。
2. 双击 `build.bat` 编译生成单文件 `win-web-fileserver.exe`。
   也可以在 PowerShell / 终端手动执行：
   ```powershell
   go build -trimpath -ldflags="-s -w" -o win-web-fileserver.exe .
   ```
   若从 Linux 交叉编译：
   ```bash
   CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o win-web-fileserver.exe .
   ```
3. 直接双击 `win-web-fileserver.exe` 或 `start.bat` 启动（自动创建并使用 `www` 与 `uploads_tmp`，监听 `:8080`，分片 `8 MB`）。
   如需临时指定其他目录或认证，可在 PowerShell 传参（也可以把目标文件夹拖到 `start.bat` 图标上）：
   ```powershell
   .\win-web-fileserver.exe -dir "D:\SharedFiles" -auth "admin:123456"
   ```

## 常用启动参数

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `-dir` | `<软件目录>\www` | 共享数据根目录路径（默认不存在时自动创建） |
| `-temp-dir` | `<软件目录>\uploads_tmp` | 断点临时目录（默认不存在时自动创建） |
| `-addr` | `:8080` | 监听地址（默认监听所有网卡 IP 的 8080 端口；仅 IPv4 可填 `0.0.0.0:8080`，仅本机可填 `127.0.0.1:8080`） |
| `-chunk-mb` | `8` | 上传分片大小（MB，范围 `1`–`64`） |
| `-upload-ttl` | `168h` | 未完成上传临时文件自动清理周期（`0` 关闭） |
| `-read-only` | `false` | 只读模式（关闭上传/建目录/删除） |
| `-allow-delete` | `false` | 开启网页端删除文件/空文件夹按钮 |
| `-auth` | 空 | 可选 HTTP Basic 认证，格式 `用户名:密码` |
| `-no-tray` | `false` | 禁用系统托盘图标（纯命令行模式运行） |
| `-autostart` | 空 | 管理开机自启动：`on` 开启 / `off` 关闭 / `status` 查看状态 |
| `-log-file` | 无黑框时 `<软件目录>\server.log` | 指定日志文件路径 |

## 系统托盘、无黑框运行与开机自启动

- **无黑框后台运行**：`build.bat` 默认使用 `-ldflags="-s -w -H=windowsgui"` 编译，双击 `win-web-fileserver.exe` 或 `start.bat` 即可无黑框在后台运行，日志自动写入同目录 `server.log`。
- **系统托盘图标**：使用 `appicon.ico`（同时通过 `gen_syso.go` 打包为 `.exe` 可执行文件图标资源）。双击托盘图标可直接打开网页界面；右键菜单支持：
  - 打开网页管理界面
  - 打开共享目录
  - 复制本机访问地址
  - **开机自启动**（勾选开关，写入当前用户注册表 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`，无需管理员权限）
  - 退出服务器（优雅关闭 HTTP 服务并移除托盘图标）
- **命令行开关自启动**：也可直接执行 `.\win-web-fileserver.exe -autostart on`（或 `off` / `status`）。

## 局域网访问与 Windows 防火墙

如需让局域网其他设备访问，在管理员 PowerShell 中放行 TCP 端口（以 `8080` 为例）：

```powershell
New-NetFirewallRule -DisplayName "WinWebFileServer-8080" -Direction Inbound -Protocol TCP -LocalPort 8080 -Action Allow -Profile Private
```

## 验证断点续传

- **下载断点续传（PowerShell / CMD）**：
  点击页面上的“复制链接”，然后执行：
  ```bash
  curl.exe -C - -O -J "http://<服务器IP>:8080/api/download?path=<文件路径>"
  ```
  下载中途按 `Ctrl+C` 中断，重新执行同一命令即可从断点继续（响应头包含 `HTTP/1.1 206 Partial Content`）。
- **上传断点续传**：
  选择大文件开始上传，中途点击“暂停”或直接刷新网页；页面会显示“检测到未完成的上传任务”，重新选择同一文件即可从已上传分片继续，无需重传。

## 注意事项

- 若 Windows 路径总长度超过 260 字符，建议在管理员 PowerShell 中开启长路径支持：
  ```powershell
  Set-ItemProperty -Path "HKLM:\SYSTEM\CurrentControlSet\Control\FileSystem" -Name "LongPathsEnabled" -Value 1
  ```
- 默认的 `uploads_tmp` 与 `www` 位于同一盘符，上传完成后为秒级原子移动；若手动将 `-dir` 或 `-temp-dir` 指到其他盘符，程序会自动回退为“复制并校验后删除原临时文件”。
- 本工具未内置 TLS 加密；若需跨公网传输，建议配合反向代理（如 Nginx/Caddy）启用 HTTPS 并开启 `-auth`。
