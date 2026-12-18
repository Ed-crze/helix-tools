import { api } from "./api";
import { baseName, errorMessage, extractLinks, joinPath, sentence } from "./format";
import { modKey } from "./platform";
import {
  DEFAULT_ORDER,
  browserLabel,
  isSignInCode,
  type Category,
  type ConvertFormat,
  type ExtensionSetup,
  type Item,
  type LinkInfo,
  type MediaFile,
  type Settings,
  type ToolStatus,
  type ToolsProgress,
} from "./types";

/** "all" | "unfinished" | "finished" | "cat:Video" ... */
export type Filter = string;

export interface Toast {
  id: number;
  text: string;
  kind: "error" | "info";
}

/** One pasted link in the "new download" popup. */
export interface Entry {
  id: number;
  url: string;
  status: "checking" | "ready" | "error";
  info: LinkInfo | null;
  preset: string; // chosen quality (videos only)
  chosen?: number[]; // torrents: the files to download (indexes)
}

/** One file in the Convert window. */
export interface ConvertEntry {
  id: number;
  path: string;
  status: "checking" | "ready" | "error";
  file: MediaFile | null;
  error: string;
  code: string;
}

export interface UpdateNotice {
  reason: "new" | "failed";
  installed: string;
  latest: string;
}

// ---------------------------------------------------------- remembered bits
const KEYS = {
  preset: "helix.preset",
  setupSkipped: "helix.setupSkipped",
  updateCheck: "helix.updateCheck",
  updateSkip: "helix.updateSkip",
  convert: "helix.convert",
};
const DAY = 24 * 60 * 60 * 1000;

const read = (k: string): string | null => {
  try {
    return localStorage.getItem(k);
  } catch {
    return null;
  }
};
const write = (k: string, v: string) => {
  try {
    localStorage.setItem(k, v);
  } catch {
    /* not remembered, not fatal */
  }
};

function matches(item: Item, filter: Filter): boolean {
  if (filter === "all") return true;
  if (filter === "unfinished") return item.state !== "completed";
  if (filter === "finished") return item.state === "completed";
  if (filter.startsWith("cat:")) return item.category === (filter.slice(4) as Category);
  return true;
}

class DownloadStore {
  items = $state<Item[]>([]);
  filter = $state<Filter>("all");
  query = $state("");
  loaded = $state(false);

  // dialogs
  settingsOpen = $state(false);
  schedulerOpen = $state(false);
  /** seconds left before the computer shuts down after a scheduled run; 0 = none coming */
  shutdownIn = $state(0);
  shutdownError = $state("");
  settings = $state<Settings | null>(null);
  /** id of the download whose Info window is open */
  infoId = $state<string | null>(null);
  /** the "..." menu of one row, positioned in window coordinates */
  menu = $state<{ id: string; x: number; y: number } | null>(null);
  toasts = $state<Toast[]>([]);

  // the "new download" popup
  sheetOpen = $state(false);
  entries = $state<Entry[]>([]);
  starting = $state(false);
  /** quality last chosen for videos, remembered between launches */
  preset = $state<string>(read(KEYS.preset) || "1080");

  // video tools (one-time setup, later update reminders)
  tools = $state<ToolStatus[]>([]);
  toolsBusy = $state(false);
  toolsJob = $state<"install" | "update" | null>(null);
  toolsProgress = $state<ToolsProgress | null>(null);
  setupOpen = $state(false);
  updateNotice = $state<UpdateNotice | null>(null);

  // the Convert window
  convertOpen = $state(false);
  convertEntries = $state<ConvertEntry[]>([]);
  formats = $state<ConvertFormat[]>([]);
  /** chosen format, and the quality last chosen for each format; remembered between launches */
  convertFormat = $state("mp3");
  convertQuality = $state<Record<string, string>>({});
  converting = $state(false);

  // "Add to your browser" steps for the extension
  extensionOpen = $state(false);
  extension = $state<ExtensionSetup | null>(null);

  // YouTube "are you a bot?" checks: a small popup offers the browser sign-in
  signInOpen = $state(false);
  /** the message that caused it, shown at the top of the popup */
  signInWhy = $state("");
  signInBusy = $state(false);

  /** Newest first. */
  sorted = $derived.by(() => [...this.items].sort((a, b) => b.addedAt - a.addedAt));

