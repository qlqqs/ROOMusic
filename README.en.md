<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/logo-dark.svg">
    <img src="docs/brand/logo.svg" alt="ROOMusic" width="88">
  </picture>
</p>

<h1 align="center">ROOMusic</h1>

<p align="center">
  <strong>Your private AI music steward and streaming server</strong><br>
  Compare the original and remastered editions of an album on your own server, let the AI steward fill in what's missing, and undo any change item by item. When you listen, the server tunes the sound separately for your phone and your living-room speakers.
</p>

<p align="center">
  <a href="https://github.com/qlqqs/ROOMusic/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/qlqqs/ROOMusic"></a>
  <a href="https://github.com/qlqqs/ROOMusic/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/qlqqs/ROOMusic/actions/workflows/ci.yml/badge.svg?branch=main"></a>
  <a href="LICENSE"><img alt="License AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-blue"></a>
</p>

<p align="center">
  <b>English</b> · <a href="README.md">简体中文</a>
</p>

<p align="center">
  <a href="#quick-start">Quick start</a> ·
  <a href="#community">Community</a> ·
  <a href="#how-it-compares">How it compares</a> ·
  <a href="https://github.com/qlqqs/ROOMusic/releases">Releases</a>
</p>

<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/en/albums-dark.png"><img src="docs/screenshots/en/albums-light.png" alt="ROOMusic album wall" width="900"></picture>
</p>

> **Language note:** the web interface is available in English and Simplified Chinese. It follows your browser language, and you can switch it in the avatar menu. Most linked documentation is still in Chinese. Album, artist and track names are shown as they appear in your library.

## Community

Ask questions in the QQ group or in Discussions. For errors or wrong curation results, please open an issue so it can be tracked.

