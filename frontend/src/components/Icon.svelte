<script lang="ts">
  import { ICONS, type IconName, type Shape } from "../lib/icons";

  let { name, size = 18, stroke = 1.7 }: { name: IconName; size?: number; stroke?: number } = $props();
  const shapes = $derived(ICONS[name] as Shape[]);
</script>

<svg
  width={size}
  height={size}
  viewBox="0 0 24 24"
  fill="none"
  stroke="currentColor"
  stroke-width={stroke}
  stroke-linecap="round"
  stroke-linejoin="round"
  aria-hidden="true"
>
  {#each shapes as s}
    {#if typeof s === "string"}
      <path d={s} />
    {:else if "c" in s}
      <circle cx={s.c[0]} cy={s.c[1]} r={s.c[2]} />
    {:else}
      <rect x={s.r[0]} y={s.r[1]} width={s.r[2]} height={s.r[3]} rx={s.r[4] ?? 0} />
    {/if}
  {/each}
</svg>
