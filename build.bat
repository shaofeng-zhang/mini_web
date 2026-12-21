@echo off
chcp 65001 >nul
setlocal

where go >nul 2>nul
if errorlevel 1 (
    echo [错误] 未检测到 Go 编译器，请先安装 Go 1.21 或更高版本：https://go.dev/dl/
    pause
    exit /b 1
)

echo [1/2] 正在将 appicon.ico 打包为 Windows 可执行文件图标资源...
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

echo [2/2] 正在编译无黑框后台版 win-web-fileserver.exe ...
go build -trimpath -ldflags="-s -w -H=windowsgui" -o win-web-fileserver.exe .
if errorlevel 1 (
    echo [错误] 编译失败，请检查上方错误信息。
    pause
    exit /b 1
)

echo.
echo [成功] 已生成 win-web-fileserver.exe（已内嵌 appicon.ico 图标、系统托盘与开机自启动支持，双击即可无黑框后台运行）
echo        日志默认写入同目录 server.log；右键右下角系统托盘图标可打开网页/目录、开关开机自启动或退出服务。
pause
