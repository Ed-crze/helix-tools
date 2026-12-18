# Helix Tools

A fast download manager for **Windows** and **macOS** that runs entirely on your
computer, in the spirit of IDM:

- **Downloads** split into many parallel connections, with pause, resume,
  speed limits, a scheduler and shutdown when the queue is done.
- **Videos** from YouTube and thousands of other sites (yt-dlp, FFmpeg, Deno),
  in the quality you pick: MP4, MP3 or M4A.
- **Torrents and magnet links** (aria2), with a choice of files.
- **Converting** audio and video between common formats (FFmpeg).
- **Browser extension** for Chrome, Edge, Brave, Opera, Vivaldi and Firefox:
  catches downloads, adds a Download button to videos, sends magnet links
  (including sites such as ext.to that fetch them from script).
- **Runs in the background** from the tray (Windows) or menu bar (Mac). Copying
  a link anywhere opens the download popup, and notifications say when
  something finishes.
- Four dark themes: Burgundy, Glacier, Silver and Black.

Built with [Wails 3](https://v3.wails.io) (Go) and Svelte 5.

## Download

Ready-made installers are on the **Releases** page (when a version has been
tagged) or under **Actions > Build > (latest run) > Artifacts**:

| System | File |
| --- | --- |
| Windows 10/11 (64-bit) | `helix-tools-amd64-installer.exe` |
| macOS 12 or later (Apple Silicon and Intel) | `Helix-Tools-<version>-mac.dmg` |

**Windows:** run the installer. If SmartScreen says "Windows protected your PC",
click **More info**, then **Run anyway** (the installer is not code-signed).

**Mac:** open the `.dmg` and drag Helix Tools into Applications. The first time,
macOS blocks it because it isn't registered with Apple: open
**System Settings > Privacy & Security** and click **Open Anyway**. That's only
needed once.

On first start Helix Tools offers a one-time setup that downloads yt-dlp, FFmpeg
and Deno (each checked against its published SHA-256 checksum). On Windows it
also installs aria2 for torrents; on a Mac, install it with
[Homebrew](https://brew.sh): `brew install aria2`.

## Browser extension

In Helix Tools: **Settings > Browser extension > Add to browser**, then follow
the steps shown (Chrome-family browsers: "Load unpacked"; Firefox: about:debugging,
or a signed add-on made with `scripts/package-extension.ps1 -SignFirefox`).

## Building

### Everything at once, on GitHub

`.github/workflows/build.yml` builds the Mac `.dmg` (one universal app) and the
Windows installer on GitHub's machines:

- Every push to `main`, or **Actions > Build > Run workflow**: both files appear
  under the run's **Artifacts**.
- Pushing a version tag makes a release with both files attached:
  ```
  git tag v0.10.0
  git push origin v0.10.0
  ```

A Mac app can only be built on a Mac, so this is the way to get the Mac version
from a Windows PC.

### Windows installer on your own PC

Needs [Go 1.26+](https://go.dev/dl/), [Node.js 22+](https://nodejs.org), the
Wails tool and NSIS:

```powershell
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
winget install NSIS.NSIS --source winget
$env:Path += ";C:\Program Files (x86)\NSIS"

cd helix-tools
wails3 task common:update:build-assets
wails3 task windows:package
```

The installer is `bin\helix-tools-amd64-installer.exe`. For development with
live reload: `wails3 dev`.

### Mac app on a Mac

```bash
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
wails3 task common:update:build-assets
bash build/darwin/helix-plist.sh build/darwin/Info.plist
wails3 task darwin:package:universal
```

More detail, including versions, signing and what the Mac build adds, is in
[PACKAGING.md](PACKAGING.md).

## Project layout

| Path | What it is |
| --- | --- |
| `main.go`, `tray.go`, `*service.go` | The app: window, tray/menu bar, services the interface calls |
| `internal/engine` | Segmented downloader (parallel connections, resume, speed limits) |
| `internal/manager` | Download list, queue, scheduler, conversions, torrents |
| `internal/video` | yt-dlp: qualities, downloads, plain-language errors |
| `internal/torrent` | aria2 over JSON-RPC, magnet and .torrent parsing |
| `internal/convert` | FFmpeg conversions |
| `internal/tools` | Downloads and verifies yt-dlp, FFmpeg, Deno, aria2 |
| `internal/bridge` | Local server the browser extension talks to |
| `internal/system` | Start at sign-in/login, magnet and .torrent handling (Windows registry, macOS Launch Services) |
| `internal/power`, `internal/proc`, `internal/shell`, `internal/desktop`, `internal/linkwatch` | Shutdown, helper processes, Explorer/Finder, clipboard watching |
| `frontend/` | Svelte 5 interface |
| `extension/` | Browser extension (Chrome and Firefox manifests) |
| `build/` | Icons, Wails config, Windows installer script, Mac build helpers |

## Tests

```bash
go test ./internal/...
```

Tests that need yt-dlp, FFmpeg or aria2 skip themselves when those aren't installed.

## License

© 2026 Edwin.
