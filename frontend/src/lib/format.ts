/** rough: whole numbers from 10 up ("55 MB"), for estimates that are not exact anyway. */
export function formatBytes(n: number, rough = false): string {
  if (!Number.isFinite(n) || n < 0) return "unknown";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let v = n;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  const whole = i === 0 || v >= 100 || (rough && v >= 10);
  return `${whole ? v.toFixed(0) : v.toFixed(1)} ${units[i]}`;
}

export function formatSpeed(bytesPerSecond: number): string {
  return bytesPerSecond > 0 ? `${formatBytes(bytesPerSecond)}/s` : "0 B/s";
}

export function formatEta(seconds: number): string {
  if (!seconds || seconds <= 0) return "";
  if (seconds < 60) return `${seconds} s`;
  if (seconds < 3600) {
    const m = Math.floor(seconds / 60);
    const s = seconds % 60;
    return s ? `${m} min ${s} s` : `${m} min`;
  }
  const h = Math.floor(seconds / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  return m ? `${h} h ${m} min` : `${h} h`;
}

export function timeAgo(ms: number): string {
  if (!ms) return "";
  const s = Math.max(0, Math.round((Date.now() - ms) / 1000));
  if (s < 45) return "just now";
  if (s < 3600) return `${Math.round(s / 60)} min ago`;
  if (s < 86400) return `${Math.round(s / 3600)} h ago`;
  return new Date(ms).toLocaleDateString(undefined, { day: "numeric", month: "short" });
}

export function hostOf(url: string): string {
  if (/^magnet:/i.test(url)) return "Magnet link";
  if (/\.torrent$/i.test(url) && !/^https?:/i.test(url)) return baseName(url);
  try {
    return new URL(url).host.replace(/^www\./, "");
  } catch {
    return "";
  }
}

/** Pulls every http(s) link out of pasted text, without duplicates. */
/** Web links and torrent magnet links in pasted text. */
export function extractLinks(text: string): string[] {
  const found = text.split(/\s+/).filter((t) => /^https?:\/\/\S+$/i.test(t) || /^magnet:\?\S*xt=urn:btih:\S+$/i.test(t));
  return [...new Set(found)];
}

export function errorMessage(e: unknown): string {
  if (e instanceof Error) return e.message;
  if (typeof e === "string") return e;
  try {
    return JSON.stringify(e);
  } catch {
    return "Something went wrong";
  }
}

/** 213 -> "3:33", 3725 -> "1:02:05" */
export function formatDuration(totalSeconds: number): string {
  const t = Math.round(totalSeconds);
  if (!t || t < 0) return "";
  const h = Math.floor(t / 3600);
  const m = Math.floor((t % 3600) / 60);
  const s = String(t % 60).padStart(2, "0");
  return h ? `${h}:${String(m).padStart(2, "0")}:${s}` : `${m}:${s}`;
}

/** "that file has no sound" → "That file has no sound." (Go errors start in lower case). */
export function sentence(s: string): string {
  const t = s.trim();
  if (!t) return t;
  const first = t[0].toUpperCase() + t.slice(1);
  return /[.!?…)]$/.test(first) ? first : first + ".";
}

/** The last part of a Windows or Unix path. */
export function baseName(path: string): string {
  return path.split(/[\\/]/).filter(Boolean).pop() ?? path;
}

/** Joins a folder and a file name with the folder's own separator. */
export function joinPath(dir: string, name: string): string {
  const sep = dir.includes("\\") ? "\\" : "/";
  return dir.endsWith(sep) ? dir + name : dir + sep + name;
}