  visible = $derived.by(() => {
    const q = this.query.trim().toLowerCase();
    return this.sorted.filter(
      (i) => matches(i, this.filter) && (!q || i.fileName.toLowerCase().includes(q) || i.url.toLowerCase().includes(q)),
    );
  });

  counts = $derived.by(() => {
    const byCategory: Record<string, number> = {};
    let finished = 0;
    for (const i of this.items) {
      byCategory[i.category] = (byCategory[i.category] ?? 0) + 1;
      if (i.state === "completed") finished++;
    }
    return { all: this.items.length, finished, unfinished: this.items.length - finished, byCategory };
  });

  activeCount = $derived(this.items.filter((i) => i.state === "downloading" && i.kind !== "convert").length);
  convertingCount = $derived(this.items.filter((i) => i.state === "downloading" && i.kind === "convert").length);
  convertReady = $derived(this.convertEntries.filter((e) => e.status === "ready"));
  queuedCount = $derived(this.items.filter((i) => i.state === "queued").length);
  totalSpeed = $derived(this.items.reduce((sum, i) => sum + (i.state === "downloading" ? i.speed : 0), 0));
  totalDownloaded = $derived(this.items.reduce((sum, i) => sum + (i.kind === "convert" ? 0 : i.downloaded), 0));
  infoItem = $derived(this.items.find((i) => i.id === this.infoId));
  canResumeAny = $derived(this.items.some((i) => i.state === "paused" || i.state === "failed"));
  canPauseAny = $derived(this.items.some((i) => i.state === "downloading" || i.state === "queued"));

  readyEntries = $derived(this.entries.filter((e) => e.status === "ready"));
  checkingCount = $derived(this.entries.filter((e) => e.status === "checking").length);

  private stops: Array<() => void> = [];
  private toastId = 0;
  private entryId = 0;
  private convertId = 0;
  private checking = 0; // links being checked right now
  private waiting: Entry[] = []; // links waiting for a free slot
  private hintedFailures = new Set<string>();

  /** Start listening to live updates and load the saved list. Returns a cleanup function. */
  init(): () => void {
    this.stops.push(api.onUpdate((item) => this.upsert(item)));
    this.stops.push(api.onRemoved((id) => this.drop(id)));
    this.stops.push(api.onToolsProgress((p) => this.onTools(p)));
    this.stops.push(api.onSheetPaste((url) => this.addLinks(url)));
    this.stops.push(api.onSettingsChanged((s) => (this.settings = s)));
    this.stops.push(
      api.onFilesDropped((paths) => {
        // .torrent files are downloads; everything else goes to Convert.
        const torrents = paths.filter((p) => /\.torrent$/i.test(p));
        const media = paths.filter((p) => !/\.torrent$/i.test(p));
        if (torrents.length) this.addFiles(torrents);
        if (media.length) this.openConvert(media);
      }),
    );
    this.stops.push(api.onShutdown(({ seconds, error }) => this.shutdownComing(seconds, error)));
    this.stops.push(api.onLinksOpen((links) => this.openLinks(links)));
    api
      .launchLinks()
      .then((links) => this.openLinks(links))
      .catch(() => {});
    this.stops.push(
      api.onAppOpen(({ reason, detail }) => {
        if (reason === "setup") this.setupOpen = true;
        else if (reason === "sign-in") this.offerSignIn(detail);
      }),
    );
    this.loadConvertChoice();
    // Subscribe first, then load: updates that arrive meanwhile are not lost.
    api
      .list()
      .then((list) => list.forEach((i) => this.upsert(i, true)))
      .catch((e) => this.toast(errorMessage(e), "error"))
      .finally(() => (this.loaded = true));
    api
      .getSettings()
      .then((s) => (this.settings = s))
      .catch(() => {});
    this.firstRunChecks();
    return () => {
      this.stops.forEach((stop) => stop());
      this.stops = [];
    };
  }

  upsert(item: Item, initial = false) {
    const at = this.items.findIndex((i) => i.id === item.id);
    const was = at === -1 ? null : this.items[at].state;
    if (at === -1) this.items.push(item);
    else this.items[at] = item;

    // A video the site refused without a sign-in: offer the fix once per failure.
    if (!initial && item.state === "failed" && was !== "failed" && isSignInCode(item.errorCode)) {
      this.offerSignIn(item.error);
    }

    // A video that failed in a way an update usually fixes: remind once, not on every event.
    if (!initial && item.kind === "video" && item.state === "failed" && was !== "failed" && /updating yt-dlp/i.test(item.error)) {
      if (!this.hintedFailures.has(item.id) && !this.updateNotice) {
        this.hintedFailures.add(item.id);
        this.updateNotice = { reason: "failed", installed: "", latest: "" };
      }
    }
  }

