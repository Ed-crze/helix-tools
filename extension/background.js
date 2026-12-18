// Helix Tools browser extension: hands downloads, links and videos to the
// Helix Tools app on this computer. Works in Chrome, Edge, Brave, Opera,
// Vivaldi and Firefox. Nothing is sent anywhere else.

const ext = globalThis.browser ?? globalThis.chrome;

const PORTS = [47621, 47622, 47623, 47624, 47625];
const DEFAULTS = { catchDownloads: true, videoButton: true };

// File types worth handing to a download manager, like IDM's list.
const CATCH_EXT = new Set(
  (
    "3gp 7z aac ace aif aiff apk arj asf avi bin bz2 cab deb dmg exe flac flv gz gzip img iso jar " +
    "lz lzh m2ts m4a m4b m4v mkv mov mp3 mp4 mpa mpe mpeg mpg msi msix msu ogg ogv opus pdf pkg ppt pptx " +
    "qt r00 r01 ra rar rm rmvb rpm sit sitx tar tgz ts vob wav webm wma wmv xz z zip zst doc docx xls xlsx epub torrent"
  ).split(" "),
);
const CATCH_MIME = /^(video|audio)\/|^application\/(zip|x-zip|x-7z|x-rar|vnd\.rar|x-msdownload|x-msi|x-iso9660|octet-stream|pdf|x-tar|gzip|x-gzip|x-bzip2|vnd\.android|x-apple-diskimage|vnd\.microsoft\.portable-executable)/i;

let base = null; // "http://127.0.0.1:47621" once found

// ------------------------------------------------------------ the app

async function settings() {
  try {
    return { ...DEFAULTS, ...(await ext.storage.local.get(DEFAULTS)) };
  } catch {
    return { ...DEFAULTS };
  }
}

async function ping(port) {
  try {
    const r = await fetch(`http://127.0.0.1:${port}/v1/ping`, { signal: AbortSignal.timeout(700), cache: "no-store" });
    if (!r.ok) return null;
    const j = await r.json();
    return j && j.app === "Helix Tools" ? { port, version: j.version || "" } : null;
  } catch {
    return null;
  }
}

/** Finds the running app. Returns its address, or null when it is not running. */
async function findApp() {
  if (base) {
    const port = Number(new URL(base).port);
    if (await ping(port)) return base;
  }
  const found = (await Promise.all(PORTS.map(ping))).find(Boolean);
  base = found ? `http://127.0.0.1:${found.port}` : null;
  return base;
}

async function cookiesFor(url) {
  try {
    const list = await ext.cookies.getAll({ url });
    return list.map((c) => `${c.name}=${c.value}`).join("; ");
  } catch {
    return ""; // no permission for that site: the download may still work
  }
}

/**
 * Sends one link to the app. Returns true when the app took it.
 * source: "download" (caught), "link", "media", "page" or "video".
 */
async function send(url, { referrer = "", fileName = "", source = "link" } = {}) {
  const magnet = /^magnet:\?/i.test(url);
  if (!/^https?:/i.test(url) && !magnet) return false;
  const at = await findApp();
  if (!at) return false;
  const body = {
    url,
    referrer: /^https?:/i.test(referrer) ? referrer : "",
    fileName,
    source,
    cookies: magnet ? "" : await cookiesFor(url),
    userAgent: navigator.userAgent,
  };
  try {
    const r = await fetch(`${at}/v1/offer`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
      signal: AbortSignal.timeout(3000),
    });
    return r.ok;
  } catch {
    base = null; // closed meanwhile; look again next time
    return false;
  }
}

/**
 * Calls the app and returns its JSON answer, or { error, code: "not-running" }
 * when it is not open.
 */
async function call(path, body, timeoutMs) {
  const at = await findApp();
  if (!at) return { error: "Open Helix Tools first, then try again.", code: "not-running" };
  try {
    const r = await fetch(`${at}${path}`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
      signal: AbortSignal.timeout(timeoutMs),
    });
    const j = await r.json().catch(() => ({}));
    if (!r.ok && !j.error) j.error = `Helix Tools said no (${r.status})`;
    return j;
  } catch (e) {
    base = null;
    return e?.name === "TimeoutError"
      ? { error: "That took too long. Try again." }
      : { error: "Open Helix Tools first, then try again.", code: "not-running" };
  }
}

/** Asks the app which qualities a link has (the window stays where it is). */
async function inspect(url, referrer) {
  return call(
    "/v1/inspect",
    {
      url,
      referrer: /^https?:/i.test(referrer) ? referrer : "",
      source: "video",
      cookies: await cookiesFor(url),
      userAgent: navigator.userAgent,
    },
    130_000,
  );
}

// ------------------------------------------------------- catching downloads

