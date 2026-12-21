<script lang="ts">
  import { get } from './api'
  import { formatDate, gameModes, modeName, type Profile } from './stats'
  import { paths, router } from './router.svelte'
  import { account } from './account.svelte'
  import RatingChange from './RatingChange.svelte'
  import UsernameForm from './UsernameForm.svelte'
  import DeleteAccount from './DeleteAccount.svelte'
  import ProfileSpeed from './ProfileSpeed.svelte'

  let { username }: { username: string } = $props()

  let renaming = $state(false)
  const data = $derived(Promise.all([gameModes(), get<Profile>(`/api/users/${encodeURIComponent(username)}`)]))
  const own = $derived(account.signedIn && account.username.toLowerCase() === username.toLowerCase())

  function renamed() {
    renaming = false
    router.navigate(paths.profile(account.username), true)
  }
</script>

<svelte:head><title>{username} · LastKey</title></svelte:head>

<section>
  {#await data}
    <p class="muted">Loading…</p>
  {:then [modes, r]}
    {#if !r.ok}
      <h2>{username}</h2>
      <p class="error">{r.status === 404 ? 'There is no player with that name.' : r.error}</p>
    {:else}
      {@const p = r.data}
      <h2>{p.username}</h2>

      {#if own}
        {#if renaming}
          <div class="rename">
            <UsernameForm initial={p.username} submitLabel="Change username" ondone={renamed} oncancel={() => (renaming = false)} />
          </div>
        {:else}
          <button class="quiet" onclick={() => (renaming = true)}>Change username</button>
        {/if}
      {/if}

      {#if p.ratings.length === 0}
        <p class="muted">No rated games yet.</p>
      {:else}
        <div class="ratings">
          {#each p.ratings as rt (rt.mode)}
            <div class="px card">
              <span class="muted">{modeName(modes, rt.mode)}</span>
              <span class="value">{rt.rating}{rt.provisional ? '?' : ''}</span>
              <span class="muted small">{rt.games} games · {rt.wins} wins</span>
            </div>
          {/each}
        </div>
        {#if p.ratings.some((rt) => rt.provisional)}
          <p class="muted small">A "?" marks a rating that is still settling.</p>
        {/if}
      {/if}

      {#if p.stats?.length}<ProfileSpeed stats={p.stats} />{/if}

      <h3>Recent games</h3>
      {#if p.recentGames.length === 0}
        <p class="muted">No games yet.</p>
      {:else}
        <ul class="games">
          {#each p.recentGames as g (g.id)}
            <li>
              <a href={paths.game(g.id)}>#{g.placement} of {g.players}</a>
              <span class="muted">{modeName(modes, g.mode)}{g.rated ? '' : ' · unrated'}</span>
              <span class="muted when">{formatDate(g.endedAt)}</span>
              <span class="delta">
                {#if g.ratingBefore !== undefined && g.ratingAfter !== undefined}
                  <RatingChange before={g.ratingBefore} after={g.ratingAfter} />
                {/if}
              </span>
            </li>
          {/each}
        </ul>
      {/if}

      {#if own}<DeleteAccount />{/if}
    {/if}
  {/await}
</section>

<style>
  section {
    max-width: 640px;
    margin: 2rem auto 0;
  }
  h2 {
    margin: 0 0 1rem;
    text-transform: none; /* a username keeps its case */
    overflow-wrap: anywhere;
  }
  h3 {
    margin: 2.5rem 0 0.75rem;
  }
  .quiet {
    padding: 0.5rem 0.8rem;
    font-size: 0.625rem;
  }
  .rename {
    max-width: 360px;
  }
  .ratings {
    display: flex;
    flex-wrap: wrap;
    gap: 1.25rem;
    margin-top: 1.5rem;
  }
  .card {
    display: grid;
    gap: 0.4rem;
    margin: 4px;
    padding: 0.9rem 1.1rem;
    background: var(--panel);
    min-width: 200px;
  }
  .value {
    font-family: var(--font-display);
    font-size: 1.75rem;
    color: var(--accent-text);
  }
  .small {
    font-size: 1.2rem;
  }
  .games {
    list-style: none;
    padding: 0;
    margin: 0;
  }
  .games li {
    display: grid;
    grid-template-columns: 6rem 1fr auto 8rem;
    gap: 0.75rem;
    padding: 0.4rem 0;
    border-bottom: 2px dashed var(--panel);
  }
  .delta {
    text-align: right;
  }
  @media (max-width: 560px) {
    .games li {
      grid-template-columns: 6rem 1fr auto;
    }
    .when {
      display: none;
    }
  }
</style>
