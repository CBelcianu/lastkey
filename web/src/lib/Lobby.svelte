<script lang="ts">
  import { game } from './game.svelte'
  import PhoneIcon from './PhoneIcon.svelte'
</script>

<section>
  {#if game.isQuick && game.isDuel}
    <h2>Finding an opponent…</h2>
    <p class="muted">The match starts as soon as someone joins. First to win {game.roundsToWin} rounds.</p>
  {:else if game.isQuick}
    <h2>Finding players…</h2>
    <p class="muted">The game starts when the lobby is full, or shortly after a second player joins.</p>
  {:else}
    <h2>Private room <code>{game.code}</code></h2>
    <p class="muted">
      {game.isDuel
        ? `1v1: first to win ${game.roundsToWin} rounds. Share the code with a friend. The host starts the game.`
        : 'Battle royale. Share the code with friends. The host starts the game.'}
    </p>
  {/if}

  <ul>
    {#each game.players as p (p.id)}
      <li class="px" class:you={p.id === game.you}>
        {p.name}{#if p.touch}<PhoneIcon />{/if}
        {#if !p.signedIn}<span class="muted">· guest</span>{/if}
        {#if p.rating}<span class="rating">{p.rating}{p.provisional ? '?' : ''}</span>{/if}
        {#if p.id === game.host}<span class="muted">· host</span>{/if}
        {#if p.id === game.you}<span class="muted">· you</span>{/if}
      </li>
    {/each}
  </ul>
  <p class="muted">{game.players.length} / {game.maxPlayers} players</p>

  <div class="actions">
    {#if game.isHost}
      <button class="primary" disabled={game.players.length < 2} onclick={() => game.start()}>Start game</button>
    {/if}
    <button onclick={() => game.leave()}>Leave</button>
  </div>
  {#if game.error}<p class="error">{game.error}</p>{/if}
</section>

<style>
  section {
    max-width: 640px;
    margin: 1rem auto 0;
  }
  h2 {
    margin: 0 0 0.75rem;
  }
  code {
    color: var(--text);
    letter-spacing: 0.1em;
  }
  ul {
    list-style: none;
    padding: 0;
    margin: 1.75rem 0 1rem;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(210px, 1fr));
    gap: 1.25rem;
  }
  li {
    margin: 4px;
    background: var(--panel);
    padding: 0.5rem 0.75rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .rating {
    float: right;
    margin-left: 0.4rem;
    font-variant-numeric: tabular-nums;
    color: var(--accent-text);
  }
  li.you {
    --b: var(--accent);
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 1rem;
    margin-top: 1.5rem;
  }
</style>
