<script lang="ts">
  import Icon from "./Icon.svelte";
  import { store } from "../lib/store.svelte";
  import { categoryMeta, isSignInCode, presetLabel, speedLimitLabel, type Item } from "../lib/types";
  import { baseName, formatBytes, formatSpeed, formatEta, timeAgo, hostOf } from "../lib/format";
  import type { IconName } from "../lib/icons";

  let { item }: { item: Item } = $props();
  let imgFailed = $state(false);

  const meta = $derived(categoryMeta(item.category));
  const conv = $derived(item.kind === "convert");
  const tor = $derived(item.kind === "torrent");
  const peers = $derived(
    item.connections === 1 ? "1 peer" : `${item.connections} peers` + (item.seeds ? ` · ${item.seeds} with everything` : ""),
  );
  const files = $derived(
    !tor || item.fileCount <= 1 ? "" : item.chosen ? `${item.chosen} of ${item.fileCount} files` : `${item.fileCount} files`,
  );
  const sizeKnown = $derived(conv || item.size > 0);
  const live = $derived(item.state === "downloading");
  const finished = $derived(item.state === "completed");
  const percent = $derived(
    finished ? 100 : conv ? Math.min(99, Math.floor(item.progress * 100)) : sizeKnown ? Math.min(100, Math.floor((item.downloaded / item.size) * 100)) : 0,
  );
  const eta = $derived(formatEta(item.etaSeconds));
  const progressText = $derived(`${formatBytes(item.downloaded)} of ${sizeKnown ? formatBytes(item.size) : "unknown size"}`);

  const pillText = $derived(
    conv
      ? { queued: "Queued", downloading: "Converting", paused: "Stopped", completed: "Converted", failed: "Failed", canceled: "Stopped" }[item.state]
      : { queued: "Queued", downloading: "", paused: "Paused", completed: "Finished", failed: "Failed", canceled: "Canceled" }[item.state],
  );
  const waiting = $derived(item.later && (item.state === "queued" || item.state === "paused"));
  const schedule = $derived(store.settings?.schedule);
  const formatTag = $derived(conv ? (item.format === "opus" ? "Opus" : item.format === "webm" ? "WebM" : item.format.toUpperCase()) : "");

  // The big tile on the right changes with the state, like Pause / Resume in the reference.
  const primary = $derived.by((): { label: string; icon: IconName; run: () => void } => {
    if (conv && (item.state === "downloading" || item.state === "queued")) {
      // FFmpeg cannot pause; stopping throws the unfinished file away.
      return { label: "Stop", icon: "circleStop", run: () => store.cancel(item.id) };
    }
    if (conv && (item.state === "paused" || item.state === "canceled")) {
      return { label: "Start", icon: "circlePlay", run: () => store.resume(item.id) };
    }
    if (waiting) {
      return { label: "Start now", icon: "circlePlay", run: () => store.resume(item.id) };
    }
    switch (item.state) {
      case "downloading":
      case "queued":
        return { label: "Pause", icon: "circlePause", run: () => store.pause(item.id) };
      case "paused":
        return { label: "Resume", icon: "circlePlay", run: () => store.resume(item.id) };
      case "completed":
        return { label: "Open", icon: "circleOpen", run: () => store.openFile(item.id) };
      default:
        return { label: "Retry", icon: "circleRetry", run: () => store.resume(item.id) };
    }
  });

  function openMenu(e: MouseEvent) {
    e.stopPropagation();
    if (store.menu?.id === item.id) {
      store.menu = null;
      return;
    }
    const r = (e.currentTarget as HTMLElement).getBoundingClientRect();
    const height = 296; // about the tallest the menu gets
    const below = r.bottom + 8 + height <= window.innerHeight;
    store.menu = { id: item.id, x: Math.max(8, r.right - 214), y: Math.max(8, below ? r.bottom + 8 : r.top - height - 8) };
  }
</script>

