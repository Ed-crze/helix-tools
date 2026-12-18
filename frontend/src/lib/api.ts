// The ONE place the interface talks to Go. If the generated bindings ever
// land in a different folder, this import is the only line to change.
import { Dialogs, Events } from "@wailsio/runtime";
import { DownloadService } from "../../bindings/changeme";
import { MEDIA_PATTERN, type ConvertFormat, type ConvertResult, type ExtensionSetup, type Item, type SystemStatus, type LinkInfo, type MediaFile, type Settings, type SignInResult, type ToolStatus, type ToolUpdate, type ToolsProgress } from "./types";

export const api = {
  list: () => DownloadService.List() as unknown as Promise<Item[]>,
  /** Check a link in the background: name/size for files, title and qualities for videos. */
  inspect: (url: string) => DownloadService.Inspect(url) as unknown as Promise<LinkInfo>,
  /** Begin downloading a link that was inspected. */
  start: (token: string, preset: string) => DownloadService.Start(token, preset) as unknown as Promise<Item>,
  pause: (id: string) => DownloadService.Pause(id) as unknown as Promise<void>,
  resume: (id: string) => DownloadService.Resume(id) as unknown as Promise<void>,
  cancel: (id: string) => DownloadService.Cancel(id) as unknown as Promise<void>,
  remove: (id: string, deleteFile: boolean) => DownloadService.Remove(id, deleteFile) as unknown as Promise<void>,
  pauseAll: () => DownloadService.PauseAll() as unknown as Promise<void>,
  resumeAll: () => DownloadService.ResumeAll() as unknown as Promise<void>,
  clearCompleted: () => DownloadService.ClearCompleted() as unknown as Promise<void>,
  openFile: (id: string) => DownloadService.OpenFile(id) as unknown as Promise<void>,
  showInFolder: (id: string) => DownloadService.ShowInFolder(id) as unknown as Promise<void>,
  getSettings: () => DownloadService.GetSettings() as unknown as Promise<Settings>,
  saveSettings: (s: Settings) => DownloadService.SaveSettings(s) as unknown as Promise<Settings>,

  videoToolsStatus: () => DownloadService.VideoToolsStatus() as unknown as Promise<ToolStatus[]>,
  installVideoTools: () => DownloadService.InstallVideoTools() as unknown as Promise<void>,
  updateYtDlp: () => DownloadService.UpdateYtDlp() as unknown as Promise<void>,
  checkToolUpdates: () => DownloadService.CheckToolUpdates() as unknown as Promise<ToolUpdate>,
  /** Use a browser's YouTube sign-in ("" = off) and retry videos that failed without it. */
  useBrowserSignIn: (browser: string) => DownloadService.UseBrowserSignIn(browser) as unknown as Promise<SignInResult>,

  // conversions
  convertFormats: () => DownloadService.ConvertFormats() as unknown as Promise<ConvertFormat[]>,
  /** Length and whether each file has picture and sound (files are only read). */
  inspectFiles: (paths: string[]) => DownloadService.InspectFiles(paths) as unknown as Promise<MediaFile[]>,
  convertFiles: (paths: string[], format: string, quality: string) =>
    DownloadService.ConvertFiles(paths, format, quality) as unknown as Promise<ConvertResult[]>,
  showOriginal: (id: string) => DownloadService.ShowOriginal(id) as unknown as Promise<void>,
  /** The system "open" dialog for media files. Resolves to [] when cancelled. */
  async pickMediaFiles(): Promise<string[]> {
    const picked = await Dialogs.OpenFile({
      AllowsMultipleSelection: true,
      Title: "Choose files to convert",
      Filters: [
        { DisplayName: "Video and audio", Pattern: MEDIA_PATTERN },
        { DisplayName: "All files", Pattern: "*.*" },
      ],
    });
    return (Array.isArray(picked) ? picked : picked ? [picked] : []).filter(Boolean);
  },
  // browser extension
  prepareBrowserExtension: () => DownloadService.PrepareBrowserExtension() as unknown as Promise<ExtensionSetup>,
  showExtensionFolder: (browser: "chrome" | "firefox") => DownloadService.ShowExtensionFolder(browser) as unknown as Promise<void>,

  // download later, speed limits, progress windows
  startLater: (token: string, preset: string) => DownloadService.StartLater(token, preset) as unknown as Promise<Item>,
  setSpeedLimit: (id: string, bps: number) => DownloadService.SetSpeedLimit(id, bps) as unknown as Promise<void>,
  startScheduledNow: () => DownloadService.StartScheduledNow() as unknown as Promise<number>,
  openDownloadWindow: (id: string) => DownloadService.OpenDownloadWindow(id) as unknown as Promise<void>,
  cancelShutdown: () => DownloadService.CancelShutdown() as unknown as Promise<void>,
  // Windows: start with Windows, open magnet links and .torrent files
  launchLinks: () => DownloadService.LaunchLinks() as unknown as Promise<string[]>,
  systemStatus: () => DownloadService.SystemStatus() as unknown as Promise<SystemStatus>,
  setStartWithWindows: (on: boolean) => DownloadService.SetStartWithWindows(on) as unknown as Promise<SystemStatus>,
  setOpensTorrents: (on: boolean) => DownloadService.SetOpensTorrents(on) as unknown as Promise<SystemStatus>,
  /** Windows asked the running app to open links (a clicked magnet link, an opened .torrent file). */
  onLinksOpen(cb: (links: string[]) => void): () => void {
    return Events.On("links:open", (ev) => cb(ev.data as unknown as string[]));
  },

  /** A scheduled run finished and the computer will shut down. */
  onShutdown(cb: (n: { seconds: number; error: string }) => void): () => void {
    return Events.On("schedule:shutdown", (ev) => cb(ev.data as unknown as { seconds: number; error: string }));
  },

  /** The browser extension needs the app for something it cannot fix in the page. */
  onAppOpen(cb: (r: { reason: string; detail: string }) => void): () => void {
    return Events.On("app:open", (ev) => cb(ev.data as unknown as { reason: string; detail: string }));
  },
  /** Files were dropped on the window. */
  onFilesDropped(cb: (paths: string[]) => void): () => void {
    return Events.On("files:dropped", (ev) => cb(ev.data as unknown as string[]));
  },

  onSettingsChanged(cb: (s: Settings) => void): () => void {
    return Events.On("settings:changed", (ev) => cb(ev.data as unknown as Settings));
  },
  /** A link was copied somewhere else: open the download popup for it. */
  onSheetPaste(cb: (url: string) => void): () => void {
    return Events.On("sheet:paste", (ev) => cb(ev.data as unknown as string));
  },

  /** Live progress. Returns a function that stops listening. */
  onUpdate(cb: (item: Item) => void): () => void {
    return Events.On("download:update", (ev) => cb(ev.data as unknown as Item));
  },
  onToolsProgress(cb: (p: ToolsProgress) => void): () => void {
    return Events.On("tools:progress", (ev) => cb(ev.data as unknown as ToolsProgress));
  },
  onRemoved(cb: (id: string) => void): () => void {
    return Events.On("download:removed", (ev) => cb(ev.data as unknown as string));
  },
};
