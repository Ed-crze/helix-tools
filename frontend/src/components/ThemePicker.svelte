<script lang="ts">
  import { THEMES, theme } from "../lib/theme.svelte";

  /** compact: four across, names only (used inside Settings) */
  let { compact = false }: { compact?: boolean } = $props();
</script>

<div class="picker" class:compact role="radiogroup" aria-label="Theme">
  {#each THEMES as t (t.id)}
    <button
      class="opt"
      class:on={theme.current === t.id}
      role="radio"
      aria-checked={theme.current === t.id}
      onclick={() => theme.set(t.id)}
    >
      <!-- data-theme here means the preview is painted with THAT theme's real colours -->
      <span class="preview" data-theme={t.id}>
        <span class="pv-panel">
          <span class="pv-card">
            <i class="pv-thumb"></i>
            <span class="pv-lines"><i></i><i class="short"></i></span>
          </span>
          <span class="pv-bar"><b></b></span>
          <span class="pv-pill"></span>
        </span>
      </span>
      <span class="name">{t.name}</span>
      {#if !compact}<span class="note">{t.note}</span>{/if}
    </button>
  {/each}
</div>

<style>
  .picker {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 8px;
  }
  .compact {
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: 6px;
  }
  .compact .opt {
    padding: 4.5px 4.5px 8px;
    border-radius: 14px;
  }
  .compact .name {
    margin: 4.5px 3px 0;
    font-size: 11.5px;
  }
  .opt {
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: 6px 6px 9px;
    border-radius: 17px;
    background: var(--card);
    text-align: left;
    border: 2px solid transparent;
    transition: background 0.15s, border-color 0.15s;
  }
  .opt:hover {
    background: var(--card-hover);
  }
  .opt.on {
    border-color: var(--text);
  }
  .name {
    margin: 6px 4.5px 0;
    font-weight: 650;
    font-size: 12.5px;
  }
  .note {
    margin: 0 4.5px;
    color: var(--text-3);
    font-size: 10.5px;
  }

  /* the mini window preview */
  .preview {
    display: block;
    padding: 7px;
    border-radius: 12px;
    background: var(--shell);
  }
  .pv-panel {
    display: flex;
    flex-direction: column;
    gap: 4.5px;
    padding: 6px;
    border-radius: 9px;
    background: var(--panel);
    border: 1px solid var(--panel-line);
  }
  .pv-card {
    display: flex;
    align-items: center;
    gap: 4.5px;
    padding: 4px;
    border-radius: 6px;
    background: var(--card);
  }
  .pv-thumb {
    width: 14px;
    height: 14px;
    border-radius: 4.5px;
    background: var(--tile);
  }
  .pv-lines {
    display: flex;
    flex: 1;
    flex-direction: column;
    gap: 2.5px;
  }
  .pv-lines i {
    display: block;
    height: 2.5px;
    border-radius: 2.5px;
    background: var(--text-2);
  }
  .pv-lines i.short {
    width: 55%;
    background: var(--text-3);
  }
  .pv-bar {
    display: block;
    height: 3px;
    border-radius: 3px;
    background: var(--track);
  }
  .pv-bar b {
    display: block;
    width: 62%;
    height: 100%;
    border-radius: 3px;
    background: var(--fill);
  }
  .pv-pill {
    align-self: flex-start;
    width: 23px;
    height: 7px;
    border-radius: 7px;
    background: var(--pill);
  }
</style>