  drop(id: string) {
    this.items = this.items.filter((i) => i.id !== id);
    if (this.infoId === id) this.infoId = null;
    if (this.menu?.id === id) this.menu = null;
  }

  // ------------------------------------------------------- list actions

  private async run(action: () => Promise<unknown>) {
    try {
      await action();
    } catch (e) {
      this.toast(errorMessage(e), "error");
    }
  }

  pause = (id: string) => this.run(() => api.pause(id));
  resume = (id: string) => this.run(() => api.resume(id));
  cancel = (id: string) => this.run(() => api.cancel(id));
  remove = (id: string, deleteFile: boolean) => this.run(() => api.remove(id, deleteFile));
  openFile = (id: string) => this.run(() => api.openFile(id));
  showInFolder = (id: string) => this.run(() => api.showInFolder(id));
  showOriginal = (id: string) => this.run(() => api.showOriginal(id));
  pauseAll = () => this.run(() => api.pauseAll());
  resumeAll = () => this.run(() => api.resumeAll());
  clearCompleted = () => this.run(() => api.clearCompleted());

  /** Copy text to the clipboard and say so. */
  async copy(text: string, what = "Link") {
    try {
      await navigator.clipboard.writeText(text);
      this.toast(`${what} copied`);
    } catch {
      this.toast(`Could not copy. Select the text and press ${modKey}+C.`, "error");
    }
  }

  async saveSettings(s: Settings): Promise<boolean> {
    try {
      this.settings = await api.saveSettings(s);
      return true;
    } catch (e) {
      this.toast(errorMessage(e), "error");
      return false;
    }
  }

  // ------------------------------------------------- "new download" popup

  /** Open the popup. Any links in `text` start being checked in the background right away. */
  openSheet(text = "") {
    this.sheetOpen = true;
    if (text) this.addLinks(text);
  }

  closeSheet() {
    this.sheetOpen = false;
    this.entries = [];
    this.waiting = [];
    this.starting = false;
  }

  /**
   * Check every link in `text` (several at once is fine) in the background. Nothing
   * appears until the first link has been checked; then the popup opens with its
   * details. Returns how many new links were found.
   */
  /** Links Windows handed over: magnet and web links, and .torrent files. */
  openLinks(links: string[]) {
    if (!links?.length) return;
    const files = links.filter((l) => !/^(magnet:|https?:)/i.test(l));
    const web = links.filter((l) => /^(magnet:|https?:)/i.test(l));
    if (web.length) this.addLinks(web.join("\n"));
    if (files.length) this.addFiles(files);
  }

  /** Check .torrent files on this computer (dropped on the window). */
  addFiles(paths: string[]) {
    const known = new Set(this.entries.map((e) => e.url));
    for (const url of paths.filter((p) => !known.has(p))) {
      const entry: Entry = { id: ++this.entryId, url, status: "checking", info: null, preset: "" };
      this.entries.push(entry);
      this.waiting.push(entry);
    }
    this.pump();
  }

  addLinks(text: string): number {
    // The same torrent can arrive twice in different spellings (the extension
    // catches it and the browser also hands it over), so magnets match by hash.
    const known = new Set(this.entries.map((e) => linkKey(e.url)));
    const fresh = extractLinks(text).filter((u) => {
      const key = linkKey(u);
      if (known.has(key)) return false;
      known.add(key);
      return true;
    });
    if (!fresh.length) return 0;
    for (const url of fresh) {
      const entry: Entry = { id: ++this.entryId, url, status: "checking", info: null, preset: this.preset };
      this.entries.push(entry);
      this.waiting.push(entry);
    }
    // A magnet link can take a while (other computers are asked for its file
    // list), so the popup shows its progress straight away.
    if (fresh.some(isMagnet)) this.sheetOpen = true;
    this.pump();
    return fresh.length;
  }

  /** At most three links are checked at the same time. */
  private pump() {
    while (this.checking < 3 && this.waiting.length) {
      const queued = this.waiting.shift()!;
      const entry = this.entries.find((e) => e.id === queued.id); // the reactive copy
      if (!entry) continue; // removed while waiting
      this.checking++;
      this.check(entry).finally(() => {
        this.checking--;
        this.pump();
      });
    }
  }

