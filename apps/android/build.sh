#!/bin/bash
# Builds and signs WirePod-android.apk (arm64 and 32-bit ARM, Android 6 and newer).
# Usage: ./build.sh 1.3.0
# Needs: ANDROID_NDK (r23c), BUILD_TOOLS (34), ANDROID_JAR (platform 34), KEYSTORE and KEYSTORE_PASS_FILE, go, java, zip, cmake, git.
set -euo pipefail
VERSION=${1#v}
cd "$(dirname "$0")"; HERE=$PWD; WP=$HERE/../..
OUT=$HERE/build; rm -rf "$OUT"; mkdir -p "$OUT/lib/arm64-v8a" "$OUT/lib/armeabi-v7a" "$OUT/static" "$OUT/classes"
SHA=${WP_COMMIT:-$(git -C "$WP" rev-parse --short HEAD)}
V=github.com/kercre123/wire-pod/chipper/pkg/vars
IFS=. read -r a b c <<<"$VERSION"; CODE=$((a * 1000000 + b * 1000 + ${c%%[!0-9]*}))

# wire-pod's own files, unpacked by the app when it starts
cp -r "$WP/chipper/webroot" "$WP/chipper/intent-data" "$WP/chipper/epod" "$WP/vector-cloud/pod-bot-install.sh" "$WP/chipper/weather-map.json" "$WP/chipper/stttest.pcm" "$OUT/static/"
echo "$VERSION" > "$OUT/static/version"
(cd "$OUT/static" && zip -qr "$HERE/static.zip" .)
trap 'rm -f "$HERE/static.zip"' EXIT

BIN=$ANDROID_NDK/toolchains/llvm/prebuilt/linux-x86_64/bin
build() { # goarch, libs folder, clang prefix, apk folder
  local d=$HERE/built-libs/$2 pc=$OUT/pc-$2 w=$OUT/whispercpp-$2; mkdir -p "$pc"
  # Whisper on this computer (Voice & AI)
  bash "$WP/chipper/build-whispercpp.sh" "$w" -DCMAKE_TOOLCHAIN_FILE="$ANDROID_NDK/build/cmake/android.toolchain.cmake" \
    -DANDROID_ABI=$4 -DANDROID_PLATFORM=android-23 >/dev/null
  printf 'Name: opus\nDescription: opus\nVersion: 1\nCflags: -I%s/include/opus\nLibs: -L%s/lib -lopus\n' "$d" "$d" > "$pc/opus.pc"
  PKG_CONFIG_LIBDIR=$pc CC=$BIN/$3-clang CXX=$BIN/$3-clang++ CGO_ENABLED=1 CGO_LDFLAGS="-L$d/lib -L$w/lib" CGO_CFLAGS="-I$d/include -I$w/include" \
    GOOS=android GOARCH=$1 GOARM=7 go build -buildmode=c-shared -tags nolibopusfile,whispercpp \
    -ldflags="-s -w -X $V.CommitSHA=$SHA -X $V.Version=$VERSION" -o "$OUT/lib/$4/libWirePod.so" .
  cp "$d/lib/libopus.so" "$d/lib/libvosk.so" "$OUT/lib/$4/"
  rm -f "$OUT/lib/$4/libWirePod.h"
}
build arm64 arm64 aarch64-linux-android23 arm64-v8a & p1=$!
build arm armv7 armv7a-linux-androideabi23 armeabi-v7a & p2=$!
wait $p1; wait $p2

"$BUILD_TOOLS/aapt2" compile --dir res -o "$OUT/res.zip"
"$BUILD_TOOLS/aapt2" link -I "$ANDROID_JAR" --manifest AndroidManifest.xml --min-sdk-version 23 --target-sdk-version 34 \
  --version-code "$CODE" --version-name "$VERSION" --java "$OUT/gen" -o "$OUT/app.apk" "$OUT/res.zip"
FYNE=$(go list -m -f '{{.Dir}}' fyne.io/fyne/v2)
javac -nowarn -source 8 -target 8 -classpath "$ANDROID_JAR" -d "$OUT/classes" \
  "$FYNE/internal/driver/mobile/app/GoNativeActivity.java" $(find java "$OUT/gen" -name '*.java') 2>&1 | grep -v '^Note\|warning' || true
"$BUILD_TOOLS/d8" --min-api 23 --lib "$ANDROID_JAR" --output "$OUT" $(find "$OUT/classes" -name '*.class')
(cd "$OUT" && zip -q app.apk classes.dex && zip -qr app.apk lib)
"$BUILD_TOOLS/zipalign" -f -p 4 "$OUT/app.apk" "$OUT/aligned.apk"
"$BUILD_TOOLS/apksigner" sign --ks "$KEYSTORE" --ks-pass "file:$KEYSTORE_PASS_FILE" --out "$HERE/WirePod-android.apk" "$OUT/aligned.apk"
rm -f "$HERE/WirePod-android.apk.idsig"
"$BUILD_TOOLS/apksigner" verify --verbose "$HERE/WirePod-android.apk" | head -5
ls -la "$HERE/WirePod-android.apk"
