<script lang="ts">
  import { onMount } from "svelte";
  import Icon from "./components/Icon.svelte";
  import { modKey } from "./lib/platform";
  import TopBar from "./components/TopBar.svelte";
  import Rail from "./components/Rail.svelte";
  import StatCard from "./components/StatCard.svelte";
  import DownloadRow from "./components/DownloadRow.svelte";
  import RowMenu from "./components/RowMenu.svelte";
  import LinkSheet from "./components/LinkSheet.svelte";
  import SetupDialog from "./components/SetupDialog.svelte";
  import UpdatePopup from "./components/UpdatePopup.svelte";
  import SignInDialog from "./components/SignInDialog.svelte";
  import InfoDialog from "./components/InfoDialog.svelte";
  import SettingsDialog from "./components/SettingsDialog.svelte";
  import ConvertDialog from "./components/ConvertDialog.svelte";
  import ExtensionDialog from "./components/ExtensionDialog.svelte";
  import SchedulerDialog from "./components/SchedulerDialog.svelte";
  import ShutdownDialog from "./components/ShutdownDialog.svelte";
  import { store } from "./lib/store.svelte";
  import { CATEGORIES, speedLimitLabel } from "./lib/types";
  import { extractLinks, formatBytes, formatSpeed } from "./lib/format";

  onMount(() => {
    // Any file dropped anywhere on the window goes to the Convert window. The
    // runtime only accepts file drops over elements marked like this.
    document.body.setAttribute("data-file-drop-target", "");
    return store.init();
  });

  const heading = $derived.by(() => {
    if (store.filter === "unfinished") return "Active downloads";
    if (store.filter === "finished") return "Finished downloads";
    if (store.filter.startsWith("cat:")) return store.filter.slice(4);
    return "Recent downloads";
  });

  // Only offer category pills for categories that actually have files.
  const pills = $derived(CATEGORIES.filter((c) => (store.counts.byCategory[c.name] ?? 0) > 0 || store.filter === "cat:" + c.name));

  let dragging = $state(false);

  function onKey(e: KeyboardEvent) {
    if (e.key === "Escape") {
      if (store.setupOpen || store.signInOpen) return; // those popups handle their own Escape
      if (store.extensionOpen) store.extensionOpen = false;
      else if (store.schedulerOpen) store.schedulerOpen = false;
      else if (store.infoId) store.infoId = null;
      else if (store.convertOpen) store.closeConvert();
      else if (store.sheetOpen || store.checkingCount) store.closeSheet();
      else if (store.settingsOpen) store.settingsOpen = false;
    } else if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "n") {
      e.preventDefault();
      store.openSheet();
    }
  }

  function textFrom(dt: DataTransfer | null): string {
    if (!dt) return "";
    return dt.getData("text/uri-list") || dt.getData("text/plain") || "";
  }

  // Copy a link anywhere, press Ctrl+V here: it is checked quietly in the background
  // and a small popup appears with just the file or video and its qualities.
  function onPaste(e: ClipboardEvent) {
    const el = e.target as HTMLElement | null;
    if (store.settingsOpen || store.setupOpen || store.convertOpen || store.schedulerOpen) return;
    if (el && (el.tagName === "INPUT" || el.tagName === "TEXTAREA")) return;
    const text = e.clipboardData?.getData("text") ?? "";
    if (extractLinks(text).length) {
      e.preventDefault();
      store.addLinks(text);
    }
  }

  const isFileDrag = (e: DragEvent) => Array.from(e.dataTransfer?.types ?? []).includes("Files");

  // Drag a link from a browser and drop it anywhere on the window. Files are
  // different: the app reads their real paths and opens the Convert window.
  function onDrop(e: DragEvent) {
    e.preventDefault(); // otherwise the webview would navigate to the dropped link
    dragging = false;
    if (isFileDrag(e)) return;
    if (store.settingsOpen || store.setupOpen || store.convertOpen || store.schedulerOpen) return;
    const text = textFrom(e.dataTransfer);
    if (extractLinks(text).length) store.addLinks(text);
    else store.toast("That did not look like a link. Drag a web address here.", "error");
  }
</script>

<svelte:window
  onkeydown={onKey}
  onpaste={onPaste}
  ondragover={(e) => e.preventDefault()}
  ondrop={onDrop}
/>