  private async check(entry: Entry) {
    entry.status = "checking";
    entry.info = null;
    try {
      const info = await api.inspect(entry.url);
      if (!this.entries.some((e) => e.id === entry.id)) return; // closed or removed meanwhile
      entry.info = info;
      if (info.error) {
        entry.status = "error";
      } else {
        entry.status = "ready";
        entry.preset = this.defaultPreset(info);
        if (info.kind === "torrent") entry.chosen = info.files.map((_, i) => i);
        if (info.code === "tools-missing") this.setupOpen = true;
      }
    } catch (e) {
      entry.status = "error";
      entry.info = { ...EMPTY_INFO, url: entry.url, error: errorMessage(e) };
    }
    if (entry.status === "error" && entry.info?.code === "tools-missing") this.setupOpen = true;
    if (entry.status === "error" && isSignInCode(entry.info?.code)) this.offerSignIn(entry.info!.error);
    this.sheetOpen = true; // the check is done: now there is something worth showing
  }

  /** The remembered quality if this video offers it, otherwise the best sensible one. */
  defaultPreset(info: LinkInfo): string {
    if (info.kind !== "video") return "";
    const offered = new Set(info.options.map((o) => o.preset));
    if (offered.has(this.preset)) return this.preset;
    return DEFAULT_ORDER.find((p) => offered.has(p)) ?? info.options[0]?.preset ?? "";
  }

  choose(entry: Entry, preset: string) {
    entry.preset = preset;
    this.preset = preset;
    write(KEYS.preset, preset);
  }

  /** Tick or untick one file of a torrent (at least one stays chosen). */
  toggleFile(entry: Entry, index: number) {
    const now = entry.chosen ?? [];
    if (now.includes(index)) {
      if (now.length > 1) entry.chosen = now.filter((i) => i !== index);
    } else {
      entry.chosen = [...now, index].sort((a, b) => a - b);
    }
  }

  /** Choose every file of a torrent, or only the biggest when all are chosen. */
  toggleAllFiles(entry: Entry) {
    const files = entry.info?.files ?? [];
    if ((entry.chosen?.length ?? 0) < files.length) {
      entry.chosen = files.map((_, i) => i);
    } else {
      let big = 0;
      files.forEach((f, i) => (f.size > files[big].size ? (big = i) : 0));
      entry.chosen = [big];
    }
  }

  removeEntry(id: number) {
    this.entries = this.entries.filter((e) => e.id !== id);
    if (!this.entries.length) this.sheetOpen = false;
  }

  /** Begin downloading every link that was checked successfully. */
  /** Download every ready link now, or (later) put them in the scheduler's queue. */
  async startAll(later = false) {
    if (this.starting) return;
    this.starting = true;
    let queued = 0;
    for (const entry of [...this.readyEntries]) {
      try {
        const preset = entry.info?.kind === "torrent" ? torrentChoice(entry) : entry.preset;
        const item = later ? await api.startLater(entry.info!.token, preset) : await api.start(entry.info!.token, preset);
        if (later) queued++;
        this.upsert(item);
        this.entries = this.entries.filter((e) => e.id !== entry.id);
      } catch (e) {
        entry.status = "error";
        entry.info = { ...(entry.info ?? EMPTY_INFO), error: errorMessage(e), code: "" };
      }
    }
    this.starting = false;
    if (!this.entries.length) this.closeSheet();
    if (queued) {
      const s = this.settings?.schedule;
      const when = s?.enabled ? `starts at ${s.start}` : "waiting for you to start it";
      this.toast(`${queued === 1 ? "1 download" : `${queued} downloads`} ${when}`);
    }
  }

  // ------------------------------------------- scheduler and speed limits

  laterCount = $derived(this.items.filter((i) => i.later).length);

  openWindow = (id: string) => this.run(() => api.openDownloadWindow(id));
  setSpeedLimit = (id: string, bps: number) => this.run(() => api.setSpeedLimit(id, bps));

  async saveSchedule(schedule: Settings["schedule"]) {
    if (!this.settings) return false;
    try {
      this.settings = await api.saveSettings({ ...this.settings, schedule });
      return true;
    } catch (e) {
      this.toast(errorMessage(e), "error");
      return false;
    }
  }

  async setOverallLimit(bps: number) {
    if (!this.settings) return;
    try {
      this.settings = await api.saveSettings({ ...this.settings, speedLimit: bps });
    } catch (e) {
      this.toast(errorMessage(e), "error");
    }
  }

