<script lang="ts">
  import { game } from './game.svelte'
  import TypingText from './TypingText.svelte'
  import Standings from './Standings.svelte'

  const secondsLeft = $derived(
    game.phase === 'countdown'
      ? Math.ceil((game.startAt - game.now) / 1000)
      : Math.max(0, Math.ceil((game.endAt - game.now) / 1000)),
  )
  const spectating = $derived(!game.me?.alive)

  function onkeydown(e: KeyboardEvent) {
    if (e.ctrlKey || e.metaKey || e.altKey) return
    if (e.key === 'Backspace') {
      e.preventDefault()
      game.backspace()
    } else if (e.key.length === 1 && e.key >= ' ' && e.key <= '~') {
      e.preventDefault() // stops space from scrolling and ' / from opening find-in-page
      game.typeChar(e.key)
    }
  }
</script>

<svelte:window {onkeydown} />

<section>
  <div class="status">
    <span>Round {game.round}</span>
    <span class="muted">{game.players.filter((p) => p.alive).length} left</span>
    <span class="timer" class:soon={game.phase === 'countdown'}>
      {#if game.phase === 'countdown'}Starts in {secondsLeft}{:else if game.phase === 'running'}{secondsLeft}s{:else}Round over{/if}
    </span>
  </div>

  {#if game.disqualified}
    <p class="banner">Disqualified: {game.disqualified}. Spectating until the game ends.</p>
  {:else if spectating}
    <p class="banner">You were eliminated. Spectating until the game ends.</p>
  {/if}

  <TypingText text={game.text} input={game.input} dim={game.phase === 'countdown' || spectating} />

  {#if game.phase === 'intermission'}
    <div class="round-end">
      {#each game.lastRound.filter((r) => r.eliminated) as r (r.id)}
        <span class="cut">{game.nameOf(r.id)} eliminated · {r.wpm} wpm</span>
      {/each}
      <span class="muted">Next round starting…</span>
    </div>
  {/if}

  <Standings />
</section>

<style>
  section {
    display: grid;
    gap: 1.5rem;
  }
  .status {
    display: flex;
    gap: 1.25rem;
    align-items: baseline;
    font-family: var(--font-mono);
  }
  .timer {
    margin-left: auto;
    color: var(--accent);
    font-size: 1.4rem;
  }
  .banner {
    margin: 0;
    padding: 0.6rem 0.9rem;
    border-radius: 8px;
    background: var(--bad-bg);
    color: var(--bad);
  }
  .round-end {
    display: flex;
    flex-wrap: wrap;
    gap: 0.4rem 1rem;
  }
  .cut {
    color: var(--bad);
  }
</style>
