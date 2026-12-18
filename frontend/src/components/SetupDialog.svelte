<script lang="ts">
  import Icon from "./Icon.svelte";
  import { store } from "../lib/store.svelte";
  import { formatBytes } from "../lib/format";
  import { isMac } from "../lib/platform";

  const prog = $derived(store.toolsProgress);
  const busy = $derived(store.toolsBusy && store.toolsJob === "install");
  const failed = $derived(!store.toolsBusy && prog?.stage === "error");
  const percent = $derived(prog && prog.total > 0 ? Math.min(100, Math.round((prog.downloaded / prog.total) * 100)) : 0);

  const stage = $derived.by(() => {
    if (!prog) return "";
    const what = prog.label || "video tools";
    switch (prog.stage) {
      case "checking":
        return `Getting ready…`;
      case "downloading":
        return `Downloading ${what} · ${percent}%` + (prog.total > 0 ? ` of ${formatBytes(prog.total)}` : "");
      case "verifying":
        return `Checking ${what} is genuine…`;
      case "installing":
        return `Installing ${what}…`;
      default:
        return "";
    }
  });

  // Tools Helix Tools cannot install itself (aria2 on a Mac comes from Homebrew).
  const byHand = $derived(store.tools.filter((t) => !t.installed && !t.auto && t.manual));
  const toInstall = $derived(store.tools.filter((t) => !t.installed && t.auto));
  let checking = $state(false);

  async function checkAgain() {
    checking = true;
    try {
      await store.recheckTools();
    } finally {
      checking = false;
    }
  }

  function close() {
    if (!busy) store.skipSetup();
  }
</script>

<svelte:window onkeydown={(e) => e.key === "Escape" && close()} />

<div class="scrim top-layer" role="presentation" onmousedown={(e) => e.target === e.currentTarget && close()}>
  <div class="dialog box" role="dialog" aria-modal="true" aria-labelledby="setup-title">
    <div class="head">
      <div class="badge"><Icon name="video" size={18} /></div>
      <div>
        <h2 id="setup-title">Set up downloads</h2>
        <p>A one-time step for YouTube, other video sites and torrents.</p>
      </div>
    </div>

    <ul class="tools">
      {#each store.tools as t (t.tool)}
        <li>
          <span class="dot" class:on={t.installed}></span>
          <span class="tn"><strong>{t.label}</strong> <span>{t.purpose}</span></span>
          <span class="st">{t.installed ? "Ready" : t.auto ? "To install" : "Install yourself"}</span>
        </li>
      {/each}
    </ul>

    {#each byHand as t (t.tool)}
      <div class="byhand">
        <p>
          <strong>{t.label}</strong> has no download Helix Tools can install{isMac ? " on a Mac" : ""}. Install it with
          {#if t.manual.startsWith("brew ")}<a href="https://brew.sh" target="_blank" rel="noreferrer">Homebrew</a>{:else}this command{/if}
          in Terminal, then press Check again:
        </p>
        <div class="cmd">
          <code>{t.manual}</code>
          <button class="hx-btn soft small" onclick={() => store.copy(t.manual, "Command")}><Icon name="copy" size={13} /> Copy</button>
        </div>
      </div>
    {/each}

    {#if busy && prog}
      <div class="progress" aria-live="polite">
        <span>{stage}</span>
        <div class="track"><div class="fill" class:pulse={prog.stage !== "downloading"} style="width: {prog.stage === 'downloading' ? percent : 100}%"></div></div>
      </div>
    {:else if failed}
      <p class="err">{prog?.error || "The setup did not finish."}</p>
    {/if}

    <div class="foot">
      <span class="note">{toInstall.length ? `About ${isMac ? 150 : 255} MB. Each file is checked against its published checksum.` : ""}</span>
      <button class="hx-btn quiet" disabled={busy} onclick={close}>Not now</button>
      {#if toInstall.length || !byHand.length}
        <button class="hx-btn pill" disabled={busy} onclick={() => store.installTools()}>
          <Icon name="download" size={14} stroke={2} />
          {busy ? "Setting up…" : failed ? "Try again" : "Set up"}
        </button>
      {:else}
        <button class="hx-btn pill" disabled={checking} onclick={checkAgain}>{checking ? "Checking…" : "Check again"}</button>
      {/if}
    </div>
  </div>
</div>

<style>
  .top-layer {
    z-index: 35;
  }
  .box {
    width: min(420px, calc(100vw - 32px));
    gap: 14px;
    padding: 18px;
    border-radius: 22px;
  }
  .head {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  .badge {
    display: grid;
    flex: none;
    place-items: center;
    width: 36px;
    height: 36px;
    border-radius: 50%;
    background: var(--tile);
  }
  h2 {
    font-size: 15px;
    font-weight: 700;
  }
  .head p {
    color: var(--text-2);
    font-size: 12px;
  }
  .tools {
    list-style: none;
    margin: 0;
    padding: 4px 12px;
    border-radius: 14px;
    background: var(--card);
  }
  .tools li {
    display: grid;
    grid-template-columns: 8px minmax(0, 1fr) auto;
    align-items: center;
    gap: 10px;
    padding: 8px 0;
    font-size: 12px;
  }
  .tools li + li {
    border-top: 1px solid var(--panel-line);
  }
  .dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--warn);
  }
  .dot.on {
    background: var(--ok);
  }
  .tn {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .tn span {
    color: var(--text-3);
  }
  .st {
    color: var(--text-3);
    font-size: 11px;
  }
  .progress {
    display: flex;
    flex-direction: column;
    gap: 6px;
    color: var(--text-2);
    font-size: 12px;
    font-variant-numeric: tabular-nums;
  }
  .track {
    height: 5px;
    border-radius: 5px;
    background: var(--track);
    overflow: hidden;
  }
  .fill {
    height: 100%;
    border-radius: 5px;
    background: var(--fill);
    transition: width 0.3s ease;
  }
  .fill.pulse {
    animation: breathe 1.2s ease-in-out infinite;
  }
  @keyframes breathe {
    50% {
      opacity: 0.45;
    }
  }
  .err {
    color: var(--err);
    font-size: 12px;
    overflow-wrap: anywhere;
  }
  .byhand {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 10px 12px;
    border-radius: 14px;
    background: var(--card);
    color: var(--text-2);
    font-size: 12px;
    line-height: 1.45;
  }
  .byhand a {
    color: var(--text);
  }
  .cmd {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .cmd code {
    flex: 1;
    padding: 6px 10px;
    border-radius: 9px;
    background: var(--tile);
    color: var(--text);
    font: 12px/1.3 ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    user-select: all;
  }
  .foot {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .note {
    flex: 1;
    color: var(--text-3);
    font-size: 11px;
    line-height: 1.35;
  }
  .foot :global(.hx-btn) {
    flex: none;
    height: 32px;
    padding: 0 14px;
    font-size: 12.5px;
  }
</style>
