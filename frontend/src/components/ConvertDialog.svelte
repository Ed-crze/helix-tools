<script lang="ts">
  import Icon from "./Icon.svelte";
  import { store } from "../lib/store.svelte";
  import { baseName, formatBytes, formatDuration } from "../lib/format";
  import type { MediaFile } from "../lib/types";

  const count = $derived(store.convertEntries.length);
  const fmt = $derived(store.chosenFormat);
  const quality = $derived(fmt ? store.qualityFor(fmt) : "");
  const audioFormats = $derived(store.formats.filter((f) => f.audio));
  const videoFormats = $derived(store.formats.filter((f) => !f.audio));

  /** Ready files the chosen format can use, and those it cannot (they are left in the window). */
  const usable = $derived(store.convertReady.filter((e) => (fmt?.audio ? e.file?.hasAudio : e.file?.hasVideo)));
  const unusable = $derived(store.convertReady.length - usable.length);
  const checking = $derived(store.convertEntries.some((e) => e.status === "checking"));

  const title = $derived(count > 1 ? `Convert ${count} files` : "Convert");

  function skipNote(): string {
    if (!unusable || !fmt) return "";
    const files = unusable === 1 ? "1 file has" : `${unusable} files have`;
    return fmt.audio ? `${files} no sound and will be skipped` : `${files} no picture and will be skipped`;
  }

  function describe(f: MediaFile): string {
    const kind = f.hasVideo ? "Video" : "Sound only";
    return [f.durationSec ? formatDuration(f.durationSec) : "", f.size ? formatBytes(f.size) : "", kind].filter(Boolean).join(" · ");
  }

  function why(f: { audio: boolean }): string {
    return f.audio ? "None of these files has sound" : "None of these files has a picture";
  }

  function onKey(e: KeyboardEvent) {
    const typing = e.target instanceof HTMLInputElement || e.target instanceof HTMLSelectElement;
    if (e.key === "Enter" && !typing && usable.length && !store.converting && !store.setupOpen) {
      e.preventDefault();
      store.startConvert();
    }
  }
</script>

<svelte:window onkeydown={onKey} />

