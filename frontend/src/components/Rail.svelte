<script lang="ts">
  import Icon from "./Icon.svelte";
  import { store } from "../lib/store.svelte";
  import type { IconName } from "../lib/icons";

  interface Entry {
    label: string;
    icon: IconName;
    on: boolean;
    badge?: number;
    go: () => void;
  }

  const entries: Entry[] = $derived([
    {
      label: "Dashboard",
      icon: "apps",
      on: store.filter === "all" || store.filter.startsWith("cat:"),
      go: () => (store.filter = "all"),
    },
    {
      label: "Active",
      icon: "download",
      on: store.filter === "unfinished",
      badge: store.counts.unfinished,
      go: () => (store.filter = "unfinished"),
    },
    {
      label: "Finished",
      icon: "check",
      on: store.filter === "finished",
      go: () => (store.filter = "finished"),
    },
    { label: "Convert", icon: "convert", on: store.convertOpen, go: () => store.openConvert() },
    {
      label: "Scheduler",
      icon: "calendar",
      on: store.schedulerOpen,
      badge: store.laterCount,
      go: () => (store.schedulerOpen = true),
    },
    {
      label: "Search",
      icon: "search",
      on: false,
      go: () => document.getElementById("search")?.focus(),
    },
    { label: "Settings", icon: "sliders", on: store.settingsOpen, go: () => (store.settingsOpen = true) },
  ]);
</script>

<nav class="rail" aria-label="Main">
  {#each entries as e (e.label)}
    <button class="item" class:on={e.on} aria-current={e.on ? "page" : undefined} onclick={e.go}>
      <span class="ico">
        <Icon name={e.icon} size={18} stroke={1.5} />
        {#if e.badge}<span class="badge">{e.badge > 99 ? "99+" : e.badge}</span>{/if}
      </span>
      <span class="lbl">{e.label}</span>
    </button>
  {/each}
</nav>

<style>
  .rail {
    grid-area: rail;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 6px;
    padding-bottom: 31px;
  }
  .item {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 3px;
    width: 56px;
    padding: 6px 0 5.5px;
    border-radius: 14px;
    color: var(--text-2);
    transition: background 0.15s, color 0.15s;
  }
  .item:hover {
    color: var(--text);
  }
  .item.on {
    background: var(--panel);
    color: var(--text);
  }
  .ico {
    position: relative;
    display: grid;
    place-items: center;
    width: 23px;
    height: 22px;
  }
  .lbl {
    font-size: 10px;
    font-weight: 500;
  }
  .badge {
    position: absolute;
    top: -6px;
    right: -12px;
    min-width: 13px;
    padding: 0 4px;
    border-radius: 7px;
    background: var(--pill);
    color: var(--pill-text);
    font-size: 10px;
    font-weight: 700;
    line-height: 13px;
    text-align: center;
    font-variant-numeric: tabular-nums;
  }
</style>
