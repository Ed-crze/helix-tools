<script lang="ts">
  import { modKey } from "../lib/platform";
  import Icon from "./Icon.svelte";
  import { store, type Entry } from "../lib/store.svelte";
  import { categoryMeta, isAudioPreset, isSignInCode } from "../lib/types";
  import { formatBytes, formatDuration, hostOf } from "../lib/format";

  let input: HTMLInputElement | undefined = $state();
  let draft = $state("");
  let brokenThumbs = $state<number[]>([]);

  const count = $derived(store.entries.length);
  const ready = $derived(store.readyEntries.length);
  const title = $derived(count > 1 ? `${count} links` : "New download");

  $effect(() => {
    if (count === 0) input?.focus();
  });

  /** Where the file will end up: "Video", "Music", "Documents"… */
  function folder(e: Entry): string {
    if (!e.info) return "";
    if (e.info.kind === "video") return isAudioPreset(e.preset) ? "Music" : "Video";
    return e.info.category || "Other";
  }

  const savesTo = $derived.by(() => {
    const names = [...new Set(store.readyEntries.map(folder))];
    return names.length === 1 ? names[0] : names.length ? "their category folders" : "";
  });

  function submitDraft() {
    if (store.addLinks(draft)) draft = "";
    else if (draft.trim()) store.toast("That does not look like a web link.", "error");
  }

  function onInputPaste(e: ClipboardEvent) {
    if (store.addLinks(e.clipboardData?.getData("text") ?? "")) {
      e.preventDefault();
      draft = "";
    }
  }

  function onKey(e: KeyboardEvent) {
    const typing = e.target instanceof HTMLInputElement || e.target instanceof HTMLSelectElement;
    if (e.key === "Enter" && !typing && ready && !store.starting) {
      e.preventDefault();
      store.startAll();
    }
  }

  const isTorrentLink = (u: string) => /^magnet:/i.test(u) || /\.torrent$/i.test(u);

  const estimate = (n: number) => (n > 0 ? `~${formatBytes(n, true)}` : "size unknown");
</script>

<svelte:window onkeydown={onKey} />

