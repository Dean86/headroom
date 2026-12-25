#!/bin/sh
# Builds Headroom.exe from Linux/WSL or Git Bash. Needs Go 1.25, which
# any Go from 1.21 on downloads by itself.
set -e
cd "$(dirname "$0")"
GOOS= GOARCH= go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H windowsgui" -o Headroom.exe .

# The setup wizard needs NSIS (sudo apt install nsis). MAKENSIS can point to a copy.
nsis=${MAKENSIS:-makensis}
if command -v "$nsis" >/dev/null; then
  v=$(sed -n 's/.*"ProductVersion":"\([0-9.]*\)".*/\1/p' winres/winres.json)
  (cd installer && "$nsis" -V2 -DVERSION="$v" -DEXE=../Headroom.exe headroom.nsi)
  echo "Built Headroom.exe and Headroom-Setup.exe $v"
else
  echo "Built Headroom.exe. Install NSIS to build Headroom-Setup.exe too."
fi
