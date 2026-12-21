@echo off
chcp 65001 >nul
setlocal

where go >nul 2>nul
if errorlevel 1 (
    echo [错误] 未检测到 Go 编译器，请先安装 Go 1.21 或更高版本：https://go.dev/dl/
    pause
    exit /b 1
)

echo 正在编译 Windows 11 单文件可执行程序 win-web-fileserver.exe ...
set GO111MODULE=on
set CGO_ENABLED=0
set GOOS=windows
set GOARCH=amd64

go build -trimpath -ldflags="-s -w" -o win-web-fileserver.exe .
if errorlevel 1 (
    echo [错误] 编译失败，请检查上方错误信息。
    pause
    exit /b 1
)

echo.
echo [成功] 已生成 win-web-fileserver.exe（前端页面已内嵌，可单独复制到任意目录运行）
pause
