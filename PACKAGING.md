# Building Helix Tools

Windows: the installer is built on your PC (below). Mac: the app can only be
built on a Mac, so GitHub builds it (see "Mac and GitHub" at the end); the same
GitHub build also makes the Windows installer.

## Windows installer

Everything here runs in PowerShell in the project folder.

## One-time preparation

1. Install NSIS, which builds the installer:

   ```powershell
   winget install NSIS.NSIS
   $env:Path += ";C:\Program Files (x86)\NSIS"   # for this window; or add it to PATH for good
   makensis -VERSION                             # should print v3.x
   ```

2. Let Wails rebuild its generated files from `build/config.yml` (name, version, icon, company):

   ```powershell
   wails3 task common:update:build-assets
   ```

   This rewrites `build/windows/info.json`, `wails.exe.manifest` and `nsis/wails_tools.nsh`.
   It does not touch `build/windows/nsis/project.nsi` (Helix Tools' own installer script).

## Every release

1. Raise the version in three places (they should match):
   `build/config.yml` (`version`), `main.go` (`appVersion`) and both extension manifests
   (`extension/manifest.json`, `extension/manifest.firefox.json`). Then run step 2 above again.

2. Build the installer:

   ```powershell
   wails3 task windows:package
   ```

   The result is `bin\helix-tools-amd64-installer.exe`. It installs for the current user,
   with no administrator prompt, into `%LOCALAPPDATA%\Programs\Helix Tools`, adds Start menu and
   desktop shortcuts, and installs Microsoft's WebView2 if a PC lacks it.

3. Browser extension packages (optional): `.\scripts\package-extension.ps1`
   (add `-SignFirefox` for a Firefox add-on that survives restarts; see the top of that script).

## Windows SmartScreen

The installer is not code-signed, so Windows shows "Windows protected your PC" the first time:
click **More info**, then **Run anyway**. Removing that warning needs a code-signing
certificate; `wails3 task windows:sign:installer` signs with one once you have it.

## What the uninstaller does

It closes Helix Tools, removes the program and its shortcuts, and undoes what the app added
to Windows (Start with Windows, magnet link and .torrent registration, giving magnet links back to
the app that had them before). It asks before deleting the app's own data (settings, download
list, yt-dlp / FFmpeg / Deno / aria2). Downloaded files are never removed.


## Mac and GitHub

`.github/workflows/build.yml` builds on GitHub's computers, for free on a public
or private repository (private ones have a monthly allowance):

- **Mac:** one app for Apple Silicon and Intel Macs (macOS 12 or later), as
  `Helix-Tools-<version>-mac.dmg`.
- **Windows:** the same installer as `wails3 task windows:package`.

Every push to `main`, and **Actions > Build > Run workflow**, puts both under the
run's **Artifacts**. Pushing a tag such as `v0.9.2` also attaches them to a
GitHub release of that name, which is the easiest page to send to friends.

What the Mac build does beyond Wails' own steps:

- `build/darwin/helix-plist.sh` adds magnet links, `.torrent` files and the
  shutdown permission note to `Info.plist` after Wails generates it.
- `build/appicon.icon` is the Helix icon for macOS 26's icon style (it replaces
  the Wails starter icon); older Xcode versions use `icons.icns` from `appicon.png`.
- The app is signed "ad hoc" (no Apple Developer account), so the first time
  it is opened macOS asks for **System Settings > Privacy & Security > Open
  Anyway**. The disk image includes a short note that says so. Signing and
  notarizing with a Developer ID ($99 a year) removes that step:
  `wails3 task darwin:sign:notarize` on a Mac, after `wails3 setup`.

On the Mac, Helix Tools downloads yt-dlp, FFmpeg/ffprobe (Martin Riedl's signed
builds) and Deno itself, each checked against its published SHA-256. aria2, for
torrents, has no ready-made Mac build: Helix Tools finds Homebrew's
(`brew install aria2`) and shows that command in its setup window.
