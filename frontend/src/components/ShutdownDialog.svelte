<script lang="ts">
  import Icon from "./Icon.svelte";
  import { store } from "../lib/store.svelte";
</script>

<div class="scrim" role="presentation">
  <div class="dialog off" role="alertdialog" aria-modal="true" aria-labelledby="off-title" aria-describedby="off-text">
    <div class="dialog-head">
      <div class="chip-icon"><Icon name="power" size={17} stroke={1.6} /></div>
      {#if store.shutdownError}
        <h2 id="off-title">Couldn't shut down</h2>
      {:else}
        <h2 id="off-title">Shutting down in <span class="num">{store.shutdownIn}</span> s</h2>
      {/if}
    </div>
    <p id="off-text">
      {#if store.shutdownError}
        The scheduled downloads are done, but the computer could not be shut down: {store.shutdownError}
      {:else}
        The scheduled downloads are done. Save your work in other apps, or cancel to keep the computer on.
      {/if}
    </p>
    <div class="foot">
      <button class="hx-btn pill" onclick={() => store.cancelShutdown()}>{store.shutdownError ? "OK" : "Cancel shutdown"}</button>
    </div>
  </div>
</div>

<style>
  .off {
    width: min(360px, calc(100vw - 32px));
    gap: 12px;
  }
  .num {
    font-variant-numeric: tabular-nums;
  }
  p {
    color: var(--text-2);
    font-size: 12.5px;
    line-height: 1.5;
  }
  .foot {
    display: flex;
    justify-content: flex-end;
  }
</style>
