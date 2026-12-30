@echo off
setlocal
chcp 65001 >nul
title AirBridge
pushd "%~dp0" || exit /b 1
if not exist "AirBridge.exe" (
  echo AirBridge.exe is missing. Extract the full Windows zip, or run Build-Windows.cmd in the source folder.
  pause
  popd
  exit /b 1
)
echo AirBridge - Local file transfer
echo Use a trusted private network. Never share the Host only link.
".\AirBridge.exe" %*
set "result=%errorlevel%"
if not "%result%"=="0" (
  echo Check the LAN address, port and directory. See README.md.
  pause
)
popd
exit /b %result%
