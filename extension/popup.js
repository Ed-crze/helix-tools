const ext = globalThis.browser ?? globalThis.chrome;
const DEFAULTS = { catchDownloads: true, videoButton: true };
const $ = (id) => document.getElementById(id);
// Web sites only: "<all_urls>" also covers local files, which browsers keep switched off.
const WEB = { origins: ["http://*/*", "https://*/*"] };

const ask = (msg) => Promise.resolve(ext.runtime.sendMessage(msg)).catch(() => null);

async function currentTab() {
  const [tab] = await ext.tabs.query({ active: true, currentWindow: true });
  return tab;
}

async function refresh() {
  const allowed = await ext.permissions.contains(WEB).catch(() => true);
  $("allow").hidden = allowed;

  const s = await ask({ type: "hx-status" });
  const running = !!s?.running;
  $("status").className = "status " + (running ? "on" : "off");
  $("status-text").textContent = running ? "Connected" : "Open Helix Tools to send downloads";

  const tab = await currentTab();
  const web = /^https?:/i.test(tab?.url || "");
  $("page").disabled = !running || !web;
  $("page-label").textContent = web ? "Download video on this page" : "Open a web page first";
}

$("page").addEventListener("click", async () => {
  const tab = await currentTab();
  const btn = $("page");
  btn.disabled = true;
  const r = await ask({ type: "hx-offer", url: tab.url, source: "page" });
  if (r?.ok) {
    btn.classList.add("done");
    $("page-label").textContent = "Sent to Helix Tools";
    setTimeout(() => window.close(), 900);
  } else {
    $("page-label").textContent = "Helix Tools didn't answer";
    setTimeout(refresh, 1500);
  }
});

$("allow").addEventListener("click", async () => {
  await ext.permissions.request(WEB).catch(() => false);
  refresh();
});

for (const key of Object.keys(DEFAULTS)) {
  $(key).addEventListener("change", (e) => ext.storage.local.set({ [key]: e.target.checked }));
}

ext.storage.local.get(DEFAULTS).then((v) => {
  for (const key of Object.keys(DEFAULTS)) $(key).checked = v[key] !== false;
});

refresh();
