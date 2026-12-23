@echo off
rem WSLe - rebuild wsle.exe and WSLeSetup.exe (needs Go: https://go.dev/dl/)
setlocal
cd /d %~dp0
set CGO_ENABLED=0
set GOOS=windows
set GOARCH=amd64
go build -trimpath -ldflags "-s -w" -o ..\wsle.exe .
if errorlevel 1 goto :fail
echo Created ..\wsle.exe
rem WSLeSetup.exe embeds wsle.exe as payload and carries the UAC
rem requireAdministrator manifest: double-click installs/updates.
copy /y setup\payload.bin %TEMP%\wsle-payload-placeholder.bin >nul
copy /y ..\wsle.exe setup\payload.bin >nul
set GOOS=
set GOARCH=
go run github.com/akavel/rsrc@v0.10.2 -arch amd64 -manifest setup\WSLeSetup.exe.manifest -o setup\rsrc_windows_amd64.syso
if errorlevel 1 goto :restore_fail
set GOOS=windows
set GOARCH=amd64
go build -trimpath -ldflags "-s -w" -o ..\WSLeSetup.exe ./setup
if errorlevel 1 goto :restore_fail
copy /y %TEMP%\wsle-payload-placeholder.bin setup\payload.bin >nul
del setup\rsrc_windows_amd64.syso 2>nul
echo Created ..\WSLeSetup.exe
endlocal
exit /b 0
:restore_fail
copy /y %TEMP%\wsle-payload-placeholder.bin setup\payload.bin >nul
del setup\rsrc_windows_amd64.syso 2>nul
:fail
echo Build failed.
endlocal
exit /b 1
