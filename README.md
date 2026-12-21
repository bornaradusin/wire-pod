# wire-pod

My build of [wire-pod](https://github.com/kercre123/wire-pod), the free server that makes voice commands work on Anki / Digital Dream Labs [Vector](https://web.archive.org/web/20190417120536if_/https://www.anki.com/en-us/vector) robots (1.0 and 2.0). It stays up to date with the official wire-pod every week and comes as ready-made downloads.

## What's different from the official wire-pod

- **Use your own Whisper server.** Set `WHISPER_URL` in `chipper/source.sh` to any OpenAI-compatible transcription
  endpoint, for example a local faster-whisper on your own machine. Without it, OpenAI's is used as before.
- **Listens until you've finished talking.** It needs 0.3 s of speech before it can stop, and stops after 0.6 s of
  silence (was 0.18 s and 0.23 s), so the robot's own motor and animation noise doesn't cut a command short.
- **Ready-made downloads.** Every change is built for x86-64 and 64-bit ARM (e.g. Raspberry Pi 4/5 with a 64-bit OS)
  and published under [Releases](../../releases). `start.sh` runs it when `STT_SERVICE=whisper`.

## Install

Set up wire-pod first with the official [installation guide](https://github.com/kercre123/wire-pod/wiki/Installation),
choosing Whisper as the speech-to-text service. Then switch it to this version:

```sh
cd /root/wire-pod
git remote set-url origin https://github.com/bornaradusin/wire-pod
git fetch origin && git checkout main && git reset --hard origin/main
./update-release.sh
```

This replaces local edits to wire-pod's own files. Your settings, certificates and custom intents are kept.

## Update

Run `./update-release.sh` again, or put it on a weekly timer. It downloads the newest release, checks its checksum,
restarts wire-pod, and rolls back by itself if wire-pod doesn't start.

## Staying current

Every Monday GitHub merges the latest official wire-pod and builds a new release. If a merge needs a hand, it opens
an issue instead of changing anything.

## Credits

All the real work is [kercre123](https://github.com/kercre123)'s wire-pod and everyone credited there:
[Digital Dream Labs](https://github.com/digital-dream-labs) for open-sourcing chipper and escape pod,
[bliteknight](https://github.com/bliteknight), [dietb](https://github.com/dietb), [fforchino](https://github.com/fforchino),
[xanathon](https://github.com/xanathon), and everyone who opened an issue or pull request. For help with wire-pod
itself, see its [wiki](https://github.com/kercre123/wire-pod/wiki).