function extensionOf(s) {
  try {
    const path = new URL(s).pathname;
    const name = decodeURIComponent(path.split("/").pop() || "");
    const dot = name.lastIndexOf(".");
    return dot > 0 ? name.slice(dot + 1).toLowerCase() : "";
  } catch {
    const dot = s.lastIndexOf(".");
    return dot > 0 ? s.slice(dot + 1).toLowerCase() : "";
  }
}

function worthCatching(item) {
  const url = item.finalUrl || item.url || "";
  if (!/^https?:/i.test(url)) return false; // blob:, data: and file downloads only the browser can do
  if (item.byExtensionId) return false; // started by another extension
  const fromName = item.filename ? extensionOf("x://x/" + item.filename.split(/[\\/]/).pop()) : "";
  const kind = fromName || extensionOf(url);
  if (kind && CATCH_EXT.has(kind)) return true;
  if (kind && !CATCH_EXT.has(kind) && kind.length <= 5) return false; // a type we leave to the browser
  return CATCH_MIME.test(item.mime || "");
}

ext.downloads.onCreated.addListener(async (item) => {
  const url = item.finalUrl || item.url || "";
  if (!(await settings()).catchDownloads || !worthCatching(item)) return;

  // Hold the browser's copy while asking the app; give it back if the app is not running.
  try {
    await ext.downloads.pause(item.id);
  } catch {
    /* already finished or not pausable: carry on */
  }
  const taken = await send(url, {
    referrer: item.referrer || "",
    fileName: item.filename ? item.filename.split(/[\\/]/).pop() : "",
    source: "download",
  });
  if (taken) {
    try {
      await ext.downloads.cancel(item.id);
      await ext.downloads.erase({ id: item.id });
    } catch {
      /* finished before we could stop it */
    }
  } else {
    try {
      await ext.downloads.resume(item.id);
    } catch {
      /* not paused */
    }
  }
});

// ------------------------------------------------------- right-click menu

const menus = ext.contextMenus ?? ext.menus;

// Menus are kept by the browser, so they are made once, when installed or updated.
ext.runtime.onInstalled.addListener(() => {
  menus.create({ id: "hx-link", title: "Download link with Helix Tools", contexts: ["link"] });
  menus.create({ id: "hx-media", title: "Download this with Helix Tools", contexts: ["video", "audio"] });
  menus.create({ id: "hx-page", title: "Download video on this page", contexts: ["page"] });
});

menus.onClicked.addListener(async (info, tab) => {
  const page = info.pageUrl || tab?.url || "";
  let ok = false;
  if (info.menuItemId === "hx-link") ok = await send(info.linkUrl, { referrer: page, source: "link" });
  else if (info.menuItemId === "hx-media") {
    // Streamed videos (blob:) can only be found from the page itself.
    const direct = /^https?:/i.test(info.srcUrl || "") ? info.srcUrl : "";
    ok = await send(direct || page, { referrer: page, source: direct ? "media" : "page" });
  } else if (info.menuItemId === "hx-page") ok = await send(page, { source: "page" });
  if (!ok) notRunning(tab);
});

/** Tell the user, on the page, that the app needs to be open. */
function notRunning(tab) {
  if (tab?.id == null) return;
  Promise.resolve(ext.tabs.sendMessage(tab.id, { type: "hx-toast", text: "Open Helix Tools first, then try again." }, { frameId: 0 })).catch(() => {});
}

// ------------------------------------------------- messages from the page

ext.runtime.onMessage.addListener((msg, sender, reply) => {
  (async () => {
    switch (msg?.type) {
      case "hx-offer": {
        const ok = await send(msg.url, { referrer: msg.referrer || sender.tab?.url || "", source: msg.source || "video" });
        reply({ ok });
        break;
      }
      case "hx-inspect": {
        let info = await inspect(msg.url, msg.referrer || sender.tab?.url || "");
        // A player embedded in another site: if its own address is not one
        // the app understands, try the page it is shown on.
        const page = sender.tab?.url || "";
        if (info.error && !info.code && msg.frame && /^https?:/i.test(page) && page !== msg.url) {
          const again = await inspect(page, page);
          if (!again.error) info = again;
        }
        reply(info);
        break;
      }
      case "hx-start":
        reply(await call("/v1/start", { token: msg.token, preset: msg.preset || "" }, 10_000));
        break;
      case "hx-open":
        reply(await call("/v1/open", { reason: msg.reason || "", detail: msg.detail || "" }, 5_000));
        break;
      case "hx-status": {
        const at = await findApp();
        const info = at ? await ping(Number(new URL(at).port)) : null;
        reply({ running: !!at, version: info?.version || "" });
        break;
      }
      default:
        reply({ ok: false });
    }
  })();
  return true; // the reply comes later
});
