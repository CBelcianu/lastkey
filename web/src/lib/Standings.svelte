<script lang="ts">
  import { game } from './game.svelte'
  import PhoneIcon from './PhoneIcon.svelte'

  const total = $derived(Math.max(1, game.text.length))
  const blocks = 24 // progress is shown in whole blocks, like an arcade meter
  const filled = (progress: number) => Math.floor((blocks * progress) / total)
  const alive = $derived(game.players.filter((p) => p.alive).sort((a, b) => b.progress - a.progress))
  const out = $derived(game.players.filter((p) => !p.alive))
</script>

<ol style:--blocks={blocks}>
  {#each alive as p (p.id)}
    <li class:you={p.id === game.you} class:px={p.id === game.you}>
      <span class="name"><span class="text">{p.name}</span>{#if p.touch}<PhoneIcon />{/if}{#if game.isDuel && p.rating}<span
            class="rating">{p.rating}{p.provisional ? '?' : ''}</span
          >{/if}</span>
      <span class="track" aria-hidden="true"><span class="fill" style:width="{(100 * filled(p.progress)) / blocks}%"></span></span>
      <span class="wpm">{p.wpm} wpm</span>
    </li>
  {/each}
</ol>
{#if out.length}
  <p class="muted out">Eliminated <span class="cut">{out.map((p) => p.name).join(' · ')}</span></p>
{/if}

<style>
  ol {
    list-style: none;
    padding: 0;
    margin: 0;
    display: grid;
    gap: 0.9rem;
  }
  li {
    display: grid;
    grid-template-columns: minmax(0, 9rem) 1fr 5.5rem;
    gap: 1.25rem;
    align-items: center;
    margin: 0 4px; /* every row leaves room for the pixel border */
    padding: 0.6rem 1rem;
  }
  li.you {
    --b: var(--accent);
    background: var(--panel);
  }
  .name {
    display: flex;
    flex-wrap: wrap;
    row-gap: 0.4rem;
    align-items: center;
    min-width: 0;
    font-family: var(--font-display);
    font-size: 0.75rem;
  }
  .rating {
    flex-basis: 100%;
    font-size: 0.625rem;
    color: var(--muted);
  }
  .text {
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  /* Blocks with 3px gaps: the mask cuts both the track and the fill. */
  .track {
    height: 18px;
    background: var(--track);
    --cell: calc(100% / var(--blocks));
    mask: repeating-linear-gradient(90deg, #000 0 calc(var(--cell) - 3px), transparent 0 var(--cell));
  }
  .fill {
    display: block;
    height: 100%;
    background: var(--rival);
  }
  .you .fill {
    background: var(--accent);
  }
  .wpm {
    text-align: right;
    font-size: 1.75rem;
    color: var(--muted);
    text-transform: uppercase;
  }
  .you .wpm {
    color: var(--text);
  }
  /* On a phone the meter gets its own line, wide enough for its blocks. */
  @media (max-width: 560px) {
    li {
      grid-template-columns: minmax(0, 1fr) auto;
      gap: 0.5rem 1rem;
    }
    .track {
      grid-column: 1 / -1;
      grid-row: 2;
    }
  }
  .out {
    font-size: 1.5rem;
    margin: 1rem 0 0;
    text-transform: uppercase;
  }
  .cut {
    color: var(--bad);
  }
</style>
