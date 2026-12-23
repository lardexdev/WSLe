#!/bin/sh
# WSLe - rebuild wsle.exe and WSLeSetup.exe (Windows amd64)
set -e
cd "$(dirname "$0")"
export CGO_ENABLED=0 GOOS=windows GOARCH=amd64
go build -trimpath -ldflags "-s -w" -o ../wsle.exe .
echo "Created ../wsle.exe"
# WSLeSetup.exe embeds wsle.exe as payload and carries the UAC
# requireAdministrator manifest, so a double-click installs/updates
# the Windows component. The payload is restored to the placeholder
# afterwards so the repository never carries a stale binary.
cp setup/payload.bin /tmp/wsle-payload-placeholder.$$
cleanup() {
  cp /tmp/wsle-payload-placeholder.$$ setup/payload.bin
  rm -f /tmp/wsle-payload-placeholder.$$ setup/rsrc_windows_amd64.syso
}
trap cleanup EXIT
cp ../wsle.exe setup/payload.bin
GOOS= GOARCH= go run github.com/akavel/rsrc@v0.10.2 -arch amd64 \
  -manifest setup/WSLeSetup.exe.manifest \
  -o setup/rsrc_windows_amd64.syso
go build -trimpath -ldflags "-s -w" -o ../WSLeSetup.exe ./setup
echo "Created ../WSLeSetup.exe"
