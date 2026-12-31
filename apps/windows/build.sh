#!/bin/bash
# Builds the Windows app: WirePodInstaller.exe and wire-pod-win-amd64.zip, which the installer downloads.
# Usage: ./build.sh 1.3.0
# Needs: go, mingw-w64, make, cmake, git, curl, zip, unzip. The libraries are built into ./libs the first time.
set -euo pipefail
VERSION=${1#v}
cd "$(dirname "$0")"; HERE=$PWD; WP=$HERE/../..; L=$HERE/libs; V=github.com/kercre123/wire-pod/chipper/pkg/vars
SHA=${WP_COMMIT:-$(git -C "$WP" rev-parse --short HEAD)}
HOST=x86_64-w64-mingw32

fetch() { # url sha256 file
  curl -fsSL --retry 3 -o "$3" "$1"; echo "$2  $3" | sha256sum -c --quiet -
}
autotools() { # folder prefix options...
  (cd "$1" && ./configure --host=$HOST --prefix="$2" "${@:3}" >/dev/null && make -j"$(nproc)" >/dev/null && make install >/dev/null)
}
mkdir -p "$L"
if [ ! -d "$L/ogg" ]; then
  fetch https://downloads.xiph.org/releases/ogg/libogg-1.3.5.tar.gz 0eb4b4b9420a0f51db142ba3f9c64b333f826532dc0f48c6410ae51f4799b664 "$L/libogg.tar.gz"
  tar xzf "$L/libogg.tar.gz" -C "$L"; autotools "$L/libogg-1.3.5" "$L/ogg"
fi
if [ ! -d "$L/opus" ]; then
  fetch https://downloads.xiph.org/releases/opus/opus-1.5.2.tar.gz 65c1d2f78b9f2fb20082c38cbe47c951ad5839345876e46941612ee87f9a7ce1 "$L/opus.tar.gz"
  tar xzf "$L/opus.tar.gz" -C "$L"; autotools "$L/opus-1.5.2" "$L/opus" --disable-doc --disable-extra-programs
fi
if [ ! -d "$L/vosk" ]; then
  fetch https://github.com/alphacep/vosk-api/releases/download/v0.3.45/vosk-win64-0.3.45.zip f1dcc9cca460630f81ea8f71794f69c80bed6556d2a4e6237b5785e1d2dff34b "$L/vosk.zip"
  unzip -q "$L/vosk.zip" -d "$L"; mv "$L/vosk-win64-0.3.45" "$L/vosk"
fi

# Whisper on this computer (Voice & AI)
# Windows 7 level headers: older mingw (GitHub's) lacks the Windows 8+ thread power setting ggml uses
bash "$WP/chipper/build-whispercpp.sh" "$L/whispercpp" -DCMAKE_SYSTEM_NAME=Windows -DCMAKE_SYSTEM_PROCESSOR=x86_64 \
  -DCMAKE_C_COMPILER=$HOST-gcc -DCMAKE_CXX_COMPILER=$HOST-g++ \
  -DCMAKE_C_FLAGS=-D_WIN32_WINNT=0x0601 -DCMAKE_CXX_FLAGS=-D_WIN32_WINNT=0x0601 >/dev/null

export CGO_ENABLED=1 GOOS=windows GOARCH=amd64 CC=$HOST-gcc CXX=$HOST-g++
export CGO_LDFLAGS="-L$L/ogg/lib -L$L/opus/lib -L$L/vosk -L$L/whispercpp/lib" CGO_CFLAGS="-I$L/ogg/include -I$L/opus/include -I$L/vosk -I$L/whispercpp/include"
export PKG_CONFIG_PATH=$L/opus/lib/pkgconfig
for p in cmd installer; do $HOST-windres $p/rc/app.rc -O coff -o $p/app.syso 2>/dev/null; done
go build -tags nolibopusfile,whispercpp -ldflags "-H=windowsgui -w -s -X $V.Version=$VERSION -X $V.CommitSHA=$SHA" -o chipper.exe ./cmd
go build -ldflags "-H=windowsgui -w -s" -o uninstall.exe ./uninstall
go build -ldflags "-H=windowsgui -w -s" -o WirePodInstaller.exe ./installer
go test -c -o installer-test.exe ./installer   # GitHub runs it on Windows

TMP=$(mktemp -d); trap 'rm -rf "${TMP:?}"' EXIT
D=$TMP/wire-pod/chipper; mkdir -p "$D" "$TMP/wire-pod/vector-cloud/build"
for f in intent-data weather-map.json webroot epod stttest.pcm; do cp -r "$WP/chipper/$f" "$D/"; done
echo "$VERSION" > "$D/version"; cp -r ../icons "$D/icons"
cp "$WP/vector-cloud/build/vic-cloud" "$TMP/wire-pod/vector-cloud/build/"
cp "$WP/vector-cloud/pod-bot-install.sh" "$TMP/wire-pod/vector-cloud/"
cp uninstall.exe "$TMP/wire-pod/"
cp chipper.exe "$L/opus/bin/libopus-0.dll" "$L/ogg/bin/libogg-0.dll" "$L"/vosk/*.dll "$D/"
rm -f wire-pod-win-amd64.zip; (cd "$TMP" && zip -qr "$HERE/wire-pod-win-amd64.zip" wire-pod)
ls -la WirePodInstaller.exe wire-pod-win-amd64.zip
