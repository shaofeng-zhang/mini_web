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
echo 正在启动文件服务器，指定共享目录：%TARGET_DIR%
echo   临时目录: %~dp0uploads_tmp
echo   监听地址: 所有网卡 IP :8080
echo   上传分片: 8 MB
win-web-fileserver.exe -dir "%TARGET_DIR%"
goto :done

:run_default
echo 正在使用默认配置启动：
echo   数据目录: %~dp0www
echo   临时目录: %~dp0uploads_tmp
echo   监听地址: 所有网卡 IP :8080
echo   上传分片: 8 MB
win-web-fileserver.exe

:done
pause
