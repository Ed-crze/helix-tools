<script lang="ts">
  import Icon from "./Icon.svelte";
  import { store } from "../lib/store.svelte";
  import type { IconName } from "../lib/icons";

  const item = $derived(store.menu ? store.items.find((i) => i.id === store.menu!.id) : undefined);
  let armed = $state(false);

  // Forget the "click again to confirm" state whenever the menu closes or moves.
  $effect(() => {
    store.menu;
    armed = false;
  });

  function close() {
    store.menu = null;
  }
  function act(fn: () => void) {
    fn(); // run first: closing clears the menu state the action may still need
    close();
  }

  interface Action {
    label: string;
    icon: IconName;
    danger?: boolean;
    run: () => void;
    confirm?: boolean;
  }

  const actions: Action[] = $derived.by(() => {
    if (!item) return [];
    // Copy what the actions need now, so they keep working after the menu closes.
    const { id, url, state, kind } = item;
    const snapshot = { ...item };
    const list: Action[] = [{ label: "Show in folder", icon: "folder", run: () => store.showInFolder(id) }];
    if (kind !== "convert") list.unshift({ label: "Progress window", icon: "window", run: () => store.openWindow(id) });
    if (kind === "convert") list.push({ label: "Show original", icon: "file", run: () => store.showOriginal(id) });
    else list.push({ label: "Copy link", icon: "copy", run: () => store.copy(url) });
    if (state === "completed" && (item.category === "Video" || item.category === "Music")) {
      list.push({ label: "Convert…", icon: "convert", run: () => store.convertItem(snapshot) });
    }
    if (state !== "completed" && state !== "canceled") {
      list.push({ label: kind === "convert" ? "Stop" : "Cancel and discard", icon: "x", run: () => store.cancel(id) });
    }
    list.push({ label: "Remove from list", icon: "trash", run: () => store.remove(id, false) });
    if (state === "completed") {
      list.push({ label: "Delete file too", icon: "trash", danger: true, confirm: true, run: () => store.remove(id, true) });
    }
    return list;
  });
</script>

<svelte:window onclick={close} onkeydown={(e) => e.key === "Escape" && close()} onwheel={close} onresize={close} />

{#if store.menu && item}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <div class="menu" role="menu" tabindex="-1" style="left: {store.menu.x}px; top: {store.menu.y}px" onclick={(e) => e.stopPropagation()}>
    {#each actions as a (a.label)}
      <button
        role="menuitem"
        class:danger={a.danger}
        onclick={() => {
          if (a.confirm && !armed) armed = true;
          else act(a.run);
        }}
      >
        <Icon name={a.icon} size={14} stroke={1.6} />
        {a.confirm && armed ? "Click again to delete" : a.label}
      </button>
    {/each}
  </div>
{/if}

<style>
  .menu {
    position: fixed;
    z-index: 28;
    width: 167px;
    padding: 4.5px;
    display: flex;
    flex-direction: column;
    background: var(--panel);
    border: 1px solid var(--panel-line);
    border-radius: 14px;
    box-shadow: var(--shadow);
  }
  button {
    display: flex;
    align-items: center;
    gap: 9px;
    padding: 8px 9px;
    border-radius: 9px;
    font-size: 12px;
    font-weight: 500;
    text-align: left;
  }
  button:hover {
    background: var(--card);
  }
  button.danger {
    color: var(--err);
  }
</style>
