import { isMac } from "./platform";
import type { IconName } from "./icons";

export type State = "queued" | "downloading" | "paused" | "completed" | "failed" | "canceled";
export type Category = "Video" | "Music" | "Images" | "Documents" | "Compressed" | "Programs" | "Other";

/** One download, exactly as the Go side sends it. */
export interface Item {
  id: string;
  url: string;
  fileName: string;
  category: Category | string;
  dir: string;
  size: number; // -1 when unknown
  downloaded: number;
  speed: number; // bytes per second
  etaSeconds: number;
  state: State;
  error: string;
  /** "sign-in" or "cookies": a problem the browser sign-in popup can fix */
  errorCode: string;
  connections: number;
  resumable: boolean;
  addedAt: number; // unix ms
  completedAt: number; // unix ms, 0 if not finished
  // video downloads (YouTube and similar)
  kind: "file" | "video" | "convert" | "torrent";
  title: string;
  thumbnail: string;
  preset: string;
  site: string;
  phase: string; // "Merging video and audio…" while FFmpeg works
  // conversions
  source: string; // the original file
  format: string; // mp3, m4a, mp4…
  quality: string; // high, standard, small, same, smaller, smallest, or ""
  progress: number; // 0 to 1
  speedX: number; // 2.5 = two and a half times faster than playback
  speedLimit: number; // this download's own limit, bytes per second; 0 = none
  later: boolean; // waiting for the scheduler
  segments: string; // '0'…'9' per slice of the file: which parts have arrived
  fileCount: number; // torrents: files inside
  chosen: number; // torrents: files being downloaded (0 = all)
  seeds: number; // torrents: connected computers that have everything
}

/** A format files can be converted to. */
export interface ConvertFormat {
  id: string;
  label: string;
  ext: string;
  audio: boolean; // the result is sound only
  note: string;
  qualities: { id: string; label: string }[];
  default: string;
}

/** A file chosen in the Convert window, after Go has looked inside it. */
export interface MediaFile {
  path: string;
  name: string;
  size: number;
  durationSec: number;
  hasVideo: boolean;
  hasAudio: boolean;
  error: string;
  /** "tools-missing": FFmpeg is not set up yet */
  code: string;
}

export interface ConvertResult {
  path: string;
  id: string;
  error: string;
  code: string;
}

/** File types the Convert window's "Choose files" dialog shows. */
export const MEDIA_PATTERN =
  "*.mp4;*.mkv;*.webm;*.mov;*.avi;*.wmv;*.flv;*.m4v;*.3gp;*.ts;*.mpg;*.mpeg;*.mp3;*.m4a;*.aac;*.opus;*.ogg;*.oga;*.wav;*.flac;*.wma;*.aiff;*.aif;*.amr"

/** One quality offered for a video, with its estimated size. */
export interface LinkOption {
  preset: string; // best | 1080 | 720 | 480 | 360 | mp3 | m4a
  label: string; // "1080p", "MP3"
  detail: string; // "MP4", "Audio only"
  size: number; // estimated bytes, 0 when unknown
  audio: boolean;
}

/** What the "new download" popup learns about a pasted link, in the background. */
export interface LinkInfo {
  url: string;
  token: string;
  kind: "file" | "video" | "torrent";
  fileName: string;
  size: number; // -1 when unknown
  category: string;
  contentType: string;
  resumable: boolean;
  title: string;
  uploader: string;
  site: string;
  thumbnail: string;
  durationSec: number;
  options: LinkOption[];
  /** torrents: the files inside */
  files: { path: string; size: number }[];
  infoHash: string;
  error: string;
  /** "tools-missing": the one-time video setup has not been done yet */
  code: string;
}

export interface ToolUpdate {
  outdated: boolean;
  installed: string;
  latest: string;
}

export interface ToolStatus {
  tool: string;
  label: string;
  purpose: string;
  installed: boolean;
  version: string;
  source: string; // "app" | "system"
  required: boolean;
  auto: boolean; // Helix Tools can download and install it
  manual: string; // otherwise, the command that installs it ("brew install aria2")
}

export interface ToolsProgress {
  tool: string;
  label: string;
  stage: "checking" | "downloading" | "verifying" | "installing" | "done" | "error";
  downloaded: number;
  total: number;
  finished: boolean;
  error: string;
}

const PRESET_NAMES: Record<string, string> = { best: "Best", mp3: "MP3", m4a: "M4A" };

export function presetLabel(id: string): string {
  return PRESET_NAMES[id] ?? `${id}p`;
}

