<script lang="ts">
  import Icon from "./Icon.svelte";
  import { store } from "../lib/store.svelte";
  import { BROWSERS, browserLabel } from "../lib/types";

  // Start from the browser already in use, otherwise Firefox (the one that works reliably on Windows).
  let pick = $state<string>(store.settings?.signIn || "firefox");

  const current = $derived(store.settings?.signIn ?? "");
  const why = $derived(store.signInWhy);
  const isBot = $derived(/not a bot/i.test(why));
  // For a bot check the steps below say what to do, so the top line only names the problem.
  const summary = $derived(isBot && !current ? "YouTube wants proof you're not a bot before it allows this download." : why);

  function close() {
    if (!store.signInBusy) store.signInOpen = false;
  }
</script>

<svelte:window onkeydown={(e) => e.key === "Escape" && close()} />

<div class="scrim" role="presentation" onmousedown={(e) => e.target === e.currentTarget && close()}>
  <div class="dialog box" role="dialog" aria-modal="true" aria-labelledby="signin-title">
    <div class="head">
      <div class="badge"><Icon name="alert" size={17} /></div>
      <div>
        <h2 id="signin-title">YouTube needs a sign-in</h2>
        {#if summary}<p class="why">{summary}</p>{/if}
      </div>
    </div>

    {#if isBot && !current}
      <p class="step"><strong>1.</strong> Using a VPN? Turn it off and press <em>Retry</em> on the download. That alone often fixes it.</p>
      <p class="step"><strong>2.</strong> Or use the YouTube sign-in from your browser:</p>
    {:else}
      <p class="step">Use the YouTube sign-in from your browser:</p>
    {/if}

    <div class="browsers" role="radiogroup" aria-label="Browser">
      {#each BROWSERS as b (b.id)}
        <button class="b" class:on={pick === b.id} role="radio" aria-checked={pick === b.id} onclick={() => (pick = b.id)}>
          <span class="bl">{b.label}</span>
          <span class="bn">{b.note}</span>
        </button>
      {/each}
    </div>

    <p class="note">
      Be signed in to YouTube in {browserLabel(pick)}. Its cookies are read on this computer only to fetch the video, and are never sent anywhere else.
    </p>

    <div class="foot">
      <button class="hx-btn quiet" disabled={store.signInBusy} onclick={close}>Not now</button>
      <button class="hx-btn pill" disabled={store.signInBusy} onclick={() => store.useSignIn(pick)}>
        {store.signInBusy ? "Saving…" : `Use ${browserLabel(pick)} & retry`}
      </button>
    </div>
  </div>
</div>

<style>
  .box {
    width: min(420px, calc(100vw - 32px));
    gap: 12px;
    padding: 18px;
    border-radius: 22px;
  }
  .head {
    display: flex;
    align-items: flex-start;
    gap: 12px;
  }
  .badge {
    display: grid;
    flex: none;
    place-items: center;
    width: 34px;
    height: 34px;
    border-radius: 50%;
    background: var(--tile);
    color: var(--warn);
  }
  h2 {
    font-size: 15px;
    font-weight: 700;
  }
  .why {
    margin-top: 3px;
    color: var(--text-2);
    font-size: 12px;
    line-height: 1.4;
  }
  .step {
    font-size: 12.5px;
    line-height: 1.45;
  }
  .step strong {
    margin-right: 2px;
  }
  .browsers {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 6px;
  }
  .b {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 1px;
    padding: 8px 10px;
    border-radius: 12px;
    background: var(--card);
    border: 1.5px solid transparent;
    text-align: left;
    transition: background 0.12s, border-color 0.12s;
  }
  .b:hover {
    background: var(--card-hover);
  }
  .b.on {
    border-color: var(--text);
  }
  .bl {
    font-size: 12.5px;
    font-weight: 650;
  }
  .bn {
    color: var(--text-3);
    font-size: 10.5px;
  }
  .note {
    color: var(--text-3);
    font-size: 11px;
    line-height: 1.4;
  }
  .foot {
    display: flex;
    justify-content: flex-end;
    gap: 6px;
  }
  .foot :global(.hx-btn) {
    height: 32px;
    padding: 0 14px;
    font-size: 12.5px;
  }
</style>
