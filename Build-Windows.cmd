@echo off
setlocal
pushd "%~dp0" || exit /b 1
where go.exe >nul 2>nul || goto missing
set "CGO_ENABLED=0"
set "GOOS=windows"
set "GOARCH=amd64"
go.exe mod download || goto failed
go.exe mod verify || goto failed
go.exe test ./... || goto failed
go.exe build -trimpath -ldflags="-s -w" -o AirBridge.exe . || goto failed
echo Ready. Double-click Start-AirBridge.cmd.
pause
popd
exit /b 0
:missing
echo Install Go 1.25 or newer for Windows x64 and try again.
:failed
pause
popd
exit /b 1
