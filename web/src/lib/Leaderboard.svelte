<script lang="ts">
  import { get } from './api'
  import { gameModes, type Leaderboard } from './stats'
  import { paths } from './router.svelte'
  import { account } from './account.svelte'

  let { mode }: { mode: string } = $props()

  const modes = gameModes()
  // The board for the mode in the address, or the first mode.
  const board = $derived(
    modes.then(async (all) => {
      const id = mode || all[0]?.id
      if (!id) return { all, id: '', r: null }
      return { all, id, r: await get<Leaderboard>(`/api/leaderboard/${encodeURIComponent(id)}`) }
    }),
  )
</script>

<svelte:head><title>Leaderboard · LastKey</title></svelte:head>

<section>
  <h2>Leaderboard</h2>
  {#await board}
    <p class="muted">Loading…</p>
  {:then { all, id, r }}
    {#if all.length > 1}
      <nav class="modes">
        {#each all as m (m.id)}
          <a href={paths.leaderboard(m.id)} class:current={m.id === id}>{m.name}</a>
        {/each}
      </nav>
    {/if}
    {#if !r}
      <p class="muted">Leaderboards aren't available on this server.</p>
    {:else if !r.ok}
      <p class="error">{r.status === 404 ? 'There is no such game mode.' : r.error}</p>
    {:else if r.data.players.length === 0}
      <p class="muted">
        Nobody is ranked yet. Players appear here once their rating has settled, after about ten rated games.
      </p>
    {:else}
      <table>
        <thead>
          <tr><th class="num">#</th><th>Player</th><th class="num">Rating</th><th class="num">Games</th><th class="num">Wins</th></tr>
        </thead>
        <tbody>
          {#each r.data.players as p (p.username)}
            <tr class:you={p.username === account.username}>
              <td class="num muted">{p.rank}</td>
              <td><a href={paths.profile(p.username)}>{p.username}</a></td>
              <td class="num rating">{p.rating}</td>
              <td class="num">{p.games}</td>
              <td class="num">{p.wins}</td>
            </tr>
          {/each}
        </tbody>
      </table>
      <p class="muted note">Ranked by a cautious estimate of skill, so a few lucky wins don't top the board.</p>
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
  }
  .modes {
    display: flex;
    gap: 1rem;
    margin-bottom: 1rem;
  }
  .modes a {
    color: var(--muted);
    text-decoration: none;
  }
  .modes a.current {
    color: var(--text);
    font-weight: 600;
  }
  table {
    width: 100%;
    border-collapse: collapse;
  }
  th {
    text-align: left;
    font-weight: normal;
    color: var(--muted);
    font-size: 0.85rem;
  }
  th,
  td {
    padding: 0.4rem 0.5rem;
    border-bottom: 1px solid var(--border);
  }
  .num {
    text-align: right;
    font-variant-numeric: tabular-nums;
  }
  .rating {
    font-family: var(--font-mono);
  }
  td a {
    color: var(--text);
  }
  tr.you td {
    background: var(--surface);
  }
  .note {
    font-size: 0.85rem;
  }
  .error {
    color: var(--bad);
  }
</style>
