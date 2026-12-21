# wire-pod for Wally

This is [wire-pod](https://github.com/kercre123/wire-pod) with a few changes, built for WallyOS robots but fine for any Vector.

## What's different
- **Whisper speech-to-text can use your own server.** Set `WHISPER_URL` in `chipper/source.sh` to any OpenAI-compatible
  transcription endpoint (for example a local faster-whisper). Without it, OpenAI's is used as before.
- **Listens until you've finished.** It now needs 0.3 s of speech before it can stop, and stops after 0.6 s of silence
  (was 0.18 s and 0.23 s), so the robot's own motor and animation noise doesn't end a command early.
- **Prebuilt.** `start.sh` runs `chipper/chipper-whisper` when `STT_SERVICE=whisper`, and GitHub builds it for
  x86-64 and 64-bit ARM on every change.

## Install or update
On a machine that already runs wire-pod from a git checkout (this replaces local changes to tracked files;
your settings, certificates and custom intents are untracked and stay):

```sh
cd /root/wire-pod
git remote set-url origin https://github.com/bornaradusin/wire-pod
git fetch origin && git checkout main && git reset --hard origin/main
./wally/update.sh
```

`update.sh` downloads the newest release, checks its checksum, restarts wire-pod, and rolls back if it doesn't start.

## Staying current
Every Monday GitHub merges the latest wire-pod and builds a new release. If a merge needs a hand, it opens an issue instead.
