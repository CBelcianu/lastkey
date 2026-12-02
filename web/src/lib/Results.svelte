<script lang="ts">
  import { game } from './game.svelte'

  const myPlace = $derived(game.placements.indexOf(game.you) + 1)
</script>

<section>
  {#if game.disqualified}
    <h2>You were disqualified.</h2>
    <p class="muted dq">Reason: {game.disqualified}.</p>
  {:else if myPlace === 1}
    <h2>You won.</h2>
  {:else}
    <h2>You placed #{myPlace} of {game.placements.length}.</h2>
  {/if}

  <ol>
    {#each game.placements as id, i (id)}
      <li class:you={id === game.you} class:winner={i === 0}>
        <span class="place">#{i + 1}</span>
        {game.placementNames[i]}
      </li>
    {/each}
  </ol>

  <div class="actions">
    <button class="primary" onclick={() => game.playAgain()}>
      {game.isQuick ? 'Play again' : `Back to room ${game.code}`}
    </button>
    <button onclick={() => game.leave()}>Menu</button>
  </div>
</section>

<style>
  section {
    max-width: 460px;
    margin: 2rem auto 0;
  }
  h2 {
    margin: 0 0 1rem;
  }
  .dq {
    margin: -0.5rem 0 1rem;
  }
  ol {
    list-style: none;
    padding: 0;
    margin: 0;
    display: grid;
    gap: 0.3rem;
  }
  li {
    display: flex;
    gap: 0.75rem;
    padding: 0.4rem 0.75rem;
    border-radius: 6px;
  }
  li.winner {
    background: var(--surface);
    color: var(--accent);
    font-weight: 600;
  }
  li.you {
    outline: 1px solid var(--you);
  }
  .place {
    width: 2.5rem;
    font-family: var(--font-mono);
    color: var(--muted);
  }
  .actions {
    display: flex;
    gap: 0.6rem;
    margin-top: 1.5rem;
  }
</style>
