<script lang="ts">
  import { game } from './game.svelte'

  const total = $derived(Math.max(1, game.text.length))
  const alive = $derived(game.players.filter((p) => p.alive).sort((a, b) => b.progress - a.progress))
  const out = $derived(game.players.filter((p) => !p.alive))
</script>

<ol>
  {#each alive as p (p.id)}
    <li class:you={p.id === game.you}>
      <span class="name">{p.name}</span>
      <span class="track"><span class="fill" style:width="{(100 * p.progress) / total}%"></span></span>
      <span class="wpm">{p.wpm}</span>
    </li>
  {/each}
</ol>
{#if out.length}
  <p class="muted out">Eliminated: {out.map((p) => p.name).join(', ')}</p>
{/if}

<style>
  ol {
    list-style: none;
    padding: 0;
    margin: 0;
    display: grid;
    gap: 0.35rem;
  }
  li {
    display: grid;
    grid-template-columns: minmax(0, 8rem) 1fr 3rem;
    gap: 0.75rem;
    align-items: center;
    font-size: 0.9rem;
  }
  .name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .track {
    height: 8px;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: 4px;
    overflow: hidden;
  }
  .fill {
    display: block;
    height: 100%;
    background: var(--muted);
    transition: width 100ms linear; /* smooths the 10 Hz server updates */
  }
  .you .fill {
    background: var(--you);
  }
  .you .name {
    color: var(--you);
    font-weight: 600;
  }
  .wpm {
    text-align: right;
    font-family: var(--font-mono);
    color: var(--muted);
  }
  .out {
    font-size: 0.85rem;
    margin: 0.75rem 0 0;
  }
</style>
