// Helix Tools: magnet links that pages open from code.
//
// Some torrent sites (ext.to, for one) do not put the magnet link in the page.
// Their Magnet button asks the server for it and then opens it from script, so
// there is no link to click, copy or catch. This file runs in the page's own
// world, where it can see those steps, and passes any magnet link it spots to
// the extension's content script (content.js) as a "helix-tools:magnet" event.
// content.js decides whether it counts: only right after you click something
// that looks like a magnet or torrent button, and only when "Catch downloads"
// is on.
(() => {
  "use strict";
  if (window.__helixMagnetHook) return;
  Object.defineProperty(window, "__helixMagnetHook", { value: true });

  const EVENT = "helix-tools:magnet";
  const LIMIT = 64 * 1024; // magnet API answers are tiny; anything bigger is a page or a file
  const isMagnet = (s) => /^magnet:\?/i.test(s) && /xt=urn:bt(?:ih|mh):[0-9a-z]+/i.test(s);

  // Only answers that come back shortly after a click are looked at, so
  // ordinary page traffic costs nothing.
  let lastInput = 0;
  for (const type of ["pointerdown", "keydown"]) {
    addEventListener(type, () => (lastInput = Date.now()), true);
  }
  const justClicked = () => Date.now() - lastInput < 8000;

  /** Tells content.js; returns true when it takes the link over. */
  function hand(link, cancelable) {
    try {
      return !document.dispatchEvent(new CustomEvent(EVENT, { detail: String(link), cancelable }));
    } catch {
      return false;
    }
  }

  // ---------------------------------------------- answers from the server

  function magnetsIn(text) {
    const found = new Set();
    const look = (s) => {
      for (const m of s.match(/magnet:\?[^\s"'<>\\]+/gi) || []) {
        if (isMagnet(m)) found.add(m);
      }
    };
    let data;
    try {
      data = JSON.parse(text); // JSON escapes ("\/", "\u0026") are undone by parsing
    } catch {
      data = text;
    }
    const walk = (v, depth) => {
      if (typeof v === "string") look(v);
      else if (v && typeof v === "object" && depth < 6) for (const k in v) walk(v[k], depth + 1);
    };
    walk(data, 0);
    return [...found];
  }

  function scan(text) {
    if (typeof text !== "string" || text.length > LIMIT || !/magnet:/i.test(text)) return;
    const found = magnetsIn(text);
    if (found.length === 1) hand(found[0], false); // a list of several is a search page, not a click
  }

  const XHR = XMLHttpRequest.prototype;
  const send = XHR.send;
  XHR.send = function (...args) {
    if (justClicked()) {
      this.addEventListener("load", () => {
        try {
          if (this.responseType === "" || this.responseType === "text") scan(this.responseText);
          else if (this.responseType === "json" && this.response) scan(JSON.stringify(this.response));
        } catch {}
      });
    }
    return send.apply(this, args);
  };

  const fetch = window.fetch;
  if (typeof fetch === "function") {
    window.fetch = function (...args) {
      const answer = fetch.apply(this, args);
      if (justClicked()) {
        answer
          .then((r) => {
            const size = Number(r.headers.get("content-length") || 0);
            const type = r.headers.get("content-type") || "";
            if (size > LIMIT || (!size && type && !/json|text|javascript/i.test(type))) return;
            return r.clone().text().then(scan);
          })
          .catch(() => {});
      }
      return answer;
    };
  }

  // ---------------------------------------------- links opened from code

  // A link made in script and clicked, without ever being on the page.
  const click = HTMLAnchorElement.prototype.click;
  HTMLAnchorElement.prototype.click = function () {
    if (isMagnet(this.href || "") && hand(this.href, true)) return;
    return click.call(this);
  };

  const open = window.open;
  window.open = function (url, ...rest) {
    const link = typeof url === "string" ? url : url instanceof URL ? url.href : "";
    if (isMagnet(link) && hand(link, true)) return null;
    return open.call(this, url, ...rest);
  };
})();