<article class="line">
  <div class="card">
    <div class="thumb" title={meta.name}>
      {#if conv || tor}
        <Icon name={meta.icon} size={27} stroke={1.4} />
        <span class="badge" aria-hidden="true"><Icon name={tor ? "magnet" : "convert"} size={11} stroke={2.2} /></span>
      {:else if item.thumbnail && !imgFailed}
        <img src={item.thumbnail} alt="" loading="lazy" referrerpolicy="no-referrer" onerror={() => (imgFailed = true)} />
      {:else}
        <Icon name={meta.icon} size={27} stroke={1.4} />
      {/if}
    </div>

    <div class="body">
      <div class="head">
        <h3 class="name" title={item.fileName}>{item.fileName}</h3>
        <div class="mini">
          <button title="Show in folder" aria-label="Show in folder" onclick={() => store.showInFolder(item.id)}>
            <Icon name="folder" size={14} stroke={1.6} />
          </button>
          <button
            title="More"
            aria-label="More options"
            aria-haspopup="menu"
            aria-expanded={store.menu?.id === item.id}
            onclick={openMenu}
          >
            <Icon name="kebab" size={14} stroke={2.2} />
          </button>
        </div>
      </div>

      <div class="stats">
        {#if waiting}<span class="pill s-later">Scheduled</span>{:else if pillText}<span class="pill s-{item.state}">{pillText}</span>{/if}
        {#if item.kind === "video" && item.preset}<span class="tag">{presetLabel(item.preset)}</span>{/if}
        {#if conv}<span class="tag">{formatTag}</span>{/if}

        {#if conv}
          {#if live}
            {#if item.speedX > 0}<span class="m"><Icon name="bolt" size={14} stroke={1.5} />{item.speedX.toFixed(1)}× speed</span>{/if}
            {#if eta}<span class="m"><Icon name="clock" size={14} stroke={1.5} />{eta}</span>{/if}
            <span class="m host" title={item.source}>from {baseName(item.source)}</span>
          {:else if finished}
            <span class="m"><Icon name="drive" size={14} stroke={1.5} />{formatBytes(item.size)}</span>
            <span class="m"><Icon name="clock" size={14} stroke={1.5} />{timeAgo(item.completedAt)}</span>
            <span class="m host" title={item.source}>from {baseName(item.source)}</span>
          {:else if item.state === "failed"}
            {#if item.errorCode === "tools-missing"}
              <button class="fix" onclick={() => (store.setupOpen = true)}>Fix</button>
            {/if}
            <span class="m err" title={item.error}>{item.error || "The conversion failed"}</span>
          {:else if item.state === "queued"}
            <span class="m"><Icon name="clock" size={14} stroke={1.5} />Waits for the conversion before it</span>
          {:else}
            <span class="m">Stopped, nothing was saved</span>
          {/if}
        {:else if waiting}
          <span class="m"
            ><Icon name="calendar" size={14} stroke={1.5} />{schedule?.enabled ? `Starts at ${schedule.start}` : "Waiting for you to start it"}</span
          >
          {#if item.downloaded > 0 && sizeKnown}<span class="m"><Icon name="drive" size={14} stroke={1.5} />{progressText}</span>{/if}
        {:else if live && item.phase}
          <span class="m"><Icon name="clock" size={14} stroke={1.5} />{item.phase}</span>
        {:else if live && tor}
          <span class="m"><Icon name="circleDown" size={14} stroke={1.5} />{formatSpeed(item.speed)}</span>
          <span class="m"><Icon name="drive" size={14} stroke={1.5} />{progressText}</span>
          <span class="m"><Icon name="user" size={14} stroke={1.5} />{peers}</span>
          {#if eta}<span class="m"><Icon name="clock" size={14} stroke={1.5} />{eta}</span>{/if}
        {:else if live}
          <span class="m" title={item.speedLimit ? `Limited to ${speedLimitLabel(item.speedLimit)}` : undefined}
            ><Icon name="circleDown" size={14} stroke={1.5} />{formatSpeed(item.speed)}{#if item.speedLimit}<span class="cap">max {speedLimitLabel(item.speedLimit)}</span>{/if}</span
          >
          <span class="m"><Icon name="drive" size={14} stroke={1.5} />{progressText}</span>
          {#if eta}<span class="m"><Icon name="clock" size={14} stroke={1.5} />{eta}</span>{/if}
        {:else if finished}
          <span class="m"><Icon name="drive" size={14} stroke={1.5} />{formatBytes(item.size)}</span>
          <span class="m"><Icon name="clock" size={14} stroke={1.5} />{timeAgo(item.completedAt)}</span>
          {#if files}<span class="m">{files}</span>{/if}
          <span class="m host">{tor ? item.site || "Torrent" : hostOf(item.url)}</span>
        {:else if item.state === "failed"}
          {#if isSignInCode(item.errorCode)}
            <button class="fix" onclick={() => store.offerSignIn(item.error)}>Fix</button>
          {/if}
          <span class="m err" title={item.error}>{item.error || "The download failed"}</span>
        {:else if item.state === "queued"}
          <span class="m"><Icon name="clock" size={14} stroke={1.5} />Waiting for a free slot</span>
        {:else if item.state === "paused"}
          <span class="m"><Icon name="drive" size={14} stroke={1.5} />{progressText}</span>
          {#if !item.resumable}<span class="m warn">server cannot resume, restarts from 0</span>{/if}
        {:else}
          <span class="m">Partial file discarded</span>
        {/if}

        <span class="pct">{percent}%</span>
      </div>

      <div
        class="track"
        role="progressbar"
        aria-label={conv ? "Conversion progress" : "Download progress"}
        aria-valuemin="0"
        aria-valuemax="100"
        aria-valuenow={percent}
      >
        <div
          class="fill s-{item.state}"
          class:indeterminate={live && !sizeKnown}
          style="width: {live && !sizeKnown ? 100 : percent}%"
        ></div>
      </div>
    </div>
  </div>

  <button class="tile" onclick={() => (store.infoId = item.id)}>
    <Icon name="info" size={22} stroke={1.4} />
    <span>Info</span>
  </button>

  <button class="tile" onclick={primary.run}>
    <Icon name={primary.icon} size={22} stroke={1.4} />
    <span>{primary.label}</span>
  </button>
</article>

<style>
  .line {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 84px 84px;
    gap: 9px;
  }

  .card {
    display: grid;
    grid-template-columns: 59px minmax(0, 1fr);
    gap: 12px;
    padding: 9px 14px 11px 9px;
    border-radius: 22px;
    background: var(--card);
  }
  .thumb {
    display: grid;
    place-items: center;
    align-self: center;
    width: 59px;
    height: 59px;
    border-radius: 17px;
    background: var(--tile);
    color: var(--text);
  }

  .thumb {
    position: relative;
  }
  .badge {
    position: absolute;
    right: -3px;
    bottom: -3px;
    display: grid;
    place-items: center;
    width: 19px;
    height: 19px;
    border-radius: 7px;
    border: 2px solid var(--card);
    background: var(--pill);
    color: var(--pill-text);
  }
  .thumb img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    border-radius: 17px;
  }
  .tag {
    display: inline-flex;
    align-items: center;
    height: 17px;
    padding: 0 7px;
    border-radius: 5.5px;
    background: var(--tile);
    color: var(--text-2);
    font-size: 10px;
    font-weight: 650;
  }

  .body {
    display: flex;
    flex-direction: column;
    justify-content: center;
    gap: 5.5px;
    min-width: 0;
  }
  .head {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .name {
    flex: 1;
    min-width: 0;
    font-size: 13.5px;
    font-weight: 550;
    letter-spacing: -0.01em;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .mini {
    display: flex;
    gap: 4.5px;
  }
  .mini button {
    display: grid;
    place-items: center;
    width: 23px;
    height: 23px;
    border-radius: 7px;
    border: 1.5px solid var(--tile);
    color: var(--text-2);
    transition: background 0.15s, color 0.15s;
  }
  .mini button:hover,
  .mini button[aria-expanded="true"] {
    background: var(--tile);
    color: var(--text);
  }

  .stats {
    display: flex;
    align-items: center;
    gap: 4.5px 12px;
    min-height: 19px;
    color: var(--text-2);
    font-size: 11px;
    font-weight: 500;
    font-variant-numeric: tabular-nums;
  }
  .m {
    display: inline-flex;
    align-items: center;
    gap: 4.5px;
    min-width: 0;
    white-space: nowrap;
  }
  .cap {
    margin-left: 3px;
    color: var(--text-3);
  }
  .fix {
    flex: none;
    height: 20px;
    padding: 0 9px;
    border-radius: 999px;
    background: var(--pill);
    color: var(--pill-text);
    font-size: 11px;
    font-weight: 700;
  }
  .fix:hover {
    opacity: 0.85;
  }
  .m.err {
    color: var(--err);
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .m.warn {
    color: var(--warn);
  }
  .m.host {
    overflow: hidden;
    text-overflow: ellipsis;
    color: var(--text-3);
  }
  .pct {
    margin-left: auto;
    color: var(--text);
    font-size: 11px;
    font-weight: 600;
  }

  .pill {
    display: inline-flex;
    align-items: center;
    height: 19px;
    padding: 0 9px;
    border-radius: 999px;
    font-size: 10.5px;
    font-weight: 650;
    border: 1.5px solid currentColor;
    color: var(--text-2);
  }
  .pill.s-completed {
    background: var(--ok);
    border-color: var(--ok);
    color: var(--ok-text);
  }
  .pill.s-paused {
    color: var(--warn);
  }
  .pill.s-failed {
    color: var(--err);
  }
  .pill.s-later {
    color: var(--link);
  }

  .track {
    height: 3px;
    border-radius: 3px;
    background: var(--track);
    overflow: hidden;
  }
  .fill {
    height: 100%;
    border-radius: 3px;
    background: var(--fill);
    transition: width 0.35s ease;
  }
  .fill.s-completed {
    background: var(--ok);
  }
  .fill.s-failed {
    background: var(--err);
  }
  /* Only used when the server did not tell us the size: a sliding block shows activity. */
  .fill.indeterminate {
    background: linear-gradient(90deg, transparent, var(--fill) 40%, var(--fill) 60%, transparent);
    background-size: 50% 100%;
    background-repeat: no-repeat;
    animation: slide 1.4s ease-in-out infinite;
  }
  @keyframes slide {
    from {
      background-position: -50% 0;
    }
    to {
      background-position: 150% 0;
    }
  }

  .tile {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 7px;
    border-radius: 22px;
    background: var(--card);
    font-size: 12.5px;
    font-weight: 500;
    transition: background 0.15s, transform 0.1s;
  }
  .tile:hover {
    background: var(--card-hover);
  }
  .tile:active {
    transform: scale(0.97);
  }
</style>
