@echo off
chcp 65001 >nul
setlocal

where go >nul 2>nul
if errorlevel 1 (
    echo [错误] 未检测到 Go 编译器，请先安装 Go 1.21 或更高版本：https://go.dev/dl/
    pause
    exit /b 1
)

set GO111MODULE=on
set CGO_ENABLED=0

if not exist "dist" mkdir dist

echo [1/5] 正在生成 Windows amd64 / arm64 图标与 Win11 清单资源...
if exist "appicon.ico" (
    go run gen_syso.go appicon.ico rsrc_windows_amd64.syso amd64
    go run gen_syso.go appicon.ico rsrc_windows_arm64.syso arm64
) else (
    echo [警告] 未找到 appicon.ico，跳过 exe 图标资源生成。
)

echo [2/5] 正在编译 Windows x86_64 (dist\mini_web_windows_amd64.exe) ...
set GOOS=windows
set GOARCH=amd64
go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist\mini_web_windows_amd64.exe .
if errorlevel 1 goto :fail
copy /Y dist\mini_web_windows_amd64.exe mini_web.exe >nul

echo [3/5] 正在编译 Windows aarch64 (dist\mini_web_windows_arm64.exe) ...
set GOOS=windows
set GOARCH=arm64
go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist\mini_web_windows_arm64.exe .
if errorlevel 1 goto :fail

echo [4/5] 正在编译 Linux x86_64 (dist\mini_web_linux_amd64) ...
set GOOS=linux
set GOARCH=amd64
go build -trimpath -ldflags="-s -w" -o dist\mini_web_linux_amd64 .
if errorlevel 1 goto :fail

echo [5/5] 正在编译 Linux aarch64 (dist\mini_web_linux_arm64) ...
set GOOS=linux
set GOARCH=arm64
go build -trimpath -ldflags="-s -w" -o dist\mini_web_linux_arm64 .
if errorlevel 1 goto :fail

echo.
echo [成功] 已完成 4 个平台编译，输出位于 dist\ 目录：
echo        - dist\mini_web_windows_amd64.exe  (同目录已同步生成 mini_web.exe)
echo        - dist\mini_web_windows_arm64.exe
echo        - dist\mini_web_linux_amd64
echo        - dist\mini_web_linux_arm64
pause
exit /b 0

:fail
echo [错误] 编译失败，请检查上方错误信息。
pause
exit /b 1
