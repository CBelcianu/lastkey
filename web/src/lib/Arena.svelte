<script lang="ts">
  import { game } from './game.svelte'
  import TypingText from './TypingText.svelte'
  import Standings from './Standings.svelte'

  const secondsLeft = $derived(
    game.phase === 'countdown'
      ? Math.ceil((game.startAt - game.now) / 1000)
      : Math.max(0, Math.ceil((game.endAt - game.now) / 1000)),
  )
  const opponent = $derived(game.players.find((p) => p.id !== game.you))
  const score = $derived([game.points[game.you] ?? 0, game.points[opponent?.id ?? -1] ?? 0])
  const spectating = $derived(!game.me?.alive)
</script>

<section>
  <div class="status">
    <div>
      <span class="label">Round</span>
      <span class="value">{game.round}</span>
    </div>
    <div class="timer">
      {#if game.phase === 'countdown'}
        <span class="label">Starts in</span>
        <span class="value">{secondsLeft}</span>
      {:else if game.phase === 'running'}
        <span class="label">Time</span>
        <span class="value">{secondsLeft}</span>
      {:else}
        <span class="label">Round over</span>
        <span class="value">0</span>
      {/if}
    </div>
    {#if game.isDuel}
      <div class="alive">
        <span class="label">Score</span>
        <span class="value" aria-label="You {score[0]}, opponent {score[1]}">{score[0]}–{score[1]}</span>
      </div>
    {:else}
      <div class="alive">
        <span class="label">Alive</span>
        <span class="value">{game.players.filter((p) => p.alive).length}<small>/{game.players.length}</small></span>
      </div>
    {/if}
  </div>

  {#if game.disqualified}
    <p class="px banner">Disqualified: {game.disqualified}. Spectating until the game ends.</p>
  {:else if spectating}
    <p class="px banner">You were eliminated. Spectating until the game ends.</p>
  {/if}

  <TypingText
    text={game.text}
    input={game.input}
    dim={game.phase === 'countdown' || spectating}
    ontype={(ch) => game.typeChar(ch)}
    onbackspace={() => game.backspace()}
  />

  {#if game.phase === 'intermission'}
    <div class="round-end">
      {#if game.isDuel}
        <span class={game.roundWinner === game.you ? 'won' : 'cut'}>
          {game.roundWinner === game.you ? 'Round won' : 'Round lost'}
        </span>
      {/if}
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
    gap: 2rem;
  }
  .status {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 1rem;
    align-items: end;
    font-family: var(--font-display);
    text-transform: uppercase;
  }
  .status > div {
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
  }
  .label {
    font-size: 0.625rem;
    color: var(--muted);
  }
  .value {
    font-size: clamp(1.25rem, 4vw, 1.75rem);
  }
  .value small {
    font-size: 0.5em;
    color: var(--muted);
  }
  .timer {
    align-items: center;
  }
  .timer .value {
    font-size: clamp(1.75rem, 6vw, 2.5rem);
    color: var(--accent);
  }
  .alive {
    align-items: flex-end;
  }
  .banner {
    --b: var(--bad);
    margin: 4px;
    padding: 0.6rem 0.9rem;
    background: var(--deep);
    color: var(--bad);
    font-size: 1.5rem;
  }
  .round-end {
    display: flex;
    flex-wrap: wrap;
    gap: 0.4rem 1rem;
    font-size: 1.5rem;
  }
  .won {
    color: var(--accent-text);
  }
  .cut {
    color: var(--bad);
  }
</style>
