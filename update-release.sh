#!/bin/bash
# Updates this wire-pod to the latest release: the source from GitHub plus the prebuilt
# chipper-whisper (and the Vosk library it uses) for this machine. If wire-pod does not come back up, it rolls back.
# Run as root from anywhere: /root/wire-pod/update-release.sh   (--force reinstalls the latest)
set -euo pipefail
REPO=bornaradusin/wire-pod
DIR=$(cd "$(dirname "$0")" && pwd)
STATE="$DIR/.git/wirepod-release"
cd "$DIR"

case "$(uname -m)" in
  x86_64) ARCH=amd64 ;;
  aarch64) ARCH=arm64 ;;
  *) echo "No build for $(uname -m)"; exit 1 ;;
esac

TAG=$(curl -fsSL "https://api.github.com/repos/$REPO/releases/latest" | python3 -c 'import json,sys; print(json.load(sys.stdin)["tag_name"])')
if [ "$(cat "$STATE" 2>/dev/null)" = "$TAG" ] && [ "${1:-}" != "--force" ]; then
  echo "Already on $TAG"; exit 0
fi

TMP=$(mktemp -d); trap 'rm -rf "$TMP"' EXIT
BIN="chipper-whisper-linux-$ARCH"
LIB="libvosk-linux-$ARCH.so"   # Vosk, in newer releases
curl -fsSL -o "$TMP/$BIN" "https://github.com/$REPO/releases/download/$TAG/$BIN"
curl -fsSL -o "$TMP/SHA256SUMS" "https://github.com/$REPO/releases/download/$TAG/SHA256SUMS"
(cd "$TMP" && grep " $BIN\$" SHA256SUMS | sha256sum -c --quiet -)
if grep -q " $LIB\$" "$TMP/SHA256SUMS"; then
  curl -fsSL -o "$TMP/$LIB" "https://github.com/$REPO/releases/download/$TAG/$LIB"
  (cd "$TMP" && grep " $LIB\$" SHA256SUMS | sha256sum -c --quiet -)
fi

PREV=$(git rev-parse HEAD)
# --force: a same-named tag from the official wire-pod (v1.1.0 ...) must not block ours
git fetch -q --force origin "refs/tags/$TAG:refs/tags/$TAG"
git merge -q --ff-only "$TAG"
[ -f chipper/chipper-whisper ] && cp -p chipper/chipper-whisper "$TMP/chipper-whisper.prev"
[ -f chipper/libvosk.so ] && cp -p chipper/libvosk.so "$TMP/libvosk.so.prev"
install -m 755 "$TMP/$BIN" chipper/chipper-whisper
[ -f "$TMP/$LIB" ] && install -m 644 "$TMP/$LIB" chipper/libvosk.so

systemctl restart wire-pod
sleep 20
if systemctl is-active --quiet wire-pod; then
  echo "$TAG" > "$STATE"
  echo "Updated to $TAG"
else
  echo "wire-pod did not start on $TAG, rolling back"
  git reset -q --hard "$PREV"
  [ -f "$TMP/chipper-whisper.prev" ] && install -m 755 "$TMP/chipper-whisper.prev" chipper/chipper-whisper
  [ -f "$TMP/libvosk.so.prev" ] && install -m 644 "$TMP/libvosk.so.prev" chipper/libvosk.so
  systemctl restart wire-pod
  exit 1
fi
