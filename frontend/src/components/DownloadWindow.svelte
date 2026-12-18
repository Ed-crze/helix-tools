<script lang="ts">
  // The small window for one download, like IDM's: progress, the parts
  // arriving over each connection, its own speed limit, and its buttons.
  import { onMount } from "svelte";
  import { Window } from "@wailsio/runtime";
  import Icon from "./Icon.svelte";
  import { api } from "../lib/api";
  import { categoryMeta, presetLabel, SPEED_LIMITS, speedLimitLabel, type Item } from "../lib/types";
  import { errorMessage, formatBytes, formatEta, formatSpeed, hostOf } from "../lib/format";

  let { id }: { id: string } = $props();
  let item = $state<Item | null>(null);
  let missing = $state(false);
  let note = $state("");
  let imgFailed = $state(false);

  onMount(() => {
    const offUpdate = api.onUpdate((i) => {
      if (i.id === id) item = i;
    });
    const offRemoved = api.onRemoved((gone) => {
      if (gone === id) close();
    });
    api
      .list()
      .then((all) => {
        item = all.find((i) => i.id === id) ?? null;
        missing = !item;
      })
      .catch((e) => (note = errorMessage(e)));
    return () => {
      offUpdate();
      offRemoved();
    };
  });

  const close = () => Window.Close();

  const meta = $derived(item ? categoryMeta(item.category) : null);
  const done = $derived(item?.state === "completed");
  const live = $derived(item?.state === "downloading");
  const waiting = $derived(!!item?.later && (item.state === "queued" || item.state === "paused"));
  const known = $derived(!!item && item.size > 0);
  const percent = $derived(!item ? 0 : done ? 100 : known ? Math.min(100, Math.floor((item.downloaded / item.size) * 100)) : 0);
  const cells = $derived(item?.segments ? [...item.segments].map((c) => Number(c) / 9) : []);
  const limits = $derived(item && item.speedLimit && !SPEED_LIMITS.includes(item.speedLimit) ? [...SPEED_LIMITS, item.speedLimit].sort((a, b) => a - b) : SPEED_LIMITS);

  const status = $derived.by(() => {
    if (!item) return "";
    if (waiting) return "Scheduled";
    if (live && item.phase) return item.phase;
    return { queued: "Waiting for a free slot", downloading: "Downloading", paused: "Paused", completed: "Download complete", failed: "Failed", canceled: "Canceled" }[item.state];
  });

  // The title bar shows the progress, like IDM: "42% song.mp3".
  $effect(() => {
    if (!item) return;
    const title = done ? `Done · ${item.fileName}` : live && known ? `${percent}% ${item.fileName}` : item.fileName;
    Window.SetTitle(title).catch(() => {});
  });

  async function act(fn: () => Promise<unknown>) {
    note = "";
    try {
      await fn();
    } catch (e) {
      note = errorMessage(e);
    }
  }

  function setLimit(e: Event) {
    const bps = Number((e.currentTarget as HTMLSelectElement).value);
    act(() => api.setSpeedLimit(id, bps));
  }
</script>