<div class="scrim" role="presentation" onmousedown={(e) => e.target === e.currentTarget && store.closeConvert()}>
  <div class="dialog conv" role="dialog" aria-modal="true" aria-labelledby="convert-title">
    <header class="top">
      <h2 id="convert-title">{title}</h2>
      <button class="x" aria-label="Close" onclick={() => store.closeConvert()}><Icon name="x" size={15} /></button>
    </header>

    {#if count === 0}
      <button class="pick" onclick={() => store.chooseConvertFiles()}>
        <span class="pick-ico"><Icon name="convert" size={20} stroke={1.6} /></span>
        <span class="pick-main">Choose video or audio files</span>
        <span class="pick-sub">or drop them anywhere on this window</span>
      </button>
    {:else}
      <div class="files">
        {#each store.convertEntries as e (e.id)}
          <div class="file">
            <div class="ico" class:err={e.status === "error"}>
              {#if e.status === "checking"}
                <span class="spin" aria-hidden="true"></span>
              {:else if e.status === "error"}
                <Icon name="alert" size={16} />
              {:else}
                <Icon name={e.file?.hasVideo ? "video" : "music"} size={16} stroke={1.6} />
              {/if}
            </div>
            <div class="meta">
              <div class="name" title={e.path}>{e.file?.name || baseName(e.path)}</div>
              {#if e.status === "checking"}
                <div class="sub">Reading the file…</div>
              {:else if e.status === "error"}
                <div class="sub err-text">{e.error}</div>
                {#if e.code === "tools-missing"}
                  <button class="link" onclick={() => (store.setupOpen = true)}>Set up the video tools</button>
                {/if}
              {:else if e.file}
                <div class="sub">{describe(e.file)}</div>
              {/if}
            </div>
            <button class="x small" aria-label="Remove {e.file?.name || baseName(e.path)}" onclick={() => store.removeConvertFile(e.id)}>
              <Icon name="x" size={13} />
            </button>
          </div>
        {/each}
      </div>
      <button class="link add" onclick={() => store.chooseConvertFiles()}><Icon name="plus" size={13} stroke={2} /> Add files</button>
    {/if}

    {#if store.formats.length}
      <div class="choose">
        {#each [{ label: "Audio", list: audioFormats }, { label: "Video", list: videoFormats }] as group (group.label)}
          <div class="grp" role="radiogroup" aria-label="{group.label} formats">
            <span class="k">{group.label}</span>
            <div class="chips">
              {#each group.list as f (f.id)}
                {@const able = store.canMake(f)}
                <button
                  class="chip"
                  class:on={fmt?.id === f.id}
                  role="radio"
                  aria-checked={fmt?.id === f.id}
                  disabled={!able}
                  title={able ? f.note : why(f)}
                  onclick={() => store.chooseFormat(f.id)}>{f.label}</button
                >
              {/each}
            </div>
          </div>
        {/each}

        {#if fmt && fmt.qualities.length}
          <div class="grp" role="radiogroup" aria-label="Quality">
            <span class="k">Quality</span>
            <div class="seg">
              {#each fmt.qualities as q (q.id)}
                <button
                  class:on={quality === q.id}
                  role="radio"
                  aria-checked={quality === q.id}
                  onclick={() => store.chooseQuality(fmt.id, q.id)}>{q.label}</button
                >
              {/each}
            </div>
          </div>
        {/if}

        <p class="note">
          {#if skipNote()}<span class="warn">{skipNote()}</span>{:else if fmt}{fmt.label} · {fmt.note}{/if}
        </p>
      </div>
    {/if}

    <footer class="foot">
      <span class="where"><Icon name="folder" size={13} /> Saves next to the original</span>
      <button class="hx-btn quiet" onclick={() => store.closeConvert()}>Cancel</button>
      <button class="hx-btn pill" disabled={!usable.length || store.converting || checking} onclick={() => store.startConvert()}>
        <Icon name="convert" size={14} stroke={2} />
        {store.converting ? "Starting…" : usable.length > 1 ? `Convert ${usable.length}` : "Convert"}
      </button>
    </footer>
  </div>
</div>

<style>
  .conv {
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
  }

  .pick {
    display: grid;
    justify-items: center;
    gap: 3px;
    padding: 20px 12px 18px;
    border-radius: 16px;
    border: 1.5px dashed var(--panel-line);
    background: var(--card);
    transition: background 0.15s;
  }
  .pick:hover {
    background: var(--card-hover);
  }
  .pick-ico {
    display: grid;
    place-items: center;
    width: 38px;
    height: 38px;
    margin-bottom: 5px;
    border-radius: 12px;
    background: var(--pill);
    color: var(--pill-text);
  }
  .pick-main {
    font-size: 12.5px;
    font-weight: 650;
  }
  .pick-sub {
    color: var(--text-3);
    font-size: 11px;
  }

  .files {
    display: flex;
    flex-direction: column;
    gap: 6px;
    max-height: min(220px, calc(100vh - 330px));
    overflow-y: auto;
  }
  .file {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 8px 8px 9px;
    border-radius: 14px;
    background: var(--card);
  }
  .ico {
    display: grid;
    place-items: center;
    flex: none;
    width: 34px;
    height: 34px;
    border-radius: 10px;
    background: var(--tile);
    color: var(--text-2);
  }
  .ico.err {
    color: var(--err);
  }
  .meta {
    display: flex;
    flex: 1;
    flex-direction: column;
    gap: 1px;
    min-width: 0;
  }
  .name {
    font-size: 12.5px;
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .sub {
    color: var(--text-3);
    font-size: 11px;
    font-variant-numeric: tabular-nums;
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
    display: inline-flex;
    align-items: center;
    gap: 4px;
    align-self: flex-start;
    color: var(--link);
    font-size: 11.5px;
    font-weight: 600;
  }
  .link:hover {
    text-decoration: underline;
  }
  .add {
    margin-top: -4px;
  }

  .choose {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding-top: 2px;
  }
  .grp {
    display: grid;
    grid-template-columns: 50px minmax(0, 1fr);
    align-items: center;
    gap: 8px;
  }
  .k {
    color: var(--text-3);
    font-size: 11.5px;
    font-weight: 500;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 5px;
  }
  .chip {
    height: 27px;
    padding: 0 11px;
    border-radius: 9px;
    background: var(--card);
    color: var(--text-2);
    font-size: 12px;
    font-weight: 650;
    transition: background 0.12s, color 0.12s;
  }
  .chip:hover:not(:disabled) {
    background: var(--card-hover);
    color: var(--text);
  }
  .chip.on {
    background: var(--pill);
    color: var(--pill-text);
  }
  .chip:disabled {
    opacity: 0.35;
    cursor: not-allowed;
  }
  .seg {
    display: flex;
    gap: 2px;
    padding: 2px;
    border-radius: 10px;
    background: var(--card);
    justify-self: start;
  }
  .seg button {
    height: 25px;
    padding: 0 10px;
    border-radius: 8px;
    color: var(--text-2);
    font-size: 11.5px;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
  }
  .seg button:hover {
    color: var(--text);
  }
  .seg button.on {
    background: var(--tile);
    color: var(--text);
  }
  .note {
    min-height: 15px;
    padding-left: 58px;
    color: var(--text-3);
    font-size: 11px;
  }
  .warn {
    color: var(--warn);
  }

  .spin {
    width: 14px;
    height: 14px;
    border-radius: 50%;
    border: 2px solid var(--track);
    border-top-color: var(--text);
    animation: turn 0.8s linear infinite;
  }
  @keyframes turn {
    to {
      transform: rotate(360deg);
    }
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