  async startScheduledNow() {
    try {
      const n = await api.startScheduledNow();
      this.toast(n ? `Started ${n === 1 ? "1 download" : `${n} downloads`}` : "Nothing is waiting");
    } catch (e) {
      this.toast(errorMessage(e), "error");
    }
  }

  private shutdownTimer = 0;
  private shutdownComing(seconds: number, error: string) {
    this.shutdownError = error;
    this.shutdownIn = error ? 1 : seconds;
    clearInterval(this.shutdownTimer);
    if (error) return;
    this.shutdownTimer = window.setInterval(() => {
      this.shutdownIn = Math.max(0, this.shutdownIn - 1);
      if (!this.shutdownIn) clearInterval(this.shutdownTimer);
    }, 1000);
  }

  async cancelShutdown() {
    clearInterval(this.shutdownTimer);
    this.shutdownIn = 0;
    if (this.shutdownError) return;
    try {
      await api.cancelShutdown();
      this.toast("Shutdown cancelled");
    } catch (e) {
      this.toast(errorMessage(e), "error");
    }
  }

  // ------------------------------------------------- browser sign-in fix

  offerSignIn(why = "") {
    if (this.setupOpen) return; // tools first; the sign-in question can come after
    this.signInWhy = why;
    this.signInOpen = true;
  }

  /** Use this browser's YouTube sign-in ("" = none), retry what failed for want of it. */
  async useSignIn(browser: string) {
    this.signInBusy = true;
    try {
      const r = await api.useBrowserSignIn(browser);
      this.settings = r.settings;
      this.signInOpen = false;
      if (browser) {
        const what = r.retried === 1 ? "1 download" : `${r.retried} downloads`;
        this.toast(r.retried ? `Retrying ${what} with your ${browserLabel(browser)} sign-in` : `Video downloads will use your ${browserLabel(browser)} sign-in`);
      }
      // links in the popup that hit the same wall are checked again
      for (const entry of this.entries) {
        if (entry.status === "error" && isSignInCode(entry.info?.code)) this.waiting.push(entry);
      }
      this.pump();
    } catch (e) {
      this.toast(errorMessage(e), "error");
    } finally {
      this.signInBusy = false;
    }
  }

  /** Look for the tools again (after one was installed by hand, such as aria2 from Homebrew). */
  async recheckTools() {
    await this.loadTools();
    this.recheckMissingTools();
    if (this.tools.every((t) => t.installed || (!t.auto && !t.manual))) {
      this.setupOpen = false;
      this.toast("Everything is ready");
    } else if (this.tools.some((t) => !t.installed && !t.auto && t.manual)) {
      this.toast("Still not found. Did the command finish in Terminal?", "error");
    }
  }

  /** After the video tools were installed, check again the links and files that were waiting for them. */
  private recheckMissingTools() {
    for (const entry of this.entries) {
      if (entry.status === "error" && entry.info?.code === "tools-missing") {
        this.waiting.push(entry);
      }
    }
    this.pump();
    const files = this.convertEntries.filter((e) => e.code === "tools-missing");
    if (files.length) this.inspectConvert(files);
  }

  // -------------------------------------------------- browser extension

  /** Writes the extension out (so the folder is up to date) and shows the steps. */
  async openExtension() {
    this.extensionOpen = true;
    try {
      this.extension = await api.prepareBrowserExtension();
    } catch (e) {
      this.toast(errorMessage(e), "error");
    }
  }

  showExtensionFolder = (browser: "chrome" | "firefox") => this.run(() => api.showExtensionFolder(browser));

  // ------------------------------------------------------------ convert

  private loadConvertChoice() {
    try {
      const saved = JSON.parse(read(KEYS.convert) || "{}");
      if (typeof saved.format === "string") this.convertFormat = saved.format;
      if (saved.quality && typeof saved.quality === "object") this.convertQuality = saved.quality;
    } catch {
      /* start with the defaults */
    }
  }

  private saveConvertChoice() {
    write(KEYS.convert, JSON.stringify({ format: this.convertFormat, quality: this.convertQuality }));
  }

  /** The format currently chosen, once the list has loaded. */
  get chosenFormat(): ConvertFormat | undefined {
    return this.formats.find((f) => f.id === this.convertFormat) ?? this.formats[0];
  }

