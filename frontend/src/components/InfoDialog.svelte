<script lang="ts">
  import Icon from "./Icon.svelte";
  import { store } from "../lib/store.svelte";
  import { categoryMeta, presetLabel } from "../lib/types";
  import { formatBytes } from "../lib/format";

  const item = $derived(store.infoItem);
  const when = (ms: number) => (ms ? new Date(ms).toLocaleString() : "");
  const QUALITY: Record<string, string> = {
    high: "High quality",
    standard: "Standard quality",
    small: "Small file",
    same: "Same quality",
    smaller: "Smaller file",
    smallest: "Smallest file, up to 720p",
  };

  const rows = $derived.by(() => {
    if (!item) return [];
    const r: { k: string; v: string; mono?: boolean; copy?: boolean }[] = [
      { k: "Status", v: item.state[0].toUpperCase() + item.state.slice(1) },
      { k: "Size", v: item.size > 0 ? `${formatBytes(item.size)}  (${item.size.toLocaleString()} bytes)` : "Unknown" },
      { k: "Saved in", v: item.dir, mono: true },
      ...(item.kind === "convert"
        ? [
            { k: "Made from", v: item.source, mono: true, copy: true },
            { k: "Format", v: [item.format.toUpperCase(), QUALITY[item.quality]].filter(Boolean).join(" · ") },
          ]
        : [{ k: item.kind === "torrent" && /^magnet:/i.test(item.url) ? "Magnet link" : "Source", v: item.url, mono: true, copy: true }]),
      ...(item.kind === "convert"
        ? []
        : item.kind === "torrent"
        ? [
            { k: "Files", v: item.chosen ? `${item.chosen} of ${item.fileCount} chosen` : `${item.fileCount || 1}` },
            { k: "Sharing", v: "Stops when the download is complete" },
          ]
        : item.kind === "video"
        ? [
            { k: "Quality", v: presetLabel(item.preset) },
            { k: "Site", v: item.site || "Video site" },
          ]
        : [
            { k: "Connections", v: String(item.connections) },
            { k: "Resumable", v: item.resumable ? "Yes, the server supports resuming" : "No, a restart begins from zero" },
          ]),
      { k: "Added", v: when(item.addedAt) },
    ];
    if (item.completedAt) r.push({ k: "Finished", v: when(item.completedAt) });
    if (item.error) r.push({ k: "Problem", v: item.error });
    return r;
  });
</script>

{#if item}
  <div class="scrim" role="presentation" onmousedown={(e) => e.target === e.currentTarget && (store.infoId = null)}>
    <div class="dialog box" role="dialog" aria-modal="true" aria-labelledby="info-title">
      <div class="dialog-head">
        <div class="chip-icon"><Icon name={categoryMeta(item.category).icon} size={18} stroke={1.5} /></div>
        <div class="titles">
          <h2 id="info-title" title={item.fileName}>{item.fileName}</h2>
          <p>{item.category}</p>
        </div>
      </div>

      <dl>
        {#each rows as r (r.k)}
          <div class="r">
            <dt>{r.k}</dt>
            <dd class:mono={r.mono}>
              <span class="v">{r.v}</span>
              {#if r.copy}
                <button class="cp" title="Copy" aria-label="Copy" onclick={() => store.copy(r.v, r.k === "Made from" ? "Path" : "Link")}><Icon name="copy" size={14} /></button>
              {/if}
            </dd>
          </div>
        {/each}
      </dl>

      <div class="foot">
        <button class="hx-btn soft" onclick={() => store.showInFolder(item.id)}><Icon name="folder" size={14} /> Show in folder</button>
        <button class="hx-btn pill" onclick={() => (store.infoId = null)}>Close</button>
      </div>
    </div>
  </div>
{/if}

<style>
  .box {
    width: min(468px, calc(100vw - 37px));
  }
  .titles {
    min-width: 0;
  }
  h2 {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  dl {
    margin: 0;
    display: flex;
    flex-direction: column;
    overflow-y: auto;
    border-radius: 17px;
    background: var(--card);
  }
  .r {
    display: grid;
    grid-template-columns: 87px minmax(0, 1fr);
    gap: 11px;
    padding: 9px 14px;
  }
  .r + .r {
    border-top: 1px solid var(--panel-line);
  }
  dt {
    color: var(--text-3);
    font-size: 11.5px;
  }
  dd {
    margin: 0;
    display: flex;
    gap: 6px;
    align-items: flex-start;
    font-size: 12px;
    user-select: text;
  }
  dd.mono {
    font-family: var(--mono);
    font-size: 10.5px;
  }
  .v {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .cp {
    display: grid;
    place-items: center;
    flex: none;
    width: 20px;
    height: 20px;
    border-radius: 6px;
    color: var(--text-2);
  }
  .cp:hover {
    background: var(--tile);
    color: var(--text);
  }
  .foot {
    display: flex;
    justify-content: flex-end;
    gap: 6px;
  }
</style>