| Where | What for |
| --- | --- |
| QQ group 1126177897 | Help with installing, sharing tips (mostly Chinese) |
| [Discussions](https://github.com/qlqqs/ROOMusic/discussions) | Questions, ideas, showing off your library, in English or Chinese |
| [Issues](https://github.com/qlqqs/ROOMusic/issues/new/choose) | Bugs and wrong curation results |

Please don't ask for or share music downloads.

## How it compares

✅ Supported　❌ Not supported　— Not confirmed by official sources　·　Checked on 2026-11-30

| Library curation | ROOMusic<br>open source | Navidrome<br>open source | Jellyfin<br>open source | Roon<br>proprietary | Plexamp<br>proprietary |
| :--- | :---: | :---: | :---: | :---: | :---: |
| AI corrects album and track metadata automatically | ✅ | ❌ | ❌ | — | — |
| Automatic curation changes can be undone one at a time or in bulk | ✅ | ❌ | ❌ | — | — |
| Edit library metadata by chatting with a built-in AI | ✅ | ❌ | ❌ | — | ❌ |
| Built-in MCP server that can query and edit library metadata | ✅ | ❌ | ❌ | — | — |
| Reads label, catalog number and barcode from audio tags | ✅ | ✅ | ❌ | ✅ | — |
| Identifies or pins the specific release in external databases | ✅ | ❌ | ✅ | ✅ | ✅ |
| Groups multi-artist compilations into one album | ✅ | ✅ | ✅ | ✅ | ✅ |
| Groups multi-disc releases into one album | ✅ | ✅ | ✅ | ✅ | ✅ |
| Separates albums mixed in one folder during scanning | ✅ | ✅ | ❌ | ✅ | — |
| Compares track counts and audio formats of an album's editions side by side | ✅ | ❌ | — | ✅ | — |
| Builds the library by scanning your music folders | ✅ | ✅ | ✅ | ✅ | ✅ |
| Saves manual album metadata edits in the library database | ✅ | ❌ | ✅ | ✅ | ✅ |

| Playback and compatibility | ROOMusic<br>open source | Navidrome<br>open source | Jellyfin<br>open source | Roon<br>proprietary | Plexamp<br>proprietary |
| :--- | :---: | :---: | :---: | :---: | :---: |
| Streams your own music files from a self-hosted server | ✅ | ✅ | ✅ | ✅ | ✅ |
| Reads same-name `.lrc` lyrics from the same folder | ✅ | ✅ | ✅ | — | ✅ |
| Reads lyrics embedded in audio tags | ✅ | ✅ | ✅ | ✅ | ❌ |
| Server applies EQ and convolution before streaming | ✅ | ❌ | ❌ | ✅ | — |
| Server analyzes audio to find tracks that sound similar | ✅ | ❌ | ❌ | ❌ | ✅ |
| Keeps playing similar tracks when the queue ends | ✅ | ❌ | ❌ | ✅ | ✅ |
| Builds a daily playlist from your own library based on your listening | ✅ | ❌ | ❌ | ❌<br>Daily Mixes need TIDAL / Qobuz | ✅ |
| Describe a playlist in a sentence and let AI build it from your own library | ✅ | ❌ | ❌ | ❌ | ✅ Needs Plex Pass and an OpenAI key |
| Synchronized playback (grouping in the app or a sync session) | ✅ Squeezelite, AirPlay, Sonos | ❌ | ✅ Jellyfin Web SyncPlay | ✅ RAAT, AirPlay, Sonos, etc. | ✅ Caldera endpoints |
| Cast from the official app (DLNA / AirPlay / Cast) | ✅ DLNA / AirPlay 1 & 2 / Cast | ❌ | ✅ AirPlay / Cast<br>DLNA via official plugin | ✅ AirPlay 1 & 2 / Cast | ✅ AirPlay / Cast |
| Server provides a Subsonic-compatible API | ✅ | ✅ | ❌ | — | — |

Other products were checked against their public stable releases as of 2026-11-30 (Navidrome 0.65.0, Jellyfin 12.4, Roon 2.75.1, Plex Media Server 1.43.5 with Plexamp 4.50.20), using only official documentation, official source code and official release notes. The Plexamp column includes Plex Media Server, which manages the library. For Navidrome and Jellyfin only built-in features count; official plugins are noted in the cell. ROOMusic's AI corrections and chat require a connected model. Spotted a mistake? Please [open an issue](https://github.com/qlqqs/ROOMusic/issues).

## Screenshots

<p align="center">
  <img src="docs/screenshots/en/steward-demo.gif" alt="Animation: asking the steward a question; it searches the library and replies with a curation plan" width="900">
</p>

<table>
  <tr>
    <td width="50%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/en/steward-dark.png"><img src="docs/screenshots/en/steward-light.png" alt="Steward chat: after eight lookups it lists the editions of two albums and what metadata is missing"></picture><br><sub>The AI steward searches your library and proposes a plan before changing anything</sub></td>
    <td width="50%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/en/curation-dark.png"><img src="docs/screenshots/en/curation-light.png" alt="Model corrections: every correction shows its evidence and can be undone per album"></picture><br><sub>Every model correction cites its evidence and can be undone item by item or per album</sub></td>
  </tr>
  <tr>
    <td width="50%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/en/album-versions-dark.png"><img src="docs/screenshots/en/album-versions-light.png" alt="Edition comparison: label, barcode and media of two editions side by side, differences highlighted"></picture><br><sub>Editions of the same album compared side by side</sub></td>
    <td width="50%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/en/player-lyrics-dark.png"><img src="docs/screenshots/en/player-lyrics-light.png" alt="Full-screen player with line-synced lyrics on the right"></picture><br><sub>Full-screen player with line-synced lyrics</sub></td>
  </tr>
  <tr>
    <td width="50%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/en/signal-path-dark.png"><img src="docs/screenshots/en/signal-path-light.png" alt="Signal path: every processing step on the server"></picture><br><sub>Signal path: every step the server applies is visible</sub></td>
    <td width="50%"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/en/peq-dark.png"><img src="docs/screenshots/en/peq-light.png" alt="Parametric EQ editor: response curve and filters"></picture><br><sub>Parametric EQ; paste in a headphone EQ profile</sub></td>
  </tr>
</table>

<p align="center">
  <picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/en/mobile-home-dark.png"><img src="docs/screenshots/en/mobile-home-light.png" alt="Home screen on a phone" width="240"></picture>
  <picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/en/mobile-steward-dark.png"><img src="docs/screenshots/en/mobile-steward-light.png" alt="Steward chat on a phone" width="240"></picture>
  <picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/en/mobile-player-dark.png"><img src="docs/screenshots/en/mobile-player-light.png" alt="Full-screen player on a phone" width="240"></picture>
</p>

Screenshots follow your system's light or dark appearance and come from the author's own library.

## Features

### Listening

- Gapless playback, crossfade and loudness normalization; ALAC, DSD and CUE-split albums are decoded on the server and play directly in the browser
- Line-synced lyrics from embedded tags, sidecar `.lrc` files or automatic curation
- Search ignores the difference between Traditional and Simplified Chinese and between spelling variants
- The server analyzes how each track sounds, so you can play similar-sounding music from a track, album or artist, and the queue keeps going with similar tracks when it ends
- Daily mix: a playlist picked from the library every day for each member, based on what they play, with some tracks they have barely heard mixed into their usual styles (an admin turns it on in Settings › Recommendations)
- Ask the steward for “quiet songs for a rainy day” and it picks tracks from your library by sound tags and your listening history, shows a draft you can keep refining, and saves it as a playlist when you are happy with it
- Per-member sound: parametric EQ (with headphone EQ import), convolution, sample-rate conversion and headroom
- Remote-control playback on another device from one page
- Install the web app on your phone's home screen, with now-playing and controls on the lock screen

### Where it plays

| Device or client | Connection | Notes |
| --- | --- | --- |
| Browser, phone home screen | Web | Installable as an app on desktop, iPhone and Android |
| Amplifiers, TVs, player apps | UPnP/DLNA | Discovered automatically; your sound settings still apply |
| Chromecast, Nest speakers | Google Cast | Discovered automatically |
| HomePod, Apple TV, Mac | AirPlay 2 | Discovered automatically; group several in sync, older AirPlay devices included |
| Sonos | Sonos native / AirPlay 2 | Discovered automatically, one row per speaker; Sonos speakers sync among themselves, and switch to AirPlay when grouped with a HomePod or other AirPlay devices |
| piCorePlayer, moOde and other Squeezelite players | SlimProto | Lossless at the original sample rate, up to 768 kHz; group several players in sync, with per-frame clock-drift compensation on the server (about 1 ms deviation) |
| Symfonium, Feishin, Amperfy and others | OpenSubsonic | Favorites, ratings, playlists, lyrics and play history shared with the web app; jukebox mode controls a playback zone. See [setup](docs/subsonic-clients.md) (Chinese) |
| Claude Code and other MCP clients | MCP | Search the library and play music with an access token. See [setup](docs/steward-mcp.md) (Chinese) |

LAN devices are enabled by the admin, who also decides whether members share them.

### Curation

- Fix release details, adjust grouping, merge or split artists, upload artist images, edit bios, pin a MusicBrainz / Wikidata entry, or edit album descriptions
- Automatic curation fills in cover art, lyrics, empty fields, artist images and bios, and album descriptions from MusicBrainz and other open databases; what the rules can't decide goes to a model
  - Bios and descriptions are kept in both Chinese and English; each person sees the one in their interface language, or the other one when it's missing
  - No manual work or confirmation needed once it's on: tags are applied right away, open databases are queried slowly in the background within rate limits, and the rest goes to the model
  - Model changes are written only with evidence: an open database, how other albums in your library spell it, or a cited web page; anything without evidence is kept as an "unadopted suggestion" you can review and adopt by hand
  - Every automatic change can be undone individually or in bulk; files with no tags, no audio fingerprint and nothing useful in the file name still need manual curation
- Artists the open databases don't know go to web search, where the model finds the matching MusicBrainz entry online
- For artists and albums whose description is missing in Chinese or English from the open databases and plugins, turn on model fill-in to have the version in the language of the account that turned on curation written automatically: the model writes it with cited web pages, saved only if each cited page was actually found and contains the name
- Install third-party data-source plugins, which run in a sandbox; see the [plugin guide](docs/plugins.md) (Chinese)
- Steward: connect your own model provider and use chat to search the library, play music and curate metadata; changes can wait for your confirmation or be reviewed by a second model call

### Household and administration

- One admin curates the library, adds members and resets their passwords; each member has their own history, favorites, playlists and 1–5 star ratings
- Scanning and curation never touch your music files; scans can run on a schedule
- Admins can write curated metadata into file tags so other players see it too; only in music folders you authorize one by one, saving the original tags so they can be restored
- The admin can upload files or folders from the web app into a chosen music folder, keeping their structure; they are scanned in automatically, and existing files with the same name are never overwritten
- Daily database backups, plus backups before upgrades and downgrades; create, download, upload, and restore backups and set retention from the web app
- An admin who forgets their own password can reset it with a command on the server

### Supported formats

FLAC, ALAC and AAC (.m4a), MP3, Ogg Vorbis, Opus, WAV, AIFF, APE, WavPack, DSD (DSF and DFF, including DST-compressed DFF), and CUE sheets.

## Quick start

Requires Docker and Docker Compose v2. To install from the Docker UI of a NAS such as Synology, fnOS, UGREEN, QNAP, TrueNAS or Unraid, see [Install on a NAS](docs/install-nas.md) (Chinese); no command line needed. On fnOS you can also install the app package (fpk).

From the command line:

```bash
mkdir roomusic && cd roomusic
curl -fL -o compose.yaml https://raw.githubusercontent.com/qlqqs/ROOMusic/main/compose.prod.yaml
curl -fL -o .env https://raw.githubusercontent.com/qlqqs/ROOMusic/main/.env.prod.example
chmod 600 .env
```

Edit `.env` and set your music folder. The app runs as root by default so it can read music owned by any user. To run it as a regular user instead, set that user's user and group IDs:

```ini
ROOMUSIC_MUSIC_DIR=/path/to/music     # absolute path to your music folder
# PUID=1000
# PGID=1000
```

Start it:

```bash
docker compose up -d --wait
```

Open `http://<host>:38988`, create the admin account, add `/music` under Settings › Library › Folders & scans (the Get started checklist on Home links there), and start listening once the scan finishes.

Everything runs in one container with the database built in; its password is generated on first start. All data lives in `secrets/`, `postgres/`, `data/` and `backups/` inside the deployment folder, created by Docker. The container defaults to `roomusic-server`. You can change the name in `.env`. The app provides AirPlay 2 precision timing on UDP ports 319 and 320.

**Install on your phone's home screen:** on iPhone and iPad, open it in Safari, tap Share and choose "Add to Home Screen" (the home-screen app doesn't share its login with Safari, so sign in once more). On Android, use "Install app" in the Chrome menu. On desktop, click the install button at the right of the Chrome or Edge address bar.

### Connecting a model (optional)

ROOMusic works without a model: playback, scanning, and automatic fill-in from tags and open databases all run as usual. When something has several plausible answers, the program doesn't guess; it leaves it as is until a model is configured.

Model decisions in automatic curation, web search and the steward all use your own model provider. Enter its URL and key under Settings › Agent › Model. Three APIs are supported: OpenAI Chat Completions, OpenAI Responses and Anthropic Messages. These providers are recognized from their URL:

- Cloud: OpenAI, Anthropic, Google Gemini, DeepSeek, OpenRouter, Groq, Mistral, xAI, Moonshot, SiliconFlow, Zhipu, Ollama Cloud
- Local: Ollama, LM Studio, vLLM

Any other service compatible with one of these APIs works too.

### Upgrading

```bash
docker compose pull && docker compose up -d --wait
```

Earlier deployments with separate app and database containers should switch to a single container; the two-container setup will be removed in a future release. See "两容器部署" in the [deployment guide](deploy/production/README.md) (Chinese) for how. Until you switch, they upgrade the same way.

The admin sees the running version next to the logo at the top left; clicking it opens Settings › About. Deployments follow `latest` by default. To pin or downgrade, set `ROOMUSIC_VERSION` in `.env` to a specific version (without the `v`) and run the same command. The database is backed up automatically before schema changes; if a version can't be rolled back automatically, the app refuses to start and the log prints the command to restore the backup.

For ports, reverse proxies, backup and restore, and troubleshooting, see the [deployment guide](deploy/production/README.md) (Chinese).

## Anonymous statistics

By default ROOMusic sends the project one anonymous report a day: version, library size in coarse ranges, and which features are in use. It never includes tracks, file names, accounts or IP addresses. Turn it off under Settings › Anonymous statistics, or set `ROOMUSIC_INSIGHTS_DISABLED=true` in `.env` before the first start to never send anything. The fields are listed in [docs/insights.md](docs/insights.md) (Chinese), and the aggregated results are public at [roomusic.org/stats](https://roomusic.org/stats).

## Contributing

Issues and pull requests are welcome; for larger changes, please open an issue first to describe the problem. Contribution requirements and the contributor license agreement are in [CONTRIBUTING.md](CONTRIBUTING.md) (Chinese). Questions and ideas are welcome in [Discussions](https://github.com/qlqqs/ROOMusic/discussions), in English or Chinese.

The backend is Go, the frontend is React and TypeScript, and the database is PostgreSQL 18. The toolchain is managed by [mise](https://mise.jdx.dev/):

```bash
mise install
cp .env.dev.example .env.dev   # set the local PostgreSQL password
make dev                       # PostgreSQL + Go backend (8080) + Vite (5173)
```

## Acknowledgements

Automatic curation draws on [MusicBrainz](https://musicbrainz.org/), Cover Art Archive, [LRCLIB](https://lrclib.net/), [AcoustID](https://acoustid.org/), Wikidata, Wikimedia Commons, Wikipedia, Fanart.tv and TheAudioDB; audio decoding and conversion use [FFmpeg](https://ffmpeg.org/). Bundled third-party software and data are listed in [THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md).

## Friends

- [LINUX DO](https://linux.do/)

## License

Copyright (C) 2026 qlqqs

ROOMusic is released under the [GNU Affero General Public License v3.0](LICENSE) (AGPL-3.0-only): you are free to use, modify and distribute it. If you distribute a modified version, or offer one to others as a network service, you must publish its source under the same license.
