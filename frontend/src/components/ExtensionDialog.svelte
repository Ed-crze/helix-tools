<script lang="ts">
  import Icon from "./Icon.svelte";
  import { store } from "../lib/store.svelte";

  type Browser = "chrome" | "firefox";
  let tab = $state<Browser>(navigator.userAgent.includes("Firefox") ? "firefox" : "chrome");

  const setup = $derived(store.extension);
  const folder = $derived(setup ? (tab === "chrome" ? setup.chrome : setup.firefox) : "");
  /** The end of the path is the part that matters: "…\HelixTools\browser-extension\chrome". */
  const short = $derived.by(() => {
    const parts = folder.split(/[\\/]/);
    const sep = folder.includes("\\") ? "\\" : "/";
    return parts.length > 4 ? "…" + sep + parts.slice(-3).join(sep) : folder;
  });

  const PAGES: Record<Browser, string> = {
    chrome: "chrome://extensions",
    firefox: "about:debugging#/runtime/this-firefox",
  };
</script>

<div class="scrim" role="presentation" onmousedown={(e) => e.target === e.currentTarget && (store.extensionOpen = false)}>
  <div class="dialog ext" role="dialog" aria-modal="true" aria-labelledby="ext-title">
    <header class="top">
      <h2 id="ext-title">Add to your browser</h2>
      <button class="x" aria-label="Close" onclick={() => (store.extensionOpen = false)}><Icon name="x" size={15} /></button>
    </header>

    <p class="lead">
      Catches downloads, adds <b>Download with Helix Tools</b> to the right-click menu, and puts a Download button on videos.
    </p>

    {#if setup?.seen}
      <p class="seen"><span class="dot"></span>Connected. The extension is already talking to Helix Tools.</p>
    {/if}

    <div class="tabs" role="tablist" aria-label="Browser">
      <button role="tab" aria-selected={tab === "chrome"} class:on={tab === "chrome"} onclick={() => (tab = "chrome")}>Chrome, Edge, Brave, Opera</button>
      <button role="tab" aria-selected={tab === "firefox"} class:on={tab === "firefox"} onclick={() => (tab = "firefox")}>Firefox</button>
    </div>

    <ol class="steps">
      <li>
        <span class="n">1</span>
        <div>
          <p>Type this in the address bar{tab === "chrome" ? " (Edge: edge://extensions)" : ""}:</p>
          <div class="code">
            <code>{PAGES[tab]}</code>
            <button class="cp" aria-label="Copy address" title="Copy" onclick={() => store.copy(PAGES[tab], "Address")}><Icon name="copy" size={13} /></button>
          </div>
        </div>
      </li>
      {#if tab === "chrome"}
        <li>
          <span class="n">2</span>
          <p>Turn on <b>Developer mode</b>. It is a switch at the top right (in Edge, on the left).</p>
        </li>
        <li>
          <span class="n">3</span>
          <div>
            <p>Click <b>Load unpacked</b> and choose this folder:</p>
            <div class="code">
              <code title={folder}>{short || "Preparing…"}</code>
              <button class="hx-btn soft small" disabled={!folder} onclick={() => store.showExtensionFolder("chrome")}><Icon name="folder" size={13} /> Show</button>
            </div>
          </div>
        </li>
      {:else}
        <li>
          <span class="n">2</span>
          <p>Click <b>Load Temporary Add-on…</b></p>
        </li>
        <li>
          <span class="n">3</span>
          <div>
            <p>Choose <b>manifest.json</b> in this folder:</p>
            <div class="code">
              <code title={folder}>{short || "Preparing…"}</code>
              <button class="hx-btn soft small" disabled={!folder} onclick={() => store.showExtensionFolder("firefox")}><Icon name="folder" size={13} /> Show</button>
            </div>
          </div>
        </li>
      {/if}
    </ol>

    <p class="note">
      {#if tab === "chrome"}
        Then pin it from the puzzle-piece menu to keep the Helix button in view.
      {:else}
        Firefox forgets add-ons loaded this way when it closes. A permanent Firefox version comes with the installer.
      {/if}
    </p>

    <footer class="foot">
      <button class="hx-btn pill" onclick={() => (store.extensionOpen = false)}>Done</button>
    </footer>
  </div>
</div>

<style>
  .ext {
    width: min(440px, calc(100vw - 32px));
    gap: 12px;
    padding: 16px;
    border-radius: 22px;
  }
  .top {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }
  h2 {
    font-size: 15px;
    font-weight: 700;
    letter-spacing: -0.01em;
  }
  .x {
    display: grid;
    place-items: center;
    width: 26px;
    height: 26px;
    border-radius: 8px;
    color: var(--text-2);
  }
  .x:hover {
    background: var(--card);
    color: var(--text);
  }
  .lead {
    margin-top: -4px;
    color: var(--text-2);
    font-size: 12px;
    line-height: 1.45;
  }
  b {
    color: var(--text);
    font-weight: 650;
  }
  .seen {
    display: flex;
    align-items: center;
    gap: 7px;
    color: var(--text-2);
    font-size: 11.5px;
  }
  .dot {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: var(--ok);
  }

  .tabs {
    display: flex;
    gap: 2px;
    padding: 2px;
    border-radius: 11px;
    background: var(--card);
  }
  .tabs button {
    flex: 1;
    height: 28px;
    border-radius: 9px;
    color: var(--text-2);
    font-size: 12px;
    font-weight: 600;
  }
  .tabs button:hover {
    color: var(--text);
  }
  .tabs button.on {
    background: var(--tile);
    color: var(--text);
  }

  .steps {
    display: flex;
    flex-direction: column;
    gap: 10px;
    margin: 0;
    padding: 0;
    list-style: none;
  }
  .steps li {
    display: grid;
    grid-template-columns: 22px minmax(0, 1fr);
    gap: 10px;
    align-items: start;
    font-size: 12px;
    line-height: 1.45;
  }
  .steps li > div {
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-width: 0;
  }
  .n {
    display: grid;
    place-items: center;
    width: 22px;
    height: 22px;
    border-radius: 50%;
    background: var(--pill);
    color: var(--pill-text);
    font-size: 11px;
    font-weight: 700;
  }
  .code {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  code {
    flex: 1;
    min-width: 0;
    padding: 7px 10px;
    border-radius: 9px;
    background: var(--card);
    font-family: var(--mono);
    font-size: 11px;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .cp {
    display: grid;
    place-items: center;
    flex: none;
    width: 30px;
    height: 30px;
    border-radius: 9px;
    background: var(--card);
    color: var(--text-2);
  }
  .cp:hover {
    background: var(--card-hover);
    color: var(--text);
  }
  .small {
    flex: none;
    height: 30px;
    padding: 0 11px;
    font-size: 12px;
    background: var(--tile);
  }
  .note {
    color: var(--text-3);
    font-size: 11px;
    line-height: 1.45;
  }
  .foot {
    display: flex;
    justify-content: flex-end;
  }
  .foot :global(.hx-btn) {
    height: 32px;
    padding: 0 16px;
    font-size: 12.5px;
  }
</style>
