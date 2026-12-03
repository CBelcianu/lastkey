<script lang="ts">
  import { game } from './game.svelte'
</script>

<section>
  {#if game.isQuick}
    <h2>Finding players…</h2>
    <p class="muted">The game starts when the lobby is full, or shortly after a second player joins.</p>
  {:else}
    <h2>Private room <code>{game.code}</code></h2>
    <p class="muted">Share the code with friends. The host starts the game.</p>
  {/if}

  <ul>
    {#each game.players as p (p.id)}
      <li class:you={p.id === game.you}>
        {p.name}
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
    max-width: 520px;
    margin: 2rem auto 0;
  }
  h2 {
    margin: 0 0 0.3rem;
  }
  code {
    font-family: var(--font-mono);
    color: var(--accent);
    letter-spacing: 0.08em;
  }
  ul {
    list-style: none;
    padding: 0;
    margin: 1.2rem 0 0.4rem;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(140px, 1fr));
    gap: 0.5rem;
  }
  li {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: 8px;
    padding: 0.5rem 0.75rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .rating {
    float: right;
    margin-left: 0.4rem;
    font-family: var(--font-mono);
    font-variant-numeric: tabular-nums;
    color: var(--accent);
  }
  li.you {
    border-color: var(--you);
  }
  .actions {
    display: flex;
    gap: 0.6rem;
    margin-top: 1rem;
  }
  .error {
    color: var(--bad);
  }
</style>