<main class="win">
  {#if !item}
    <div class="empty">{missing ? "This download is no longer in the list." : note || "Loading…"}</div>
    {#if missing}<div class="btns"><button class="hx-btn pill" onclick={close}>Close</button></div>{/if}
  {:else}
    <header class="head">
      <div class="thumb">
        {#if item.thumbnail && !imgFailed}
          <img src={item.thumbnail} alt="" referrerpolicy="no-referrer" onerror={() => (imgFailed = true)} />
        {:else if meta}
          <Icon name={meta.icon} size={22} stroke={1.5} />
        {/if}
      </div>
      <div class="names">
        <h1 title={item.fileName}>{item.fileName}</h1>
        <p>{[item.site || hostOf(item.url), item.kind === "video" && item.preset ? presetLabel(item.preset) : "", known ? formatBytes(item.size) : ""].filter(Boolean).join(" · ")}</p>
      </div>
    </header>

    <section class="panel">
      <div class="top">
        <span class="pct" class:ok={done}>{percent}%</span>
        <span class="state s-{waiting ? 'later' : item.state}">{status}</span>
      </div>

      {#if cells.length && !done}
        <div class="cells" role="img" aria-label="Parts downloaded so far" style:grid-template-columns="repeat({cells.length}, 1fr)">
          {#each cells as f, i (i)}<span style:--f={f}></span>{/each}
        </div>
      {:else}
        <div class="bar" role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow={percent}>
          <span style:width="{percent}%" class:ok={done}></span>
        </div>
      {/if}

      <dl class="stats">
        <div>
          <dt>Downloaded</dt>
          <dd>{formatBytes(item.downloaded)}{known ? ` of ${formatBytes(item.size)}` : ""}</dd>
        </div>
        <div>
          <dt>Speed</dt>
          <dd>{live ? formatSpeed(item.speed) : "—"}</dd>
        </div>
        <div>
          <dt>Time left</dt>
          <dd>{live ? formatEta(item.etaSeconds) || "—" : "—"}</dd>
        </div>
        <div>
          <dt>{item.kind === "torrent" ? "Peers" : "Connections"}</dt>
          <dd>{item.connections}</dd>
        </div>
      </dl>
    </section>

    {#if !done}
      <label class="limit">
        <span><Icon name="gauge" size={14} stroke={1.6} /> Limit this download</span>
        <select class="select" value={item.speedLimit} onchange={setLimit} aria-label="Limit this download">
          {#each limits as l (l)}<option value={l}>{speedLimitLabel(l)}</option>{/each}
        </select>
      </label>
      {#if item.kind === "video" && item.speedLimit && live}<p class="hint">A video takes a new limit when it next starts.</p>{/if}
    {/if}

    {#if note || (item.state === "failed" && item.error)}<p class="err">{note || item.error}</p>{/if}

    <div class="btns">
      {#if done}
        <button class="hx-btn quiet" onclick={close}>Close</button>
        <button class="hx-btn soft" onclick={() => act(() => api.showInFolder(id))}><Icon name="folder" size={14} /> Show in folder</button>
        <button class="hx-btn pill" onclick={() => act(() => api.openFile(id).then(close))}><Icon name="circleOpen" size={14} /> Open</button>
      {:else if waiting}
        <button class="hx-btn quiet" onclick={close}>Close</button>
        <button class="hx-btn pill" onclick={() => act(() => api.resume(id))}><Icon name="circlePlay" size={14} /> Start now</button>
      {:else if item.state === "downloading" || item.state === "queued"}
        <button class="hx-btn quiet" onclick={() => act(() => api.cancel(id))}>Cancel</button>
        <button class="hx-btn pill" onclick={() => act(() => api.pause(id))}><Icon name="circlePause" size={14} /> Pause</button>
      {:else}
        <button class="hx-btn quiet" onclick={close}>Close</button>
        <button class="hx-btn pill" onclick={() => act(() => api.resume(id))}>
          <Icon name={item.state === "paused" ? "circlePlay" : "circleRetry"} size={14} />
          {item.state === "paused" ? "Resume" : "Retry"}
        </button>
      {/if}
    </div>
  {/if}
</main>

<style>
  .win {
    display: flex;
    flex-direction: column;
    gap: 10px;
    height: 100vh;
    padding: 14px;
    background: var(--shell);
    color: var(--text);
    overflow: hidden;
  }
  .empty {
    flex: 1;
    display: grid;
    place-items: center;
    color: var(--text-2);
  }
  .head {
    display: flex;
    align-items: center;
    gap: 11px;
    min-width: 0;
  }
  .thumb {
    display: grid;
    place-items: center;
    flex: none;
    width: 42px;
    height: 42px;
    border-radius: 12px;
    background: var(--card);
    color: var(--text-2);
    overflow: hidden;
  }
  .thumb img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  .names {
    min-width: 0;
  }
  h1 {
    font-size: 13.5px;
    font-weight: 650;
    letter-spacing: -0.01em;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .names p {
    color: var(--text-3);
    font-size: 11.5px;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .panel {
    display: flex;
    flex-direction: column;
    gap: 9px;
    padding: 12px 13px;
    border-radius: 16px;
    background: var(--panel);
  }
  .top {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
  }
  .pct {
    font-size: 24px;
    font-weight: 700;
    letter-spacing: -0.03em;
    font-variant-numeric: tabular-nums;
  }
  .state {
    color: var(--text-2);
    font-size: 12px;
    font-weight: 600;
  }
  .state.s-paused {
    color: var(--warn);
  }
  .state.s-failed {
    color: var(--err);
  }
  .state.s-completed {
    color: var(--ok);
  }
  .state.s-later {
    color: var(--link);
  }

  /* one cell per slice of the file, filling as its bytes arrive */
  .cells {
    display: grid;
    flex: none;
    gap: 2px;
    height: 18px;
  }
  .cells span {
    border-radius: 3px;
    background: linear-gradient(to top, var(--fill) calc(var(--f) * 100%), var(--track) 0);
  }
  .bar {
    flex: none;
    height: 6px;
    border-radius: 6px;
    background: var(--track);
    overflow: hidden;
  }
  .bar span {
    display: block;
    height: 100%;
    border-radius: 6px;
    background: var(--fill);
    transition: width 0.3s;
  }
  .bar span.ok {
    background: var(--ok);
  }

  .stats {
    display: grid;
    grid-template-columns: 1.6fr 1fr 1fr 0.9fr;
    gap: 8px;
    margin: 0;
  }
  .stats div {
    min-width: 0;
  }
  dt {
    color: var(--text-3);
    font-size: 10.5px;
  }
  dd {
    margin: 1px 0 0;
    font-size: 12px;
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .limit {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 0 2px;
  }
  .limit > span {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    color: var(--text-2);
    font-size: 12px;
  }
  .limit .select {
    width: 130px;
    height: 30px;
  }
  .hint,
  .err {
    margin-top: -4px;
    padding: 0 2px;
    font-size: 11px;
  }
  .hint {
    color: var(--text-3);
  }
  .err {
    color: var(--err);
    overflow-wrap: anywhere;
  }

  .btns {
    display: flex;
    justify-content: flex-end;
    gap: 6px;
    margin-top: auto;
  }
  .btns :global(.hx-btn) {
    height: 32px;
    padding: 0 14px;
    font-size: 12.5px;
  }
</style>
