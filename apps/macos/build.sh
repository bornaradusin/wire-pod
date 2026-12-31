#!/bin/bash
# Builds the Mac app for Intel and Apple chips: WirePod-mac.dmg. Runs on a Mac.
# Usage: ./build.sh 1.4.0
# Needs: go, Xcode's command line tools, pkg-config, cmake. The libraries are built into ./libs the first time.
set -euo pipefail
VERSION=${1#v}
cd "$(dirname "$0")"; HERE=$PWD; WP=$HERE/../..; L=$HERE/libs; V=github.com/kercre123/wire-pod/chipper/pkg/vars
SHA=${WP_COMMIT:-$(git -C "$WP" rev-parse --short HEAD)}
MIN=13.0   # the oldest macOS Go 1.27 runs on

fetch() { # url sha256 file
  curl -fsSL --retry 3 -o "$3" "$1"; echo "$2  $3" | shasum -a 256 -c - >/dev/null
}
mkdir -p "$L"
if [ ! -d "$L/vosk" ]; then
  fetch https://github.com/alphacep/vosk-api/releases/download/v0.3.42/vosk-osx-0.3.42.zip 65395f196c9d0583d79949142b25560acaf9c295f36284e18433097f3adb0ea1 "$L/vosk.zip"
  unzip -q "$L/vosk.zip" -d "$L"; mv "$L/vosk-osx-0.3.42" "$L/vosk"
fi
[ -s "$L/opus.tar.gz" ] || fetch https://downloads.xiph.org/releases/opus/opus-1.5.2.tar.gz 65c1d2f78b9f2fb20082c38cbe47c951ad5839345876e46941612ee87f9a7ce1 "$L/opus.tar.gz"

rm -rf build WirePod-mac.dmg; mkdir -p build/dmg
for arch in arm64 amd64; do
  [ $arch = arm64 ] && { A=arm64; HOST=aarch64-apple-darwin; } || { A=x86_64; HOST=x86_64-apple-darwin; }
  export CC="clang -arch $A -mmacosx-version-min=$MIN" CXX="clang++ -arch $A -mmacosx-version-min=$MIN"
  if [ ! -d "$L/opus-$arch" ]; then
    rm -rf "$L/src"; mkdir "$L/src"; tar xzf "$L/opus.tar.gz" -C "$L/src" --strip-components 1
    (cd "$L/src" && ./configure --host=$HOST --prefix="$L/opus-$arch" --disable-shared --disable-doc --disable-extra-programs >/dev/null &&
      make -j"$(sysctl -n hw.ncpu)" >/dev/null && make install >/dev/null)
    rm -rf "$L/src"
  fi
  # Whisper on this computer (Voice & AI)
  env -u CC -u CXX bash "$WP/chipper/build-whispercpp.sh" "$L/whispercpp-$arch" -DCMAKE_OSX_ARCHITECTURES=$A -DCMAKE_OSX_DEPLOYMENT_TARGET=$MIN >/dev/null
  CGO_ENABLED=1 GOOS=darwin GOARCH=$arch PKG_CONFIG_PATH=$L/opus-$arch/lib/pkgconfig \
    CGO_CFLAGS="-I$L/opus-$arch/include -I$L/vosk -I$L/whispercpp-$arch/include" CGO_LDFLAGS="-L$L/opus-$arch/lib -L$L/vosk -L$L/whispercpp-$arch/lib" \
    go build -tags nolibopusfile,whispercpp -ldflags "-w -s -X $V.Version=$VERSION -X $V.CommitSHA=$SHA" -o build/WirePod-$arch ./cmd
done

C=build/dmg/WirePod.app/Contents; R=$C/Resources
mkdir -p "$C/MacOS" "$C/Frameworks" "$R/chipper" "$R/vector-cloud" build/pod.iconset
lipo -create build/WirePod-arm64 build/WirePod-amd64 -output "$C/MacOS/WirePod"
cp "$L/vosk/libvosk.dylib" "$C/Frameworks/"
old=$(otool -L build/WirePod-arm64 | awk '/libvosk/{print $1}')
install_name_tool -change "$old" @executable_path/../Frameworks/libvosk.dylib "$C/MacOS/WirePod"
for f in intent-data weather-map.json webroot epod stttest.pcm; do cp -R "$WP/chipper/$f" "$R/chipper/"; done
echo "$VERSION" > "$R/chipper/version"
cp "$WP/vector-cloud/pod-bot-install.sh" "$R/vector-cloud/"
cp -R ../icons "$R/icons"
for s in 16 32 128 256 512; do
  sips -z $s $s ../icons/png/podfull.png --out build/pod.iconset/icon_${s}x$s.png >/dev/null
  [ $s = 512 ] || sips -z $((s*2)) $((s*2)) ../icons/png/podfull.png --out build/pod.iconset/icon_${s}x$s@2x.png >/dev/null
done
iconutil -c icns build/pod.iconset -o "$R/icon.icns"
cat > "$C/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleExecutable</key><string>WirePod</string>
  <key>CFBundleIdentifier</key><string>com.bornaradusin.wirepod</string>
  <key>CFBundleName</key><string>WirePod</string>
  <key>CFBundleIconFile</key><string>icon</string>
  <key>CFBundleShortVersionString</key><string>$VERSION</string>
  <key>CFBundleVersion</key><string>$VERSION</string>
  <key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>LSMinimumSystemVersion</key><string>$MIN</string>
  <key>LSUIElement</key><true/>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSLocalNetworkUsageDescription</key><string>WirePod talks to your robot on your home network.</string>
  <key>NSBluetoothAlwaysUsageDescription</key><string>WirePod uses Bluetooth to set up your robot.</string>
  <key>NSBonjourServices</key><array><string>_app-proto._tcp</string><string>_ankivector._tcp</string><string>_wirepod._tcp</string></array>
</dict>
</plist>
EOF
# no paid Apple account: signed for this app only, so people allow it once under Privacy & Security
codesign --force --sign - "$C/Frameworks/libvosk.dylib"
codesign --force --sign - build/dmg/WirePod.app
codesign --verify --deep --strict build/dmg/WirePod.app

ln -s /Applications build/dmg/Applications
for i in 1 2 3; do # now and then the disk image tool says "Resource busy"
  hdiutil create -quiet -ov -volname WirePod -srcfolder build/dmg -format UDZO WirePod-mac.dmg && break
  [ $i -lt 3 ] && sleep 5
done
ls -la WirePod-mac.dmg