<div class="scrim" role="presentation" onmousedown={(e) => e.target === e.currentTarget && store.closeSheet()}>
  <div class="dialog sheet" role="dialog" aria-modal="true" aria-labelledby="sheet-title">
    <header class="top">
      <h2 id="sheet-title">{title}</h2>
      <button class="x" aria-label="Close" onclick={() => store.closeSheet()}><Icon name="x" size={15} /></button>
    </header>

    {#if count === 0}
      <form
        class="ask"
        onsubmit={(e) => {
          e.preventDefault();
          submitDraft();
        }}
      >
        <Icon name="link" size={15} />
        <input bind:this={input} bind:value={draft} onpaste={onInputPaste} placeholder="Paste a link and press Enter" spellcheck="false" />
      </form>
      <p class="tip">Faster: copy a link anywhere, then press <kbd>{modKey}</kbd> + <kbd>V</kbd> in Helix Tools.</p>
    {:else}
      <div class="list" class:many={count > 1}>
        {#each store.entries as e (e.id)}
          <article class="entry">
            {#if e.status === "checking"}
              <div class="row">
                <div class="thumb sk"></div>
                <div class="meta">
                  <div class="bar sk"></div>
                  <div class="sub">
                    {#if isTorrentLink(e.url)}Finding the torrent's files from other computers…{:else}Checking {hostOf(e.url)}…{/if}
                  </div>
                </div>
                <button class="x small" aria-label="Remove" onclick={() => store.removeEntry(e.id)}><Icon name="x" size={13} /></button>
              </div>
            {:else if e.status === "error"}
              <div class="row">
                <div class="thumb sq err"><Icon name="alert" size={16} /></div>
                <div class="meta">
                  <div class="name" title={e.url}>{hostOf(e.url) || e.url}</div>
                  <div class="sub err-text">{e.info?.error}</div>
                  {#if e.info?.code === "tools-missing"}
                    <button class="link" onclick={() => (store.setupOpen = true)}
                      >{isTorrentLink(e.url) ? "Set up torrent downloads" : "Set up video downloads"}</button
                    >
                  {:else if isSignInCode(e.info?.code)}
                    <button class="link" onclick={() => store.offerSignIn(e.info?.error)}>Use my browser's sign-in</button>
                  {/if}
                </div>
                <button class="x small" aria-label="Remove" onclick={() => store.removeEntry(e.id)}><Icon name="x" size={13} /></button>
              </div>
            {:else if e.info && e.info.kind === "video"}
              {@const info = e.info}
              <div class="row">
                <div class="thumb">
                  {#if info.thumbnail && !brokenThumbs.includes(e.id)}
                    <img src={info.thumbnail} alt="" referrerpolicy="no-referrer" onerror={() => (brokenThumbs = [...brokenThumbs, e.id])} />
                  {:else}
                    <Icon name="video" size={20} />
                  {/if}
                  {#if info.durationSec}<span class="dur">{formatDuration(info.durationSec)}</span>{/if}
                </div>
                <div class="meta">
                  <div class="name two" title={info.title}>{info.title}</div>
                  <div class="sub">{[info.uploader, info.site].filter(Boolean).join(" · ")}</div>
                </div>
                {#if count > 1}
                  <button class="x small" aria-label="Remove" onclick={() => store.removeEntry(e.id)}><Icon name="x" size={13} /></button>
                {/if}
              </div>

              {#if count === 1}
                <div class="opts" role="radiogroup" aria-label="Quality">
                  {#each info.options as o (o.preset)}
                    <button
                      class="opt"
                      class:on={e.preset === o.preset}
                      role="radio"
                      aria-checked={e.preset === o.preset}
                      onclick={() => store.choose(e, o.preset)}
                    >
                      <span class="dot"></span>
                      <span class="ol">{o.label}</span>
                      <span class="od">{o.detail}</span>
                      <span class="os">{estimate(o.size)}</span>
                    </button>
                  {/each}
                </div>
              {:else}
                <label class="pick">
                  <span>Quality</span>
                  <select value={e.preset} onchange={(ev) => store.choose(e, (ev.currentTarget as HTMLSelectElement).value)}>
                    {#each info.options as o (o.preset)}
                      <option value={o.preset}>{o.label} · {o.detail} · {estimate(o.size)}</option>
                    {/each}
                  </select>
                </label>
              {/if}
            {:else if e.info && e.info.kind === "torrent"}
              {@const info = e.info}
              {@const chosen = e.chosen ?? []}
              {@const size = info.files.reduce((n, f, i) => (chosen.includes(i) ? n + f.size : n), 0)}
              <div class="row">
                <div class="thumb sq tor"><Icon name="magnet" size={18} /></div>
                <div class="meta">
                  <div class="name two" title={info.fileName}>{info.fileName}</div>
                  <div class="sub">
                    {formatBytes(size)} · {info.files.length === 1 ? "1 file" : `${chosen.length} of ${info.files.length} files`} · Torrent
                  </div>
                </div>
                {#if count > 1}
                  <button class="x small" aria-label="Remove" onclick={() => store.removeEntry(e.id)}><Icon name="x" size={13} /></button>
                {/if}
              </div>
              {#if info.files.length > 1}
                <div class="files" role="group" aria-label="Files in the torrent">
                  <button class="all" onclick={() => store.toggleAllFiles(e)}>
                    {chosen.length < info.files.length ? "Choose all" : "Only the biggest"}
                  </button>
                  {#each info.files as f, i (i)}
                    <label class="tf" class:off={!chosen.includes(i)}>
                      <input type="checkbox" checked={chosen.includes(i)} onchange={() => store.toggleFile(e, i)} />
                      <span class="tp" title={f.path}>{f.path}</span>
                      <span class="ts">{formatBytes(f.size)}</span>
                    </label>
                  {/each}
                </div>
              {/if}
            {:else if e.info}
              {@const info = e.info}
              {@const meta = categoryMeta(info.category)}
              <div class="row">
                <div class="thumb sq"><Icon name={meta.icon} size={18} /></div>
                <div class="meta">
                  <div class="name" title={info.fileName}>{info.fileName}</div>
                  <div class="sub">
                    {info.size > 0 ? formatBytes(info.size) : "Size unknown"} · {meta.name}{info.resumable ? " · Resumable" : ""}
                  </div>
                </div>
                {#if count > 1}
                  <button class="x small" aria-label="Remove" onclick={() => store.removeEntry(e.id)}><Icon name="x" size={13} /></button>
                {/if}
              </div>
            {/if}
          </article>
        {/each}
      </div>
    {/if}

    <footer class="foot">
      <span class="where">
        {#if savesTo}<Icon name="folder" size={13} /> Saves to {savesTo}{/if}
      </span>
      <button class="hx-btn quiet" onclick={() => store.closeSheet()}>Cancel</button>
      <button
        class="hx-btn soft later"
        disabled={!ready || store.starting}
        title="Add to the scheduler's queue instead of starting now"
        onclick={() => store.startAll(true)}><Icon name="calendar" size={14} /> Later</button
      >
      <button class="hx-btn pill" disabled={!ready || store.starting} onclick={() => store.startAll()}>
        <Icon name="download" size={14} stroke={2} />
        {store.starting ? "Starting…" : ready > 1 ? `Download ${ready}` : "Download"}
      </button>
    </footer>
  </div>
</div>

<style>
  .sheet {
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
  .x.small {
    width: 22px;
    height: 22px;
    flex: none;
    align-self: flex-start;
  }

  .ask {
    display: flex;
    align-items: center;
    gap: 8px;
    height: 38px;
    padding: 0 12px;
    border-radius: 12px;
    background: var(--card);
    color: var(--text-2);
  }
  .ask:focus-within {
    outline: 2px solid var(--text);
  }
  .ask input {
    flex: 1;
    min-width: 0;
    border: 0;
    background: none;
    outline: none;
    color: var(--text);
    font-size: 12.5px;
  }
  .ask input::placeholder {
    color: var(--text-3);
  }
  .tip {
    color: var(--text-3);
    font-size: 11.5px;
  }
  kbd {
    padding: 0 5px;
    border-radius: 5px;
    background: var(--card);
    color: var(--text-2);
    font-family: var(--mono);
    font-size: 10.5px;
  }

  .list {
    display: flex;
    flex-direction: column;
    gap: 8px;
    max-height: min(360px, calc(100vh - 170px));
    overflow-y: auto;
  }
  .entry {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 10px;
    border-radius: 16px;
    background: var(--card);
  }
  .row {
    display: flex;
    align-items: center;
    gap: 10px;
    min-width: 0;
  }
  .thumb {
    position: relative;
    display: grid;
    place-items: center;
    flex: none;
    width: 84px;
    height: 48px;
    border-radius: 10px;
    background: var(--tile);
    color: var(--text-2);
    overflow: hidden;
  }
  .thumb img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  .thumb.sq {
    width: 40px;
    height: 40px;
  }
  .thumb.err {
    color: var(--err);
  }
  .dur {
    position: absolute;
    right: 4px;
    bottom: 4px;
    padding: 0 4px;
    border-radius: 4px;
    background: rgba(0, 0, 0, 0.72);
    color: #fff;
    font-size: 10px;
    font-weight: 600;
    line-height: 15px;
    font-variant-numeric: tabular-nums;
  }
  .meta {
    display: flex;
    flex: 1;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .name {
    font-size: 12.5px;
    font-weight: 600;
    line-height: 1.3;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .name.two {
    display: -webkit-box;
    line-clamp: 2;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
    white-space: normal;
  }
  .sub {
    color: var(--text-3);
    font-size: 11px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .err-text {
    color: var(--err);
    white-space: normal;
    overflow-wrap: anywhere;
  }
  .link {
    align-self: flex-start;
    margin-top: 2px;
    color: var(--link);
    font-size: 11.5px;
    font-weight: 600;
  }
  .link:hover {
    text-decoration: underline;
  }

  .sk {
    background: var(--tile);
    animation: breathe 1.2s ease-in-out infinite;
  }
  .bar.sk {
    width: 70%;
    height: 10px;
    border-radius: 5px;
  }
  @keyframes breathe {
    50% {
      opacity: 0.45;
    }
  }

  .opts {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .opt {
    display: grid;
    grid-template-columns: 14px 56px 1fr auto;
    align-items: center;
    gap: 8px;
    height: 30px;
    padding: 0 10px;
    border-radius: 9px;
    text-align: left;
    font-size: 12px;
    transition: background 0.12s;
  }
  .opt:hover {
    background: var(--card-hover);
  }
  .opt.on {
    background: var(--tile);
  }
  .dot {
    width: 12px;
    height: 12px;
    border-radius: 50%;
    border: 1.5px solid var(--text-3);
  }
  .opt.on .dot {
    border: 4px solid var(--text);
  }
  .ol {
    font-weight: 650;
  }
  .od {
    color: var(--text-3);
  }
  .os {
    color: var(--text-2);
    font-variant-numeric: tabular-nums;
  }

  .thumb.tor {
    color: var(--link);
  }
  .files {
    display: flex;
    flex-direction: column;
    gap: 1px;
    max-height: 196px;
    margin-top: 8px;
    padding: 4px;
    border-radius: 12px;
    background: var(--panel);
    overflow-y: auto;
  }
  .all {
    align-self: flex-end;
    padding: 3px 8px 4px;
    color: var(--link);
    font-size: 11px;
    font-weight: 600;
  }
  .all:hover {
    text-decoration: underline;
  }
  .tf {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    align-items: center;
    gap: 8px;
    min-height: 28px;
    padding: 0 8px;
    border-radius: 8px;
    font-size: 11.5px;
    cursor: pointer;
  }
  .tf:hover {
    background: var(--card);
  }
  .tf input {
    margin: 0;
    accent-color: var(--pill);
  }
  .tf.off {
    color: var(--text-3);
  }
  .tp {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .ts {
    color: var(--text-3);
    font-variant-numeric: tabular-nums;
  }
  .pick {
    display: flex;
    align-items: center;
    gap: 10px;
    font-size: 11.5px;
    color: var(--text-3);
  }
  .pick select {
    flex: 1;
    min-width: 0;
    height: 30px;
    padding: 0 8px;
    border: 0;
    border-radius: 9px;
    background: var(--tile);
    color: var(--text);
    font: inherit;
    font-size: 12px;
  }

  .foot {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .where {
    display: inline-flex;
    flex: 1;
    align-items: center;
    gap: 6px;
    min-width: 0;
    color: var(--text-3);
    font-size: 11.5px;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .foot :global(.hx-btn) {
    height: 32px;
    padding: 0 14px;
    font-size: 12.5px;
  }
</style>
