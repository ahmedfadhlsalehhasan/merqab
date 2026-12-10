#!/usr/bin/env bash
# بناء مِرْقاب لويندوز x64 (يعمل على لينكس أو Git Bash)
#   ./build.sh           -> dist/Merqab.exe  و  dist/Merqab-Setup.exe
set -euo pipefail
cd "$(dirname "$0")"
VERSION="${VERSION:-$(cat VERSION)}"
VER="${VERSION}.0"; VERC="${VER//./,}"
tool() { command -v "$1" 2>/dev/null || ls /usr/bin/"$1"-* /usr/lib/llvm-*/bin/"$1" 2>/dev/null | sort -V | tail -1 || true; }
RC="$(tool llvm-rc)"; CVT="$(tool llvm-cvtres)"
[[ -n "$RC" && -n "$CVT" ]] || { echo "llvm-rc / llvm-cvtres not found (install llvm)" >&2; exit 1; }
mkdir -p dist build
gen() { sed -e "s/@VER@/${VER}/g" -e "s/@VERC@/${VERC}/g" "$1.in" > "$1"; }
export GOOS=windows GOARCH=amd64 CGO_ENABLED=0 GOFLAGS=-mod=vendor GOPROXY=off

# البرنامج
gen app.rc; gen app.manifest
"$RC" /fo build/app.res app.rc
"$CVT" /machine:x64 /out:rsrc_windows_amd64.syso build/app.res >/dev/null
go build -trimpath -ldflags "-H windowsgui -s -w -buildid= -X main.appVersion=${VERSION}" -o dist/Merqab.exe .
echo "built dist/Merqab.exe ${VERSION}"

# المثبّت (عربي / إنجليزي)
cd installer
mkdir -p payload ../build
cp ../dist/Merqab.exe payload/Merqab.exe
cp ../app.ico app.ico
gen setup.rc; gen setup.manifest
"$RC" /fo ../build/setup.res setup.rc
"$CVT" /machine:x64 /out:rsrc_windows_amd64.syso ../build/setup.res >/dev/null
go build -trimpath -ldflags "-H windowsgui -s -w -buildid= -X main.version=${VERSION}" -o ../dist/Merqab-Setup.exe .
echo "built dist/Merqab-Setup.exe ${VERSION}"