export const isAudioPreset = (id: string) => id === "mp3" || id === "m4a";

/** Quality order used to pick a sensible default. */
export const DEFAULT_ORDER = ["1080", "720", "480", "360", "best", "mp3", "m4a"];

export interface Settings {
  maxActive: number;
  connections: number;
  baseDir: string;
  /** browser whose YouTube sign-in video downloads use; "" = none */
  signIn: string;
  /** copied links that open the download popup: "media" (default), "all" or "off" */
  watchLinks: string;
  /** all downloads together, bytes per second; 0 = no limit */
  speedLimit: number;
  /** open a progress window for each new download */
  windows: boolean;
  schedule: Schedule;
}

/** When the "Download later" queue starts and stops. */
export interface Schedule {
  enabled: boolean;
  start: string; // "HH:MM"
  stop: string; // "HH:MM" or "" to run until done
  days: number[]; // 0 = Sunday … 6 = Saturday; empty = every day
  whenDone: string; // "" or "shutdown"
}

const KB = 1024;
/** Speed limits offered in Settings and in a download's window (bytes per second). */
export const SPEED_LIMITS = [0, 128 * KB, 256 * KB, 512 * KB, KB * KB, 2 * KB * KB, 5 * KB * KB, 10 * KB * KB];

export function speedLimitLabel(bps: number): string {
  if (!bps) return "No limit";
  return bps >= KB * KB ? `${+(bps / (KB * KB)).toFixed(1)} MB/s` : `${Math.round(bps / KB)} KB/s`;
}


export interface SignInResult {
  settings: Settings;
  retried: number;
}

/**
 * Browsers yt-dlp can read a sign-in from. Firefox first: it works reliably on
 * both systems. On Windows the Chromium browsers lock or protect their sign-in;
 * on a Mac they ask for the Keychain password once, and Safari's needs Full
 * Disk Access for Helix Tools.
 */
export const BROWSERS: readonly { id: string; label: string; note: string }[] = isMac
  ? [
      { id: "firefox", label: "Firefox", note: "Works best" },
      { id: "safari", label: "Safari", note: "Needs Full Disk Access" },
      { id: "chrome", label: "Chrome", note: "Asks for your Mac password" },
      { id: "edge", label: "Edge", note: "Asks for your Mac password" },
      { id: "brave", label: "Brave", note: "Asks for your Mac password" },
      { id: "opera", label: "Opera", note: "Asks for your Mac password" },
      { id: "vivaldi", label: "Vivaldi", note: "Asks for your Mac password" },
    ]
  : [
      { id: "firefox", label: "Firefox", note: "Works best" },
      { id: "chrome", label: "Chrome", note: "Often blocked" },
      { id: "edge", label: "Edge", note: "Close it first" },
      { id: "brave", label: "Brave", note: "Close it first" },
      { id: "opera", label: "Opera", note: "Close it first" },
      { id: "vivaldi", label: "Vivaldi", note: "Close it first" },
    ];

export const browserLabel = (id: string) => BROWSERS.find((b) => b.id === id)?.label ?? id;

export const isSignInCode = (code: string | undefined) => code === "sign-in" || code === "cookies";

export interface CategoryMeta {
  name: Category;
  icon: IconName;
  color: string;
}

export const CATEGORIES: CategoryMeta[] = [
  { name: "Video", icon: "video", color: "#fb7185" },
  { name: "Music", icon: "music", color: "#f472b6" },
  { name: "Images", icon: "image", color: "#60a5fa" },
  { name: "Documents", icon: "document", color: "#fbbf24" },
  { name: "Compressed", icon: "archive", color: "#34d399" },
  { name: "Programs", icon: "apps", color: "#22d3ee" },
  { name: "Other", icon: "file", color: "#94a3b8" },
];

const OTHER = CATEGORIES[CATEGORIES.length - 1];

export function categoryMeta(name: string): CategoryMeta {
  return CATEGORIES.find((c) => c.name === name) ?? OTHER;
}

/** Where the browser extension was written, for the "Add to your browser" steps. */
export interface ExtensionSetup {
  chrome: string; // folder for Chrome, Edge, Brave, Opera and Vivaldi
  firefox: string; // folder whose manifest.json Firefox loads
  seen: boolean; // an extension has talked to the app since it started
}

/** How Helix Tools is connected to Windows or macOS. */
export interface SystemStatus {
  supported: boolean; // Windows and macOS
  startWithWindows: boolean; // starts at sign-in (Windows) or login (macOS)
  opensTorrents: boolean; // magnet links and .torrent files open in Helix Tools
}
