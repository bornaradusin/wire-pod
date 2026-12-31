#!/bin/bash
# Builds whisper.cpp as static libraries, for "Whisper on this computer" (Voice & AI).
# Usage: build-whispercpp.sh <folder> [cmake options, e.g. a cross-compiling toolchain]
# Then build wire-pod with -tags whispercpp and
#   CGO_CFLAGS="... -I<folder>/include"  CGO_LDFLAGS="... -L<folder>/lib"
# Without the tag wire-pod builds as before and the option shows as not available.
set -euo pipefail
VER=v1.9.6
COMMIT=96ec4d9823e9d0211944172da35f9f29134af990
mkdir -p "$1"; OUT=$(cd "$1" && pwd); shift
[ -f "$OUT/lib/libwhisper.a" ] && [ "$(cat "$OUT/version" 2>/dev/null)" = "$COMMIT" ] && exit 0
TMP=$(mktemp -d); trap 'rm -rf "${TMP:?}"' EXIT
git -c advice.detachedHead=false clone -q --depth 1 --branch "$VER" https://github.com/ggml-org/whisper.cpp "$TMP/src"
[ "$(git -C "$TMP/src" rev-parse HEAD)" = "$COMMIT" ] || { echo "whisper.cpp $VER isn't the expected code"; exit 1; }
# GGML_NATIVE=OFF: for any computer, not just this one. On a PC that means AVX2; wire-pod checks for it.
cmake -S "$TMP/src" -B "$TMP/build" -DCMAKE_BUILD_TYPE=Release -DBUILD_SHARED_LIBS=OFF \
  -DWHISPER_BUILD_EXAMPLES=OFF -DWHISPER_BUILD_TESTS=OFF -DWHISPER_BUILD_SERVER=OFF \
  -DCMAKE_POSITION_INDEPENDENT_CODE=ON -DGGML_NATIVE=OFF -DGGML_OPENMP=OFF -DGGML_METAL=OFF -DGGML_BLAS=OFF -DGGML_CCACHE=OFF "$@" >/dev/null
cmake --build "$TMP/build" --target whisper -j"$(nproc 2>/dev/null || sysctl -n hw.ncpu)" >/dev/null
rm -rf "$OUT/lib" "$OUT/include"; mkdir -p "$OUT/lib" "$OUT/include"
cp "$TMP/src/include/whisper.h" "$TMP/src/ggml/include/"ggml*.h "$TMP/src/ggml/include/gguf.h" "$OUT/include/"
for l in whisper ggml ggml-base ggml-cpu; do   # on Windows ggml's are named without "lib"
  f=$(find "$TMP/build" \( -name "lib$l.a" -o -name "$l.a" \) | head -1)
  [ -n "$f" ] || { echo "lib$l.a wasn't built"; exit 1; }
  cp "$f" "$OUT/lib/lib$l.a"
done
echo "$COMMIT" > "$OUT/version"
ls "$OUT/lib"
