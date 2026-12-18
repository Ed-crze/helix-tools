<script lang="ts">
  import Icon from "./Icon.svelte";
  import { store } from "../lib/store.svelte";

  const n = $derived(store.updateNotice);
  const busy = $derived(store.toolsBusy && store.toolsJob === "update");
  const prog = $derived(store.toolsProgress);
  const percent = $derived(prog && prog.total > 0 ? Math.min(100, Math.round((prog.downloaded / prog.total) * 100)) : 0);
</script>

{#if n}
  <div class="pop" role="alertdialog" tabindex="-1" aria-labelledby="upd-title" aria-describedby="upd-text">
    <div class="head">
      <span class="badge"><Icon name="retry" size={14} /></span>
      <strong id="upd-title">{n.reason === "new" ? "Update available" : "An update may fix this"}</strong>
      {#if !busy}
        <button class="x" aria-label="Later" onclick={() => (store.updateNotice = null)}><Icon name="x" size={13} /></button>
      {/if}
    </div>
    <p id="upd-text">
      {#if n.reason === "new"}
        yt-dlp {n.latest} is out (you have {n.installed}). Video sites change often, and updating keeps downloads working.
      {:else}
        That video failed in a way a newer yt-dlp usually fixes. Update, then press Retry on the download.
      {/if}
    </p>
    {#if busy}
      <div class="track" aria-label="Updating"><div class="fill" style="width: {prog?.stage === 'downloading' ? percent : 100}%" class:pulse={prog?.stage !== "downloading"}></div></div>
    {:else}
      <div class="acts">
        {#if n.reason === "new"}<button class="hx-btn quiet" onclick={() => store.skipUpdateVersion()}>Skip this version</button>{/if}
        <button class="hx-btn pill" onclick={() => store.updateYtDlp()}>Update</button>
      </div>
    {/if}
  </div>
{/if}

<style>
  .pop {
    position: fixed;
    top: 66px;
    right: 18px;
    z-index: 26;
    display: flex;
    flex-direction: column;
    gap: 8px;
    width: 300px;
    padding: 12px 14px;
    background: var(--panel);
    border: 1px solid var(--panel-line);
    border-radius: 18px;
    box-shadow: var(--shadow);
    animation: drop 0.2s ease-out;
  }
  @keyframes drop {
    from {
      opacity: 0;
      transform: translateY(-6px);
    }
  }
  .head {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 12.5px;
  }
  .badge {
    display: grid;
    place-items: center;
    width: 24px;
    height: 24px;
    border-radius: 50%;
    background: var(--tile);
  }
  strong {
    flex: 1;
  }
  .x {
    display: grid;
    place-items: center;
    width: 22px;
    height: 22px;
    border-radius: 7px;
    color: var(--text-2);
  }
  .x:hover {
    background: var(--card);
    color: var(--text);
  }
  p {
    color: var(--text-2);
    font-size: 11.5px;
    line-height: 1.4;
  }
  .acts {
    display: flex;
    justify-content: flex-end;
    gap: 4px;
  }
  .acts :global(.hx-btn) {
    height: 28px;
    padding: 0 12px;
    font-size: 12px;
  }
  .track {
    height: 4px;
    border-radius: 4px;
    background: var(--track);
    overflow: hidden;
  }
  .fill {
    height: 100%;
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
</style>
