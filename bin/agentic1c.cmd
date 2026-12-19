@echo off
setlocal
rem Runs agentic1c.exe of the plugin version; downloads it from the GitHub release on first use.
rem AGENTIC1C_EXE overrides the binary (local builds).
if defined AGENTIC1C_EXE (
  "%AGENTIC1C_EXE%" %*
  exit /b
)
set "ROOT=%~dp0.."
set /p VER=<"%ROOT%\VERSION"
set "BIN=%USERPROFILE%\.agentic1c\bin\%VER%"
if not exist "%BIN%\agentic1c.exe" (
  powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "%~dp0fetch.ps1" -Version "%VER%" -Destination "%BIN%" 1>&2
  if errorlevel 1 exit /b 1
)
"%BIN%\agentic1c.exe" %*