  /** The quality chosen for a format: the last one used with it, else its default. */
  qualityFor(f: ConvertFormat): string {
    const q = this.convertQuality[f.id];
    return f.qualities.some((x) => x.id === q) ? q : f.default;
  }

  chooseFormat(id: string) {
    this.convertFormat = id;
    this.saveConvertChoice();
  }

  chooseQuality(format: string, quality: string) {
    this.convertQuality = { ...this.convertQuality, [format]: quality };
    this.saveConvertChoice();
  }

  /** Open the Convert window, adding any files given. */
  openConvert(paths: string[] = []) {
    this.convertOpen = true;
    this.menu = null;
    if (!this.formats.length) {
      api
        .convertFormats()
        .then((f) => (this.formats = f))
        .catch((e) => this.toast(errorMessage(e), "error"));
    }
    this.addConvertFiles(paths);
  }

  /** Convert the file of a finished download. */
  convertItem(item: Item) {
    this.openConvert([joinPath(item.dir, item.fileName)]);
  }

  closeConvert() {
    this.convertOpen = false;
    this.convertEntries = [];
    this.converting = false;
  }

  async chooseConvertFiles() {
    try {
      this.addConvertFiles(await api.pickMediaFiles());
    } catch (e) {
      this.toast(errorMessage(e), "error");
    }
  }

  addConvertFiles(paths: string[]) {
    const known = new Set(this.convertEntries.map((e) => e.path.toLowerCase()));
    const fresh: ConvertEntry[] = [];
    for (const path of paths) {
      if (!path || known.has(path.toLowerCase())) continue;
      known.add(path.toLowerCase());
      fresh.push({ id: ++this.convertId, path, status: "checking", file: null, error: "", code: "" });
    }
    if (!fresh.length) return;
    this.convertEntries.push(...fresh);
    this.inspectConvert(fresh);
  }

  private async inspectConvert(list: ConvertEntry[]) {
    const ids = list.map((e) => e.id);
    for (const e of this.convertEntries) if (ids.includes(e.id)) e.status = "checking";
    let found: MediaFile[] = [];
    try {
      found = await api.inspectFiles(list.map((e) => e.path));
    } catch (err) {
      found = list.map((e) => ({ ...EMPTY_FILE, path: e.path, name: baseName(e.path), error: errorMessage(err) }));
    }
    let missingTools = false;
    ids.forEach((id, n) => {
      const entry = this.convertEntries.find((e) => e.id === id); // the reactive copy
      const f = found[n];
      if (!entry || !f) return;
      entry.file = f;
      entry.error = f.error ? sentence(f.error) : "";
      entry.code = f.code;
      entry.status = f.error ? "error" : "ready";
      if (f.code === "tools-missing") missingTools = true;
    });
    if (missingTools) this.setupOpen = true;
  }

  removeConvertFile(id: number) {
    this.convertEntries = this.convertEntries.filter((e) => e.id !== id);
  }

  /** Whether at least one ready file can become this format (sound for audio formats, a picture for video ones). */
  canMake(f: ConvertFormat): boolean {
    const ready = this.convertReady;
    if (!ready.length) return true;
    return ready.some((e) => (f.audio ? e.file?.hasAudio : e.file?.hasVideo));
  }

  /** Queue every ready file; files that fail stay in the window with the reason. */
  async startConvert() {
    const f = this.chosenFormat;
    if (this.converting || !f) return;
    const ready = this.convertReady.filter((e) => (f.audio ? e.file?.hasAudio : e.file?.hasVideo));
    if (!ready.length) return;
    this.converting = true;
    try {
      const results = await api.convertFiles(
        ready.map((e) => e.path),
        f.id,
        this.qualityFor(f),
      );
      const failed = new Map(results.filter((r) => r.error).map((r) => [r.path, r]));
      const started = results.length - failed.size;
      this.convertEntries = this.convertEntries.filter((e) => !ready.includes(e) || failed.has(e.path));
      for (const e of this.convertEntries) {
        const r = failed.get(e.path);
        if (r) Object.assign(e, { status: "error", error: sentence(r.error), code: r.code });
      }
      if (results.some((r) => r.code === "tools-missing")) this.setupOpen = true;
      if (started) {
        this.filter = "all";
        this.toast(started === 1 ? `Converting to ${f.label}` : `Converting ${started} files to ${f.label}`);
      }
      // Files that failed, or that this format cannot use, stay in the window.
      if (!this.convertEntries.length) this.closeConvert();
    } catch (e) {
      this.toast(errorMessage(e), "error");
    } finally {
      this.converting = false;
    }
  }

