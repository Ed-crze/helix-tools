// The Download button on videos, like IDM's. Clicking it checks the video in
// the background and shows its qualities right here in the page; choosing one
// starts the download in Helix Tools at once, without leaving the browser.
// Everything lives in a closed shadow root, so the page's styles cannot change
// it and it cannot change the page.
(() => {
  if (document.documentElement.querySelector("helix-tools-ui")) return;
  // Runs in embedded players too (YouTube or Vimeo videos inside other sites).
  const inFrame = window.top !== window;
  const ext = globalThis.browser ?? globalThis.chrome;

  const MIN_W = 200; // smaller videos are previews, icons or ads
  const MIN_H = 110;
  const CACHE_MS = 10 * 60 * 1000; // the app keeps a check for 15 minutes

  let enabled = true;
  ext.storage.local
    .get({ videoButton: true })
    .then((v) => (enabled = v.videoButton !== false))
    .catch(() => {});
  ext.storage.onChanged.addListener((changes) => {
    if (changes.videoButton) {
      enabled = changes.videoButton.newValue !== false;
      if (!enabled) close(true);
    }
  });

  const host = document.createElement("helix-tools-ui");
  const root = host.attachShadow({ mode: "closed" });
  root.innerHTML = `
    <style>
      :host { all: initial; }
      * { box-sizing: border-box; margin: 0; }
      .dl, .panel, .toast {
        position: fixed;
        z-index: 2147483647;
        font: 500 12px/1.35 "Inter", "Segoe UI Variable Text", "Segoe UI", system-ui, sans-serif;
        letter-spacing: -0.005em;
        color: #fff;
        border: 1px solid rgba(255, 255, 255, 0.14);
        box-shadow: 0 10px 30px rgba(0, 0, 0, 0.45);
      }
      button { font: inherit; color: inherit; border: 0; background: none; cursor: pointer; }
      button:focus-visible { outline: 2px solid #fff; outline-offset: 2px; }

      .dl {
        display: inline-flex;
        align-items: center;
        gap: 7px;
        height: 30px;
        padding: 0 12px 0 6px;
        border-radius: 999px;
        background: rgba(17, 17, 17, 0.92);
        -webkit-backdrop-filter: blur(8px);
        backdrop-filter: blur(8px);
        font-weight: 600;
        opacity: 0;
        transform: translateY(-4px);
        transition: opacity 0.15s, transform 0.15s, background 0.15s;
        pointer-events: none;
      }
      .dl.on { opacity: 1; transform: none; pointer-events: auto; }
      .dl:hover, .dl.open { background: #000; }
      .ico {
        display: grid;
        place-items: center;
        width: 20px;
        height: 20px;
        border-radius: 50%;
        background: #fff;
        color: #111;
      }

      .panel {
        width: 300px;
        display: flex;
        flex-direction: column;
        gap: 10px;
        padding: 12px;
        border-radius: 18px;
        background: #171717;
        overflow: hidden;
        opacity: 0;
        transform: translateY(-6px);
        transition: opacity 0.15s, transform 0.15s;
        pointer-events: none;
      }
      .panel.on { opacity: 1; transform: none; pointer-events: auto; }
      .head { display: flex; align-items: flex-start; gap: 10px; min-width: 0; }
      .thumb {
        position: relative;
        flex: none;
        width: 76px;
        height: 43px;
        border-radius: 9px;
        background: #383838;
        overflow: hidden;
        display: grid;
        place-items: center;
        color: #b6b6b6;
      }
      .thumb img { width: 100%; height: 100%; object-fit: cover; display: block; }
      .dur {
        position: absolute;
        right: 3px;
        bottom: 3px;
        padding: 0 4px;
        border-radius: 4px;
        background: rgba(0, 0, 0, 0.75);
        font-size: 10px;
        font-weight: 600;
        line-height: 15px;
        font-variant-numeric: tabular-nums;
      }
      .meta { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 2px; }
      .title {
        font-size: 12.5px;
        font-weight: 650;
        display: -webkit-box;
        -webkit-line-clamp: 2;
        line-clamp: 2;
        -webkit-box-orient: vertical;
        overflow: hidden;
        overflow-wrap: anywhere;
      }
      .sub { color: #8d8d8d; font-size: 11px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
      .x {
        flex: none;
        display: grid;
        place-items: center;
        width: 24px;
        height: 24px;
        margin: -3px -3px 0 0;
        border-radius: 8px;
        color: #b6b6b6;
      }
      .x:hover { background: #262626; color: #fff; }

      .opts { display: flex; flex-direction: column; gap: 2px; max-height: 260px; overflow-y: auto; }
      .opt {
        display: grid;
        grid-template-columns: 56px 1fr auto;
        align-items: center;
        gap: 8px;
        height: 34px;
        padding: 0 10px;
        border-radius: 10px;
        background: #262626;
        text-align: left;
        transition: background 0.12s;
      }
      .opt + .opt { margin-top: 2px; }
      .opt:hover { background: #fff; color: #000; }
      .opt:hover .od, .opt:hover .os { color: #3a3a3a; }
      .opt:disabled { cursor: default; }
      .ol { font-weight: 700; }
      .od { color: #8d8d8d; }
      .os { color: #b6b6b6; font-variant-numeric: tabular-nums; }
      .opt.busy { background: #383838; color: #fff; }

      .sk { background: #262626; border-radius: 10px; height: 34px; animation: breathe 1.2s ease-in-out infinite; }
      .sk.t { height: 12px; width: 80%; border-radius: 6px; }
      .sk.t2 { height: 10px; width: 45%; border-radius: 5px; }
      @keyframes breathe { 50% { opacity: 0.45; } }
      .spin {
        width: 14px;
        height: 14px;
        border-radius: 50%;
        border: 2px solid #3b3b3b;
        border-top-color: #fff;
        animation: turn 0.8s linear infinite;
      }
      @keyframes turn { to { transform: rotate(360deg); } }

      .msg { display: flex; gap: 10px; align-items: flex-start; }
      .badge {
        flex: none;
        display: grid;
        place-items: center;
        width: 30px;
        height: 30px;
        border-radius: 50%;
      }
      .badge.ok { background: #4cc26b; color: #062410; }
      .badge.err { background: #3a1a1e; color: #ff7384; }
      .msg p { color: #b6b6b6; font-size: 11.5px; }
      .msg strong { display: block; color: #fff; font-size: 12.5px; font-weight: 650; margin-bottom: 2px; }
      .act {
        align-self: flex-end;
        height: 30px;
        padding: 0 14px;
        border-radius: 999px;
        background: #fff;
        color: #000;
        font-weight: 650;
      }
      .act:hover { opacity: 0.88; }
      .foot { color: #8d8d8d; font-size: 10.5px; text-align: center; }

      .toast {
        right: 18px;
        bottom: 18px;
        max-width: 320px;
        padding: 11px 14px;
        border-radius: 14px;
        background: rgba(17, 17, 17, 0.94);
        opacity: 0;
        transform: translateY(6px);
        transition: opacity 0.2s, transform 0.2s;
        pointer-events: none;
      }
      .toast.on { opacity: 1; transform: none; }
    </style>
    <button class="dl" type="button" title="Download with Helix Tools" aria-haspopup="dialog" aria-expanded="false">
      <span class="ico"><svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round"><path d="M12 4v12M6.5 11 12 16.5 17.5 11M5 20h14"/></svg></span>
      <span>Download</span>
    </button>
    <div class="panel" role="dialog" aria-label="Download with Helix Tools"></div>
    <div class="toast" role="status"></div>`;
  const btn = root.querySelector(".dl");
  const panel = root.querySelector(".panel");
  const toastEl = root.querySelector(".toast");

  const ICON = {
    x: '<svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"><path d="M6 6l12 12M18 6L6 18"/></svg>',
    ok: '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.8" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12l5 5 9-10"/></svg>',
    alert: '<svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round"><path d="M12 7v6M12 16.5v.5"/></svg>',
    play: '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linejoin="round"><rect x="3" y="5" width="18" height="14" rx="2"/><path d="M10 9.5v5l4.5-2.5z"/></svg>',
    file: '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linejoin="round"><path d="M7 3h7l5 5v13H7z"/><path d="M14 3v5h5"/></svg>',
  };

  let video = null; // the video the button belongs to
  let hideTimer = 0;
  let isOpen = false;
  let link = null; // { url, source } being shown in the panel
  const cache = new Map(); // url → { at, info }

  // ------------------------------------------------------------ helpers

  const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);

  function bytes(n, rough) {
    if (!(n > 0)) return rough ? "size unknown" : "";
    const u = ["B", "KB", "MB", "GB", "TB"];
    let i = 0;
    while (n >= 1024 && i < u.length - 1) {
      n /= 1024;
      i++;
    }
    const v = n >= 10 || i === 0 ? Math.round(n) : n.toFixed(1);
    return (rough ? "~" : "") + v + " " + u[i];
  }

  function duration(s) {
    if (!(s > 0)) return "";
    s = Math.round(s);
    const h = Math.floor(s / 3600);
    const m = Math.floor((s % 3600) / 60);
    const sec = String(s % 60).padStart(2, "0");
    return h ? `${h}:${String(m).padStart(2, "0")}:${sec}` : `${m}:${sec}`;
  }

  function sentence(s) {
    s = String(s || "").trim();
    if (!s) return "";
    s = s[0].toUpperCase() + s.slice(1);
    return /[.!?…)]$/.test(s) ? s : s + ".";
  }

  async function ask(msg) {
    try {
      return (await ext.runtime.sendMessage(msg)) ?? { error: "No answer from the extension." };
    } catch {
      return { error: "The extension was updated. Reload this page and try again." };
    }
  }

  // ----------------------------------------------------- the button

  function attach() {
    if (!host.isConnected) document.documentElement.appendChild(host);
  }

  function rectOk(r) {
    return r.width >= MIN_W && r.height >= MIN_H && r.bottom > 0 && r.right > 0 && r.top < innerHeight && r.left < innerWidth;
  }

  // Some players (Reddit, others built from web components) keep their video
  // inside a "shadow root", where a plain search cannot see it. The roots are
  // looked up every few seconds; the videos in them on every check.
  let roots = [];
  let rootsAt = 0;
  function shadowRoots() {
    if (Date.now() - rootsAt < 3000) return roots;
    rootsAt = Date.now();
    const found = [];
    const walk = (root) => {
      const it = document.createTreeWalker(root, NodeFilter.SHOW_ELEMENT);
      for (let n = it.nextNode(); n; n = it.nextNode()) {
        if (n.shadowRoot) {
          found.push(n.shadowRoot);
          walk(n.shadowRoot);
        }
      }
    };
    walk(document.documentElement);
    roots = found;
    return roots;
  }

  function allVideos() {
    const list = [...document.querySelectorAll("video")];
    for (const r of shadowRoots()) list.push(...r.querySelectorAll("video"));
    return list;
  }

  function videoAt(x, y) {
    for (const v of allVideos()) {
      const r = v.getBoundingClientRect();
      if (rectOk(r) && x >= r.left && x <= r.right && y >= r.top && y <= r.bottom) return v;
    }
    return null;
  }

  function place() {
    if (!video) return;
    const r = video.getBoundingClientRect();
    if (!rectOk(r) || (document.fullscreenElement && !document.fullscreenElement.contains(host))) return close(true);
    const w = btn.offsetWidth || 104;
    const right = Math.min(r.right, innerWidth) - 12;
    const top = Math.max(8, r.top + 12);
    btn.style.left = `${Math.max(8, right - w)}px`;
    btn.style.top = `${top}px`;
    if (isOpen) {
      const pTop = top + 38;
      panel.style.left = `${Math.max(8, Math.min(right - 300, innerWidth - 308))}px`;
      panel.style.top = `${pTop}px`;
      panel.style.maxHeight = `${Math.max(160, innerHeight - pTop - 12)}px`;
    }
  }

  let prefetchTimer = 0;
  function show(v) {
    attach();
    if (isOpen && v !== video) return; // the panel stays with its own video
    if (v !== video) {
      // Pointing at a video for a moment starts finding its qualities, so they
      // are usually ready by the time Download is clicked.
      clearTimeout(prefetchTimer);
      prefetchTimer = setTimeout(() => {
        if (video === v) prefetch(linkFor(v));
      }, 600);
    }
    video = v;
    btn.classList.add("on");
    place();
    clearTimeout(hideTimer);
    if (!isOpen) hideTimer = setTimeout(hideButton, 2600);
  }

  function hideButton() {
    if (isOpen) return;
    btn.classList.remove("on");
    video = null;
  }

  let pending = false;
  document.addEventListener(
    "mousemove",
    (e) => {
      if (!enabled || pending) return;
      pending = true;
      requestAnimationFrame(() => {
        pending = false;
        if (e.composedPath().includes(host)) {
          clearTimeout(hideTimer); // over the button or panel: keep them
          return;
        }
        const v = videoAt(e.clientX, e.clientY);
        if (v) show(v);
      });
    },
    { passive: true, capture: true },
  );
  // In full screen only the full-screen element is drawn: move the button
  // into it (when it is a player box, not the bare video).
  document.addEventListener("fullscreenchange", () => {
    const fs = document.fullscreenElement;
    if (fs && fs.tagName !== "VIDEO") fs.appendChild(host);
    else if (host.parentNode !== document.documentElement && host.isConnected) document.documentElement.appendChild(host);
    place();
  });
  addEventListener("scroll", place, { passive: true, capture: true });
  addEventListener("resize", place, { passive: true });
  btn.addEventListener("mouseleave", () => {
    if (isOpen) return;
    clearTimeout(hideTimer);
    hideTimer = setTimeout(hideButton, 900);
  });

  // Clicking anywhere else, or Escape, closes the panel.
  document.addEventListener(
    "pointerdown",
    (e) => {
      if (isOpen && !e.composedPath().includes(host)) close();
    },
    true,
  );
  document.addEventListener(
    "keydown",
    (e) => {
      if (isOpen && e.key === "Escape") {
        e.stopPropagation();
        close();
      }
    },
    true,
  );

  /** Like closest(), but also climbs out of shadow roots. */
  function closestDeep(el, sel) {
    for (let n = el; n; n = n.parentElement || n.getRootNode?.().host) {
      if (n.matches?.(sel)) return n;
    }
    return null;
  }

  const abs = (href) => {
    try {
      return new URL(href, location.href).href;
    } catch {
      return "";
    }
  };

  /**
   * The page a streamed video belongs to. On feeds and previews that is the
   * post or video the player sits in, not the page you are on.
   */
  function pageFor(v) {
    const host = location.hostname.replace(/^www\.|^m\./, "");
    const pick = (root, sel) => root?.querySelector?.(sel)?.getAttribute("href") || "";
    let href = "";
    if (/(^|\.)youtube\.com$/.test(host)) {
      const preview = closestDeep(v, "ytd-video-preview, #video-preview, ytd-thumbnail");
      href = preview ? pick(preview, "a#media-container-link, a[href*='/watch'], a[href*='/shorts/']") : "";
    } else if (/(^|\.)(twitter|x)\.com$/.test(host)) {
      href = pick(closestDeep(v, "article"), "a[href*='/status/']:has(time), a[href*='/status/']");
    } else if (/(^|\.)instagram\.com$/.test(host)) {
      href = pick(closestDeep(v, "article"), "a[href*='/p/'], a[href*='/reel/']");
    } else if (/(^|\.)reddit\.com$/.test(host)) {
      href = closestDeep(v, "shreddit-post")?.getAttribute("permalink") || "";
    } else if (/(^|\.)tiktok\.com$/.test(host)) {
      href = pick(closestDeep(v, "[data-e2e='recommend-list-item-container'], article"), "a[href*='/video/']");
    } else if (/(^|\.)facebook\.com$/.test(host)) {
      href = pick(closestDeep(v, "[role='article']"), "a[href*='/videos/'], a[href*='/reel/'], a[href*='/watch']");
    }
    // Any site: a video inside a link (a feed card or preview) belongs to that link.
    if (!href) {
      const a = closestDeep(v, "a[href]");
      if (a && !/^(javascript:|#)/i.test(a.getAttribute("href"))) href = a.getAttribute("href");
    }
    return abs(href) || location.href;
  }

  /** A direct file link when the page plays one, otherwise the page it belongs to (for streamed videos). */
  function linkFor(v) {
    const src = v.currentSrc || v.src || "";
    return /^https?:/i.test(src) ? { url: src, source: "media" } : { url: pageFor(v), source: "video" };
  }

  // Checks started early (while pointing at a video) or in progress.
  const pendingChecks = new Map(); // url → Promise<info>
  let prefetches = 0;
  function prefetch(l) {
    const hit = cache.get(l.url);
    if ((hit && Date.now() - hit.at < CACHE_MS) || pendingChecks.has(l.url)) return pendingChecks.get(l.url);
    if (prefetches >= 12) return null; // a feed full of previews should not keep the app busy
    prefetches++;
    const p = ask({ type: "hx-inspect", url: l.url, referrer: location.href, frame: inFrame }).then((info) => {
      pendingChecks.delete(l.url);
      if (!info.error) cache.set(l.url, { at: Date.now(), info });
      return info;
    });
    pendingChecks.set(l.url, p);
    return p;
  }
  setInterval(() => (prefetches = Math.max(0, prefetches - 4)), 60_000);

  btn.addEventListener("click", (e) => {
    e.preventDefault();
    e.stopPropagation();
    if (isOpen) return close();
    if (video) open(linkFor(video));
  });

  // ----------------------------------------------------- the panel

  function open(l) {
    link = l;
    isOpen = true;
    clearTimeout(hideTimer);
    btn.classList.add("open");
    btn.setAttribute("aria-expanded", "true");
    panel.classList.add("on");
    place();
    check();
  }

  function close(alsoButton = false) {
    if (isOpen) {
      isOpen = false;
      panel.classList.remove("on");
      btn.classList.remove("open");
      btn.setAttribute("aria-expanded", "false");
      clearTimeout(doneTimer);
    }
    if (alsoButton) {
      btn.classList.remove("on");
      video = null;
    } else {
      clearTimeout(hideTimer);
      hideTimer = setTimeout(hideButton, 1500);
    }
  }

  const headerHTML = (title, sub, thumb, dur, icon = ICON.file) => `
    <div class="head">
      <div class="thumb">${icon}${thumb ? `<img alt="" referrerpolicy="no-referrer" src="${esc(thumb)}" style="position:absolute;inset:0">` : ""}${dur ? `<span class="dur">${esc(dur)}</span>` : ""}</div>
      <div class="meta"><div class="title">${esc(title)}</div><div class="sub">${esc(sub)}</div></div>
      <button class="x" type="button" aria-label="Close">${ICON.x}</button>
    </div>`;

  function render(html) {
    panel.innerHTML = html;
    panel.querySelector(".x")?.addEventListener("click", () => close());
    panel.querySelector(".thumb img")?.addEventListener("error", (e) => e.target.remove());
    place();
  }

  async function check(fresh = false) {
    const l = link;
    const hit = cache.get(l.url);
    if (!fresh && hit && Date.now() - hit.at < CACHE_MS) return showInfo(hit.info);

    render(`
      <div class="head">
        <div class="thumb"><span class="spin"></span></div>
        <div class="meta" style="gap:7px;padding-top:6px"><div class="sk t"></div><div class="sk t2"></div></div>
        <button class="x" type="button" aria-label="Close">${ICON.x}</button>
      </div>
      <div class="opts"><div class="sk"></div><div class="sk"></div><div class="sk"></div></div>
      <p class="foot">Finding the qualities…</p>`);
    if (fresh) cache.delete(l.url);
    const info = await (pendingChecks.get(l.url) ||
      ask({ type: "hx-inspect", url: l.url, referrer: location.href, frame: inFrame }));
    if (link !== l || !isOpen) return; // closed or moved on meanwhile
    if (!info.error) cache.set(l.url, { at: Date.now(), info });
    showInfo(info);
  }

  function showInfo(info) {
    if (info.error) return showError(info.error, info.code);
    if (info.kind === "video") {
      const sub = [info.uploader, info.site].filter(Boolean).join(" · ");
      render(
        headerHTML(info.title || "Video", sub || "Choose a quality", info.thumbnail, duration(info.durationSec), ICON.play) +
          `<div class="opts" role="list">${(info.options || [])
            .map(
              (o, i) => `<button class="opt" type="button" data-i="${i}">
                <span class="ol">${esc(o.label)}</span><span class="od">${esc(o.detail)}</span><span class="os">${esc(bytes(o.size, true))}</span>
              </button>`,
            )
            .join("")}</div>`,
      );
      panel.querySelectorAll(".opt").forEach((b) =>
        b.addEventListener("click", () => start(info, info.options[Number(b.dataset.i)].preset, b)),
      );
    } else {
      render(
        headerHTML(info.fileName || "File", bytes(info.size) || "Size unknown", "", "") +
          `<div class="opts"><button class="opt" type="button"><span class="ol">Download</span><span class="od"></span><span class="os">${esc(bytes(info.size))}</span></button></div>`,
      );
      panel.querySelector(".opt").addEventListener("click", (e) => start(info, "", e.currentTarget));
    }
  }

  let doneTimer = 0;
  async function start(info, preset, row) {
    panel.querySelectorAll(".opt").forEach((b) => (b.disabled = true));
    row.classList.add("busy");
    row.querySelector(".os").innerHTML = '<span class="spin"></span>';
    const res = await ask({ type: "hx-start", token: info.token, preset });
    cache.delete(link.url); // a check can only be used once
    if (!isOpen) return;
    if (res.error) {
      if (/expired/i.test(res.error)) return check(true); // checked too long ago: check again
      return showError(res.error, res.code);
    }
    render(`
      <div class="msg">
        <span class="badge ok">${ICON.ok}</span>
        <div style="flex:1;min-width:0"><strong>Downloading in Helix Tools</strong><p class="sub" title="${esc(res.fileName)}">${esc(res.fileName)}</p></div>
        <button class="x" type="button" aria-label="Close">${ICON.x}</button>
      </div>`);
    doneTimer = setTimeout(() => close(), 2600);
  }

  function showError(error, code) {
    const fix = {
      "tools-missing": { label: "Set up in Helix Tools", reason: "setup", title: "Video downloads need a one-time setup" },
      "sign-in": { label: "Fix in Helix Tools", reason: "sign-in", title: "YouTube wants a sign-in" },
      cookies: { label: "Fix in Helix Tools", reason: "sign-in", title: "Your browser's sign-in could not be read" },
    }[code];
    const title = fix?.title || (code === "not-running" ? "Helix Tools isn't open" : "Couldn't get this video");
    const action = fix ? fix.label : code === "not-running" ? "" : "Try again";
    render(`
      <div class="msg">
        <span class="badge err">${ICON.alert}</span>
        <div style="flex:1;min-width:0"><strong>${esc(title)}</strong><p>${esc(sentence(error))}</p></div>
        <button class="x" type="button" aria-label="Close">${ICON.x}</button>
      </div>
      ${action ? `<button class="act" type="button">${esc(action)}</button>` : ""}`);
    panel.querySelector(".act")?.addEventListener("click", async () => {
      if (fix) {
        await ask({ type: "hx-open", reason: fix.reason, detail: error });
        close();
      } else check(true);
    });
  }

  // ----------------------------------------------------- magnet links

  // Magnet links go to Helix Tools (when "Catch downloads" is on): ordinary
  // magnet links when clicked, and those that sites like ext.to fetch and open
  // from script, which magnet-hook.js spots in the page. If the app is not
  // open, the browser handles the link as usual.
  let catching = true;
  ext.storage.local
    .get({ catchDownloads: true })
    .then((v) => (catching = v.catchDownloads !== false))
    .catch(() => {});
  ext.storage.onChanged.addListener((c) => {
    if (c.catchDownloads) catching = c.catchDownloads.newValue !== false;
  });

  const isMagnetLink = (s) => /^magnet:\?/i.test(s) && /xt=urn:bt(?:ih|mh):[0-9a-z]+/i.test(s);
  const torrentOf = (s) => (/xt=urn:bt(?:ih|mh):([0-9a-z]+)/i.exec(s)?.[1] || "").toLowerCase();

  // The same torrent is sent once, however many ways the page opens it.
  const sentTorrents = new Map();
  const sentRecently = (link) => Date.now() - (sentTorrents.get(torrentOf(link)) || 0) < 30000;

  async function sendMagnet(link, fallback) {
    sentTorrents.set(torrentOf(link), Date.now());
    const r = await ask({ type: "hx-offer", url: link, source: "magnet", referrer: location.href });
    if (r?.ok) {
      toast("Sent to Helix Tools");
    } else {
      sentTorrents.delete(torrentOf(link));
      if (fallback) location.href = link; // the app is not open: let the browser or another app take it
    }
  }

  // What you last clicked or pressed Enter on, by your own hand (pages cannot
  // fake these), so a page cannot push torrents to the app by itself.
  let lastPress = { at: 0, el: null };
  for (const type of ["pointerdown", "click", "keydown"]) {
    document.addEventListener(
      type,
      (e) => {
        if (e.isTrusted && (type !== "keydown" || e.key === "Enter" || e.key === " ")) {
          lastPress = { at: Date.now(), el: e.composedPath()[0] };
        }
      },
      true,
    );
  }

  /** Does this look like a magnet or torrent button (by its text, class, title…)? */
  function torrentButton(el) {
    if (!(el instanceof Element)) return false;
    const b = el.closest('a, button, [role="button"], [onclick], input') || el;
    const label = (b.outerHTML || "").slice(0, 3000) + " " + (b.textContent || "").slice(0, 300);
    return /magnet|torrent/i.test(label);
  }

  // Magnet links the page opens from script (see magnet-hook.js).
  document.addEventListener("helix-tools:magnet", (e) => {
    const link = typeof e.detail === "string" ? e.detail : "";
    if (!catching || link.length > 65536 || !isMagnetLink(link)) return;
    if (Date.now() - lastPress.at > 8000 || !torrentButton(lastPress.el)) return;
    if (e.cancelable) e.preventDefault(); // Helix Tools opens it instead of the browser
    if (!sentRecently(link)) sendMagnet(link, e.cancelable);
  });

  // Ordinary magnet links, and buttons that carry the magnet link in an
  // attribute (data-magnet="magnet:?…") rather than as a link.
  document.addEventListener(
    "click",
    (e) => {
      if (!catching || e.defaultPrevented || e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
      const path = e.composedPath();
      const a = path.find((n) => n instanceof HTMLAnchorElement);
      const href = a?.href || "";
      if (isMagnetLink(href)) {
        e.preventDefault();
        e.stopPropagation();
        if (!sentRecently(href)) sendMagnet(href, true);
        return;
      }
      if (!e.isTrusted || !torrentButton(path[0])) return;
      const b = path[0].closest('button, [role="button"], [onclick], a, input') || path[0];
      const found = new Set();
      for (const attr of b.attributes || []) {
        for (const m of attr.value.match(/magnet:\?[^\s"'<>]+/gi) || []) {
          const link = m.replace(/&amp;/g, "&");
          if (isMagnetLink(link)) found.add(link);
        }
      }
      if (found.size === 1) {
        const [link] = found;
        if (!sentRecently(link)) sendMagnet(link, false); // the page still runs its own click
      }
    },
    true,
  );

  // ----------------------------------------------------- notes from the extension

  let toastTimer = 0;
  function toast(text) {
    attach();
    toastEl.textContent = text;
    toastEl.classList.add("on");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => toastEl.classList.remove("on"), 3500);
  }

  ext.runtime.onMessage.addListener((msg) => {
    if (msg?.type === "hx-toast") toast(msg.text);
  });
})();
