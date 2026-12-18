<script lang="ts">
  import Icon from "./Icon.svelte";
  import Logo from "./Logo.svelte";
  import ThemePicker from "./ThemePicker.svelte";
  import { store } from "../lib/store.svelte";
  import { formatSpeed } from "../lib/format";

  let open = $state(false);
  let box: HTMLDivElement | undefined = $state();

  const subtitle = $derived.by(() => {
    const down = store.activeCount ? `${store.activeCount} downloading` : "";
    const conv = store.convertingCount ? `${store.convertingCount} converting` : "";
    if (down && conv) return `${down} · ${conv}`;
    if (down) return `${down} · ${formatSpeed(store.totalSpeed)}`;
    if (conv) return conv;
    if (store.queuedCount) return `${store.queuedCount} waiting in the queue`;
    if (store.counts.all) return `${store.counts.all} download${store.counts.all === 1 ? "" : "s"}`;
    return "Ready when you are";
  });

  function outside(e: MouseEvent) {
    if (open && box && !box.contains(e.target as Node)) open = false;
  }
  function esc(e: KeyboardEvent) {
    if (e.key === "Escape") open = false;
  }
</script>

<svelte:window onclick={outside} onkeydown={esc} />

<header class="top">
  <div class="id">
    <Logo />
    <div class="names">
      <div class="who">Helix Tools</div>
      <div class="sub">{subtitle}</div>
    </div>
  </div>

  <label class="search">
    <Icon name="search" size={14} />
    <input id="search" type="search" placeholder="Search downloads" bind:value={store.query} spellcheck="false" />
  </label>

  <div class="theme" bind:this={box}>
    <button class="themebtn" aria-haspopup="dialog" aria-expanded={open} onclick={() => (open = !open)}>
      <Icon name="palette" size={16} stroke={1.5} />
      <span>Theme</span>
    </button>
    {#if open}
      <div class="pop" role="dialog" aria-label="Choose a theme">
        <ThemePicker />
      </div>
    {/if}
  </div>
</header>

<style>
  .top {
    grid-area: top;
    display: flex;
    align-items: center;
    gap: 20px;
    padding: 14px 22px 9px 17px;
  }
  /* Mac: room for the red, yellow and green window buttons, and the bar drags
     the window (its buttons and fields stay clickable). */
  :global(html.mac) .top {
    padding-left: 84px;
    --wails-draggable: drag;
  }
  :global(html.mac) .top :global(:is(button, input, select, textarea, a, label, [role="button"], [role="menu"], [tabindex])) {
    --wails-draggable: no-drag;
  }
  .id {
    display: flex;
    align-items: center;
    gap: 11px;
    flex: none;
    width: 214px;
  }
  .id > :global(:first-child) {
    flex: none;
  }
  .names {
    min-width: 0;
  }
  .who {
    font-size: 16.5px;
    font-weight: 700;
    letter-spacing: -0.02em;
    line-height: 1.15;
  }
  .sub {
    margin-top: 2px;
    color: var(--text-2);
    font-size: 11px;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .search {
    display: flex;
    align-items: center;
    gap: 8px;
    flex: 0 1 312px;
    height: 33px;
    padding: 0 12px;
    border-radius: 11px;
    background: var(--field);
    color: var(--text-2);
  }
  .search:focus-within {
    outline: 2px solid var(--text);
    outline-offset: 0;
  }
  .search input {
    flex: 1;
    min-width: 0;
    background: none;
    border: 0;
    outline: none;
    color: var(--text);
    font-size: 11.5px;
  }
  .search input::placeholder {
    color: var(--text-3);
  }
  .search input::-webkit-search-cancel-button {
    appearance: none;
  }
  .theme {
    position: relative;
    margin-left: auto;
  }
  .themebtn {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 8px;
    border-radius: 9px;
    font-size: 12.5px;
    font-weight: 500;
  }
  .themebtn:hover,
  .themebtn[aria-expanded="true"] {
    background: var(--field);
  }
  .pop {
    position: absolute;
    right: 0;
    top: calc(100% + 8px);
    z-index: 25;
    width: 304px;
    padding: 9px;
    background: var(--panel);
    border: 1px solid var(--panel-line);
    border-radius: 20px;
    box-shadow: var(--shadow);
  }
</style>