  // --------------------------------------------------------- video tools

  async loadTools() {
    try {
      this.tools = await api.videoToolsStatus();
    } catch (e) {
      this.toast(errorMessage(e), "error");
    }
  }

  get toolsReady(): boolean {
    return this.tools.length > 0 && this.tools.filter((t) => t.required).every((t) => t.installed);
  }

  /** On launch: offer the one-time setup if needed, otherwise look for a newer yt-dlp (at most once a day). */
  private async firstRunChecks() {
    await this.loadTools();
    if (this.tools.length === 0) return;
    if (!this.toolsReady) {
      if (read(KEYS.setupSkipped) !== "1") this.setupOpen = true;
      return;
    }
    const last = Number(read(KEYS.updateCheck) || 0);
    if (Date.now() - last < DAY) return;
    write(KEYS.updateCheck, String(Date.now()));
    try {
      const u = await api.checkToolUpdates();
      if (u.outdated && read(KEYS.updateSkip) !== u.latest) {
        this.updateNotice = { reason: "new", installed: u.installed, latest: u.latest };
      }
    } catch {
      /* offline or GitHub unreachable: say nothing */
    }
  }

  skipSetup() {
    write(KEYS.setupSkipped, "1");
    this.setupOpen = false;
  }

  skipUpdateVersion() {
    if (this.updateNotice?.latest) write(KEYS.updateSkip, this.updateNotice.latest);
    this.updateNotice = null;
  }

  async installTools() {
    await this.startToolsJob("install", () => api.installVideoTools());
  }

  async updateYtDlp() {
    await this.startToolsJob("update", () => api.updateYtDlp());
  }

  private async startToolsJob(job: "install" | "update", start: () => Promise<void>) {
    this.toolsBusy = true;
    this.toolsJob = job;
    this.toolsProgress = { tool: "", label: "", stage: "checking", downloaded: 0, total: 0, finished: false, error: "" };
    try {
      await start(); // returns at once; progress arrives as events
    } catch (e) {
      this.toolsBusy = false;
      this.toolsJob = null;
      this.toolsProgress = null;
      this.toast(errorMessage(e), "error");
    }
  }

  private onTools(p: ToolsProgress) {
    this.toolsProgress = p;
    if (!p.finished) return;
    const job = this.toolsJob;
    this.toolsBusy = false;
    this.toolsJob = null;
    if (p.error) {
      this.toast(p.error, "error");
      return;
    }
    this.setupOpen = false;
    this.updateNotice = null;
    this.toast(job === "update" ? "yt-dlp is up to date" : "Video downloads are ready");
    this.loadTools().then(() => this.recheckMissingTools());
  }

  // ------------------------------------------------------------------ ui

  toast(text: string, kind: Toast["kind"] = "info") {
    const id = ++this.toastId;
    this.toasts.push({ id, text, kind });
    setTimeout(() => (this.toasts = this.toasts.filter((t) => t.id !== id)), 5000);
  }
}

const EMPTY_INFO: LinkInfo = {
  url: "",
  token: "",
  kind: "file",
  fileName: "",
  size: -1,
  category: "",
  contentType: "",
  resumable: false,
  title: "",
  uploader: "",
  site: "",
  thumbnail: "",
  durationSec: 0,
  options: [],
  files: [],
  infoHash: "",
  error: "",
  code: "",
};

/** "files:0,2" for the chosen files of a torrent, "" when all are chosen. */
function torrentChoice(e: Entry): string {
  const all = e.info?.files.length ?? 0;
  const chosen = e.chosen ?? [];
  return !chosen.length || chosen.length === all ? "" : "files:" + chosen.join(",");
}

const isMagnet = (s: string) => /^magnet:\?/i.test(s);
/** A magnet link's torrent hash, or the link itself for anything else. */
const linkKey = (s: string) => {
  const hash = isMagnet(s) && /xt=urn:bt(?:ih|mh):([0-9a-z]+)/i.exec(s);
  return hash ? "torrent:" + hash[1].toLowerCase() : s;
};

const EMPTY_FILE: MediaFile = {
  path: "",
  name: "",
  size: 0,
  durationSec: 0,
  hasVideo: false,
  hasAudio: false,
  error: "",
  code: "",
};

export const store = new DownloadStore();
