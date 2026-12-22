@echo off
chcp 65001 >nul
setlocal

where go >nul 2>nul
if errorlevel 1 (
    echo [错误] 未检测到 Go 编译器，请先安装 Go 1.21 或更高版本：https://go.dev/dl/
    pause
    exit /b 1
)

echo [1/2] 正在将 appicon.ico 与 Win11 控件清单打包为 Windows 资源...
set GO111MODULE=on
set CGO_ENABLED=0
set GOOS=windows
set GOARCH=amd64

if exist "appicon.ico" (
    go run gen_syso.go appicon.ico rsrc_windows_amd64.syso
    if errorlevel 1 (
        echo [警告] 图标资源生成失败，将继续编译（托盘仍可使用内嵌 appicon.ico）。
    )
) else (
    echo [警告] 未找到 appicon.ico，跳过 exe 图标资源生成。
)

echo [2/2] 正在编译独立桌面窗口版（无黑框）win-web-fileserver.exe ...
go build -trimpath -ldflags="-s -w -H=windowsgui" -o win-web-fileserver.exe .
if errorlevel 1 (
    echo [错误] 编译失败，请检查上方错误信息。
    pause
    exit /b 1
)

echo.
echo [成功] 已生成 win-web-fileserver.exe（独立窗口 + 系统托盘，无 cmd 命令行黑框）
echo        双击运行即可打开主界面；关闭窗口将自动最小化到系统托盘。
echo        主界面与托盘均支持设置主页、切换数据目录、开机自动启动与配置持久化（config.json）。
pause
