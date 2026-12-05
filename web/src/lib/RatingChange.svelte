<script lang="ts">
  /** A rating after a game, and how much it moved. */
  let { before, after }: { before: number; after: number } = $props()
  const delta = $derived(after - before)
</script>

<span class="change">
  {after}
  <span class="delta" class:up={delta > 0} class:down={delta < 0}>({delta > 0 ? '+' : delta < 0 ? '−' : '±'}{Math.abs(delta)})</span>
</span>

<style>
  .change {
    font-family: var(--font-mono);
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  }
  .delta {
    color: var(--muted);
  }
  .delta.up {
    color: var(--up);
  }
  .delta.down {
    color: var(--bad);
  }
</style>
