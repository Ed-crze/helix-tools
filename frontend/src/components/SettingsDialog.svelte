<script lang="ts">
  import { Dialogs } from "@wailsio/runtime";
  import Icon from "./Icon.svelte";
  import ThemePicker from "./ThemePicker.svelte";
  import { store } from "../lib/store.svelte";
  import { errorMessage } from "../lib/format";
  import { onMount } from "svelte";
  import { api } from "../lib/api";
  import { isMac } from "../lib/platform";
  import { BROWSERS, SPEED_LIMITS, speedLimitLabel, type Settings, type SystemStatus } from "../lib/types";

  const current: Settings = store.settings ?? {
    maxActive: 3,
    connections: 8,
    baseDir: "",
    signIn: "",
    watchLinks: "",
    speedLimit: 0,
    windows: false,
    schedule: { enabled: false, start: "02:00", stop: "", days: [], whenDone: "" },
  };
  let maxActive = $state(current.maxActive);
  let connections = $state(current.connections);
  let baseDir = $state(current.baseDir);
  let signIn = $state(current.signIn ?? "");
  let watchLinks = $state(current.watchLinks || "media");
  let speedLimit = $state(current.speedLimit ?? 0);
  let windows = $state(!!current.windows);
  // a limit set elsewhere that is not in the list still shows
  const limits = SPEED_LIMITS.includes(current.speedLimit) ? SPEED_LIMITS : [...SPEED_LIMITS, current.speedLimit].sort((a, b) => a - b);
  let saving = $state(false);

  // Windows options apply at once (they change Windows, not Helix Tools' settings).
  let sys = $state<SystemStatus | null>(null);
  let sysBusy = $state(false);
  onMount(() => {
    api
      .systemStatus()
      .then((s) => (sys = s))
      .catch(() => {});
  });
  async function setSystem(change: () => Promise<SystemStatus>, done: string) {
    sysBusy = true;
    try {
      sys = await change();
      store.toast(done);
    } catch (e) {
      store.toast(errorMessage(e), "error");
      sys = await api.systemStatus().catch(() => sys);
    } finally {
      sysBusy = false;
    }
  }

  async function pickFolder() {
    try {
      const picked = await Dialogs.OpenFile({
        CanChooseDirectories: true,
        CanChooseFiles: false,
        CanCreateDirectories: true,
        Title: "Choose where downloads are saved",
        Directory: baseDir || undefined,
      });
      if (typeof picked === "string" && picked) baseDir = picked;
    } catch (e) {
      store.toast(errorMessage(e), "error");
    }
  }

  async function save() {
    saving = true;
    const ok = await store.saveSettings({ ...current, maxActive, connections, baseDir, signIn, watchLinks, speedLimit, windows });
    saving = false;
    if (ok) store.settingsOpen = false;
  }
</script>

