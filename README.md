![wire-pod — A voice for Vector](docs/branding/wire-pod-banner.png)

# wire-pod

The free server your Vector talks to. It understands what you say, answers your questions and holds his settings. This build works with any Vector and goes with [WallyOS](https://github.com/bornaradusin/WallyOS).

[**Install**](https://github.com/bornaradusin/wire-pod/wiki/Install) · [**Features**](https://github.com/bornaradusin/wire-pod/wiki/Features) · [**Wiki**](https://github.com/bornaradusin/wire-pod/wiki) · [**Downloads**](https://github.com/bornaradusin/wire-pod/releases) · [**Discord**](https://discord.gg/z4WhFkU2ms) · [**Log a bug**](https://github.com/bornaradusin/wire-pod/issues/new?template=bug-report.yml)

<p align="right">
  <a href="https://www.buymeacoffee.com/bornaradusin">
    <img src="https://cdn.buymeacoffee.com/buttons/v2/default-yellow.png" alt="Buy Me a Coffee" width="140">
  </a><br>
  <sub>☕ All support goes to the Claude subscription and other costs that keep these projects going. Every coffee helps keep the updates coming. Thank you!</sub>
</p>

## What it does

- **Voice at home:** speech recognition on your own machine, with Vosk or your own Whisper server. [More](https://github.com/bornaradusin/wire-pod/wiki/Features#listening)
- **Canadian weather:** choose Environment Canada under **Voice & AI** and enter a city listed by the [City Page Weather service](https://eccc-msc.github.io/open-data/en/msc-data/citypage-weather/readme_citypageweather/). This provider needs no API key.
- **AI answers:** he answers questions, describes what he sees and sets reminders. [More](https://github.com/bornaradusin/wire-pod/wiki/Features#ai-answers)
- **A page for each robot:** settings, camera, driving and WallyOS updates, also on your phone. [More](https://github.com/bornaradusin/wire-pod/wiki/Features#his-page)
- **Easy robot setup:** pairs a Vector over Bluetooth, installs WallyOS and connects him.
- **Quiet mode and Deep sleep:** a silent Wally, or one that stays asleep, with a switch on his page. [API](docs/quiet-mode.md)
- **Home Assistant:** messages, announcements, sensors and settings. [More](https://github.com/bornaradusin/WallyOS/wiki/Home-Assistant)
- **Tasks by voice:** optional, for people who run their own task service. [Setup](docs/calendar-tasks.md)
- **Alarms:** your robot wakes you up, once or every week. Set them on the Alarms page or by voice. [More](chipper/pkg/wirepod/alarms/README.md)

## Get started

1. [Install wire-pod](https://github.com/bornaradusin/wire-pod/wiki/Install) on an Android phone, a Windows computer, a Mac, a Linux machine or with Docker.
2. Open its page, then **Robots → Set up a new robot**.

## Credits & license

By [bornaradusin](https://github.com/bornaradusin), built on [kercre123's wire-pod](https://github.com/kercre123/wire-pod), with features by [KuriGohan-Kamehameha](https://github.com/KuriGohan-Kamehameha), a security report by [pmp174](https://github.com/pmp174) and thanks to Digital Dream Labs and all contributors. [Full credits](https://github.com/bornaradusin/wire-pod/wiki#credits) · [License](LICENSE)

AI is used in its development.