<div class="app">
  <TopBar />
  <Rail />

  <section class="panel">
    <div class="scroll">
      <div class="stats">
        <StatCard
          icon="gauge"
          value={formatSpeed(store.totalSpeed)}
          label={store.settings?.speedLimit ? `Download speed · max ${speedLimitLabel(store.settings.speedLimit)}` : "Download speed"}
        />
        <StatCard icon="cloudDown" value={formatBytes(store.totalDownloaded)} label="Downloaded so far" />
        <StatCard icon="folder" value={String(store.counts.finished)} label="Files finished" />

        <div
          class="drop"
          class:over={dragging}
          role="presentation"
          ondragenter={(e) => (dragging = !isFileDrag(e))}
          ondragleave={() => (dragging = false)}
        >
          <svg class="file" width="30" height="35" viewBox="0 0 46 54" aria-hidden="true">
            <path d="M6 2h22l14 14v32a4 4 0 0 1-4 4H6a4 4 0 0 1-4-4V6a4 4 0 0 1 4-4z" style="fill: var(--pill)" />
            <path d="M28 2l14 14H32a4 4 0 0 1-4-4z" style="fill: var(--tile)" />
            <g style="stroke: var(--pill-text)" fill="none" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round">
              <circle cx="22" cy="33" r="8.5" />
              <path d="M22 29v8M18.8 34.2l3.2 3.2 3.2-3.2" />
            </g>
          </svg>
          <div class="msg">Drop a link or a file here, or</div>
          <button class="browse" onclick={() => store.openSheet()}>Add URL</button>
        </div>
      </div>

      <header class="list-head">
        <div class="titlebar">
          <h2>{heading}</h2>
          <div class="links">
            {#if store.filter !== "all"}
              <button class="link" onclick={() => (store.filter = "all")}>See all</button>
            {:else}
              <button class="link" disabled={!store.canPauseAny} onclick={store.pauseAll}>Pause all</button>
              <button class="link" disabled={!store.canResumeAny} onclick={store.resumeAll}>Resume all</button>
              <button class="link" disabled={!store.counts.finished} onclick={store.clearCompleted}>Clear finished</button>
            {/if}
          </div>
        </div>

        {#if pills.length > 1 || store.filter.startsWith("cat:")}
          <div class="pills" role="group" aria-label="Categories">
            <button class="p" class:on={!store.filter.startsWith("cat:")} onclick={() => (store.filter = "all")}>
              All <span>{store.counts.all}</span>
            </button>
            {#each pills as c (c.name)}
              <button class="p" class:on={store.filter === "cat:" + c.name} onclick={() => (store.filter = "cat:" + c.name)}>
                {c.name} <span>{store.counts.byCategory[c.name] ?? 0}</span>
              </button>
            {/each}
          </div>
        {/if}
      </header>

      <div class="list" aria-live="polite">
        {#if !store.loaded}
          {#each [0, 1, 2] as n (n)}<div class="skeleton"></div>{/each}
        {:else if store.visible.length === 0}
          <div class="empty">
            <div class="art"><Icon name="download" size={24} stroke={1.4} /></div>
            {#if store.items.length === 0}
              <h3>Nothing downloading yet</h3>
              <p>Press <kbd>{modKey}</kbd> + <kbd>V</kbd> with a link copied, or drag one onto this window.</p>
            {:else}
              <h3>No matches</h3>
              <p>Nothing in “{heading}” fits. Try another view or clear the search box.</p>
            {/if}
          </div>
        {:else}
          {#each store.visible as item (item.id)}
            <DownloadRow {item} />
          {/each}
        {/if}
      </div>
    </div>
  </section>
</div>

<RowMenu />
{#if store.sheetOpen}<LinkSheet />{/if}
{#if store.convertOpen}<ConvertDialog />{/if}
{#if store.setupOpen}<SetupDialog />{/if}
{#if store.signInOpen}<SignInDialog />{/if}
<UpdatePopup />

{#if !store.sheetOpen && store.checkingCount > 0}
  <div class="checking" role="status">
    <span class="spin" aria-hidden="true"></span>
    Checking {store.checkingCount === 1 ? "link" : `${store.checkingCount} links`}…
    <button aria-label="Cancel" onclick={() => store.closeSheet()}><Icon name="x" size={12} /></button>
  </div>
{/if}
{#if store.infoId}<InfoDialog />{/if}
{#if store.settingsOpen}<SettingsDialog />{/if}
{#if store.extensionOpen}<ExtensionDialog />{/if}
{#if store.schedulerOpen}<SchedulerDialog />{/if}
{#if store.shutdownIn > 0}<ShutdownDialog />{/if}

<div class="toasts" aria-live="assertive">
  {#each store.toasts as t (t.id)}
    <div class="toast" class:error={t.kind === "error"}><Icon name={t.kind === "error" ? "alert" : "check"} size={14} /> {t.text}</div>
  {/each}
</div>

<style>
  .app {
    display: grid;
    grid-template-columns: 72px minmax(0, 1fr);
    grid-template-rows: auto minmax(0, 1fr);
    grid-template-areas:
      "top  top"
      "rail panel";
    height: 100%;
    background: var(--shell);
  }

  .panel {
    grid-area: panel;
    min-width: 0;
    min-height: 0;
    margin: 0 12px 12px 0;
    background: var(--panel);
    border: 1px solid var(--panel-line);
    border-radius: 30px;
    overflow: hidden;
  }
  .scroll {
    height: 100%;
    overflow-y: auto;
    padding: 22px 23px 22px;
  }

  /* ── stat cards ── */
  .stats {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: 12px;
  }
  .drop {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 3px;
    min-height: 104px;
    padding: 10px 9px 12px;
    border-radius: 20px;
    background: var(--card);
    border: 2px dashed transparent;
    text-align: center;
    transition: border-color 0.15s, background 0.15s;
  }
  .drop.over {
    border-color: var(--text);
    background: var(--card-hover);
  }
  .drop .file {
    margin-bottom: 3px;
  }
  .msg {
    font-size: 11.5px;
    font-weight: 600;
    line-height: 1.3;
    max-width: 117px;
    text-wrap: balance;
  }
  .browse {
    margin-top: 6px;
    width: 100%;
    max-width: 117px;
    height: 27px;
    border-radius: 999px;
    background: var(--pill);
    color: var(--pill-text);
    font-size: 10.5px;
    font-weight: 650;
    transition: opacity 0.15s, transform 0.1s;
  }
  .browse:hover {
    opacity: 0.88;
  }
  .browse:active {
    transform: scale(0.98);
  }

  /* ── list header ── */
  .list-head {
    position: sticky;
    top: -28px; /* sit flush with the top edge while the list scrolls under it */
    z-index: 3;
    display: flex;
    flex-direction: column;
    gap: 9px;
    margin: 0 -30px;
    padding: 22px 23px 11px;
    background: var(--panel);
  }
  .titlebar {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 12px;
  }
  h2 {
    font-size: 22px;
    font-weight: 700;
    letter-spacing: -0.03em;
  }
  .links {
    display: flex;
    gap: 14px;
  }
  .link {
    color: var(--link);
    font-size: 12.5px;
    font-weight: 500;
  }
  .link:hover:not(:disabled) {
    text-decoration: underline;
    text-underline-offset: 2.5px;
  }
  .link:disabled {
    opacity: 0.35;
    cursor: default;
  }

  .pills {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .p {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 27px;
    padding: 0 12px;
    border-radius: 999px;
    background: var(--card);
    color: var(--text-2);
    font-size: 11.5px;
    font-weight: 550;
    transition: background 0.15s, color 0.15s;
  }
  .p span {
    color: var(--text-3);
    font-variant-numeric: tabular-nums;
  }
  .p:hover {
    background: var(--card-hover);
    color: var(--text);
  }
  .p.on {
    background: var(--pill);
    color: var(--pill-text);
  }
  .p.on span {
    color: inherit;
    opacity: 0.6;
  }

  /* ── list ── */
  .list {
    display: flex;
    flex-direction: column;
    gap: 9px;
    padding-top: 3px;
  }
  .skeleton {
    height: 81px;
    border-radius: 22px;
    background: var(--card);
    animation: breathe 1.4s ease-in-out infinite;
  }
  @keyframes breathe {
    50% {
      opacity: 0.5;
    }
  }

  .empty {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 6px;
    padding: 44px 16px 31px;
    color: var(--text-2);
    text-align: center;
  }
  .art {
    display: grid;
    place-items: center;
    width: 53px;
    height: 53px;
    margin-bottom: 6px;
    border-radius: 50%;
    background: var(--card);
    color: var(--text);
  }
  .empty h3 {
    color: var(--text);
    font-size: 16px;
    font-weight: 650;
  }
  .empty p {
    max-width: 281px;
  }
  kbd {
    padding: 1px 5.5px;
    border-radius: 5.5px;
    background: var(--card);
    color: var(--text);
    font-family: var(--mono);
    font-size: 10.5px;
  }

  /* ── quiet "checking link" pill while a pasted link is looked at ── */
  .checking {
    position: fixed;
    left: 50%;
    bottom: 18px;
    z-index: 29;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 8px 6px 12px;
    transform: translateX(-50%);
    border-radius: 999px;
    background: var(--pill);
    color: var(--pill-text);
    font-size: 12px;
    font-weight: 600;
    box-shadow: var(--shadow);
    animation: rise 0.18s ease-out;
  }
  .checking button {
    display: grid;
    place-items: center;
    width: 20px;
    height: 20px;
    border-radius: 50%;
    color: inherit;
    opacity: 0.7;
  }
  .checking button:hover {
    opacity: 1;
  }
  .spin {
    width: 12px;
    height: 12px;
    border-radius: 50%;
    border: 2px solid currentColor;
    border-right-color: transparent;
    animation: turn 0.7s linear infinite;
  }
  @keyframes turn {
    to {
      transform: rotate(360deg);
    }
  }
  @keyframes rise {
    from {
      opacity: 0;
      transform: translate(-50%, 6px);
    }
  }

  /* ── toasts ── */
  .toasts {
    position: fixed;
    right: 22px;
    bottom: 22px;
    z-index: 40;
    display: flex;
    flex-direction: column;
    gap: 6px;
    max-width: 296px;
  }
  .toast {
    display: flex;
    gap: 8px;
    align-items: flex-start;
    padding: 10px 12px;
    border-radius: 14px;
    background: var(--card);
    border: 1px solid var(--panel-line);
    box-shadow: var(--shadow);
    font-size: 11.5px;
    user-select: text;
  }
  .toast.error {
    color: var(--err);
    border-color: var(--err);
  }
</style>
