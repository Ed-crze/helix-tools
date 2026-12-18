<script lang="ts">
  let { size = 38 }: { size?: number } = $props();
</script>

<!-- Helix Tools mark: a solid disc (like an avatar) with two helix strands -->
<svg width={size} height={size} viewBox="0 0 40 40" aria-hidden="true">
  <circle cx="20" cy="20" r="20" style="fill: var(--pill)" />
  <g fill="none" style="stroke: var(--pill-text)" stroke-width="2.4" stroke-linecap="round">
    <path d="M14.5 8.5c0 6.5 11 7.5 11 11.5s-11 5-11 11.5" />
    <path d="M25.5 8.5c0 6.5-11 7.5-11 11.5s11 5 11 11.5" opacity="0.55" />
  </g>
  <g style="stroke: var(--pill-text)" stroke-width="1.7" stroke-linecap="round" opacity="0.8">
    <path d="M17 12.6h6M17 27.4h6" />
  </g>
</svg>
