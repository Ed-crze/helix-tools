<script lang="ts">
  import Icon from "./Icon.svelte";
  import type { IconName } from "../lib/icons";

  let { icon, value, label }: { icon: IconName; value: string; label: string } = $props();
</script>

<div class="stat">
  <div class="chip"><Icon name={icon} size={18} stroke={1.5} /></div>
  <div class="text">
    <div class="value">{value}</div>
    <div class="label">{label}</div>
  </div>
</div>

<style>
  .stat {
    display: flex;
    flex-direction: column;
    justify-content: space-between;
    gap: 12px;
    min-height: 104px;
    padding: 14px 16px 15px;
    border-radius: 20px;
    background: var(--card);
  }
  .chip {
    display: grid;
    place-items: center;
    width: 32px;
    height: 32px;
    border-radius: 50%;
    background: var(--tile);
  }
  .value {
    font-size: clamp(20px, 2.6vw, 26px);
    font-weight: 700;
    letter-spacing: -0.03em;
    line-height: 1.1;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .label {
    margin-top: 4px;
    color: var(--text-2);
    font-size: 12.5px;
  }
</style>
