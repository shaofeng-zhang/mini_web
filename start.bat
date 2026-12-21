@echo off
chcp 65001 >nul
setlocal

cd /d "%~dp0"

if not exist "win-web-fileserver.exe" (
    echo 未找到 win-web-fileserver.exe，先尝试编译...
    call build.bat
    if not exist "win-web-fileserver.exe" exit /b 1
)

if "%~1"=="" goto :run_default

set "TARGET_DIR=%~1"
:: 末尾为反斜杠时追加句点（例如 D:\ -> D:\.），避免 Windows 引号转义及盘符相对路径问题
if "%TARGET_DIR:~-1%"=="\" set "TARGET_DIR=%TARGET_DIR%."
start "" "%~dp0win-web-fileserver.exe" -dir "%TARGET_DIR%"
exit /b 0

:run_default
start "" "%~dp0win-web-fileserver.exe"
exit /b 0
