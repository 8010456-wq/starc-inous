@echo off
rem ============================================================
rem  starcc-go · Windows 快速构建（当前架构）
rem  用法: build.bat   产物: starcc-go.exe
rem ============================================================
cd /d "%~dp0"
go build -trimpath -ldflags "-s -w" -o starcc-go.exe .
if errorlevel 1 (
  echo 构建失败，请确认已安装 Go 1.22+
  exit /b 1
)
echo 构建成功 -^> starcc-go.exe