<div class="scrim" role="presentation" onmousedown={(e) => e.target === e.currentTarget && (store.settingsOpen = false)}>
  <div class="dialog box" role="dialog" aria-modal="true" aria-labelledby="set-title">
    <div class="dialog-head">
      <div class="chip-icon"><Icon name="sliders" size={17} stroke={1.5} /></div>
      <h2 id="set-title">Settings</h2>
    </div>

    <div class="scroll">
      <section class="field plain">
        <div class="row"><span class="name">Appearance</span></div>
        <ThemePicker compact />
      </section>

      <label class="field">
        <span class="row"><span class="name">Downloads at the same time</span><span class="val">{maxActive}</span></span>
        <input type="range" min="1" max="10" bind:value={maxActive} />
        <span class="help">The rest wait in the queue and start by themselves.</span>
      </label>

      <label class="field">
        <span class="row"><span class="name">Connections per download</span><span class="val">{connections}</span></span>
        <input type="range" min="1" max="32" bind:value={connections} />
        <span class="help">More can be faster, but some servers refuse too many. 8 is a good start.</span>
      </label>

      <label class="field">
        <span class="row"><span class="name">Speed limit</span></span>
        <select class="select" bind:value={speedLimit} aria-label="Speed limit">
          {#each limits as l (l)}<option value={l}>{speedLimitLabel(l)}</option>{/each}
        </select>
        <span class="help">For all downloads together, so browsing and calls stay smooth. Each download can also have its own in its progress window.</span>
      </label>

      <label class="field toggle">
        <span class="row">
          <span class="name">Progress window for each download</span>
          <input type="checkbox" role="switch" class="switch" bind:checked={windows} aria-label="Progress window for each download" />
        </span>
        <span class="help">A small window with the download's parts, speed and buttons, like IDM. Off: open one from a row's ⋮ menu.</span>
      </label>

      <div class="field">
        <div class="row"><span class="name">Save downloads to</span></div>
        <div class="folder">
          <span class="path" title={baseDir}>{baseDir || "Default folder"}</span>
          <button class="hx-btn soft small" onclick={pickFolder}><Icon name="folder" size={14} /> Change</button>
        </div>
        <span class="help">Each category gets its own sub-folder: Video, Music, Documents…</span>
      </div>

      <label class="field">
        <span class="row"><span class="name">Copied links</span></span>
        <select class="select" bind:value={watchLinks} aria-label="Copied links">
          <option value="media">Open the download popup for video and file links</option>
          <option value="all">Open the download popup for every link</option>
          <option value="off">Do nothing</option>
        </select>
        <span class="help">When you copy a link in your browser or anywhere else.</span>
      </label>

      {#if sys?.supported}
        <div class="field">
          <div class="row"><span class="name">{isMac ? "macOS" : "Windows"}</span></div>
          <label class="sw">
            <span
              >{isMac ? "Open at login" : "Start with Windows"}<span class="help block"
                >{isMac
                  ? "Waits in the menu bar, so downloads from the browser and the schedule just work."
                  : "Waits in the tray by the clock, so downloads from the browser and the schedule just work."}</span
              ></span
            >
            <input
              type="checkbox"
              role="switch"
              class="switch"
              checked={sys.startWithWindows}
              disabled={sysBusy}
              aria-label={isMac ? "Open at login" : "Start with Windows"}
              onchange={(e) => {
                const on = (e.currentTarget as HTMLInputElement).checked;
                const when = isMac ? "open when you log in" : "start with Windows";
                setSystem(() => api.setStartWithWindows(on), on ? `Helix Tools will ${when}` : `Helix Tools won't ${when}`);
              }}
            />
          </label>
          <label class="sw">
            <span>Open magnet links and .torrent files<span class="help block"
                >{isMac ? "Helix Tools becomes the app for them; turning this off gives them back." : "If Windows asks which app to use, choose Helix Tools."}</span
              ></span>
            <input
              type="checkbox"
              role="switch"
              class="switch"
              checked={sys.opensTorrents}
              disabled={sysBusy}
              aria-label="Open magnet links and .torrent files"
              onchange={(e) => {
                const on = (e.currentTarget as HTMLInputElement).checked;
                setSystem(() => api.setOpensTorrents(on), on ? "Magnet links and .torrent files now open in Helix Tools" : "Magnet links go back to your other app");
              }}
            />
          </label>
        </div>
      {/if}

      <div class="field">
        <div class="row"><span class="name">Browser extension</span></div>
        <div class="folder">
          <span class="help grow">Catch downloads in Chrome, Edge, Brave, Opera or Firefox, and send videos with one click.</span>
          <button class="hx-btn soft small" onclick={() => store.openExtension()}><Icon name="plus" size={14} /> Add to browser</button>
        </div>
      </div>

      <label class="field">
        <span class="row"><span class="name">YouTube sign-in</span></span>
        <select class="select" bind:value={signIn} aria-label="YouTube sign-in">
          <option value="">Off</option>
          {#each BROWSERS as b (b.id)}<option value={b.id}>{b.label} · {b.note}</option>{/each}
        </select>
        <span class="help">For when YouTube asks "are you a bot?" or a video is age-restricted. Uses the sign-in from that browser on this computer.</span>
      </label>
    </div>

    <div class="foot">
      <button class="hx-btn quiet" onclick={() => (store.settingsOpen = false)}>Cancel</button>
      <button class="hx-btn pill" disabled={saving} onclick={save}>Save</button>
    </div>
  </div>
</div>

<style>
  .box {
    width: min(437px, calc(100vw - 37px));
  }
  .scroll {
    display: flex;
    flex-direction: column;
    gap: 8px;
    overflow-y: auto;
    padding-right: 2px;
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .field.plain {
    padding: 3px 2px 6px;
    background: none;
  }
  .row {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
  }
  .name {
    font-weight: 600;
  }
  .val {
    font-weight: 700;
    font-variant-numeric: tabular-nums;
  }
  .help {
    color: var(--text-3);
    font-size: 11px;
  }
  .sw {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    cursor: pointer;
  }
  .sw > span {
    display: flex;
    flex-direction: column;
    gap: 2px;
    font-size: 12.5px;
  }
  .help.block {
    display: block;
  }
  .grow {
    flex: 1;
    min-width: 0;
  }
  input[type="range"] {
    width: 100%;
    accent-color: var(--text);
  }
  .folder {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .path {
    flex: 1;
    min-width: 0;
    padding: 8px 11px;
    background: var(--panel);
    border-radius: 11px;
    font-family: var(--mono);
    font-size: 10.5px;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .small {
    height: 30px;
    padding: 0 12px;
    background: var(--tile);
  }
  .foot {
    display: flex;
    justify-content: flex-end;
    gap: 6px;
  }
</style>
