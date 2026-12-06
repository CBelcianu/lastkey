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

<svelte:head><title>High scores · LastKey</title></svelte:head>

<section>
  <h2>High scores</h2>
  {#await board}
    <p class="muted">Loading…</p>
  {:then { all, id, r }}
    {#if all.length > 1}
      <nav class="modes">
        {#each all as m (m.id)}
          <a
            class="button"
            href={paths.leaderboard(m.id)}
            class:current={m.id === id}
            aria-current={m.id === id ? 'page' : undefined}>{m.name}</a
          >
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
          <tr><th>Rank</th><th>Name</th><th class="num">Rating</th><th class="num">Games</th><th class="num">Wins</th></tr>
        </thead>
        <tbody>
          {#each r.data.players as p (p.username)}
            <tr class:you={p.username === account.username}>
              <td class="rank">{p.rank}</td>
              <td><a href={paths.profile(p.username)}>{p.username}</a></td>
              <td class="num rating">{p.rating}</td>
              <td class="num muted">{p.games}</td>
              <td class="num muted">{p.wins}</td>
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
    max-width: 760px;
    margin: 1rem auto 0;
  }
  h2 {
    margin: 0 0 2rem;
    text-align: center;
  }
  .modes {
    display: flex;
    flex-wrap: wrap;
    justify-content: center;
    gap: 1rem;
    margin-bottom: 2rem;
  }
  .modes a {
    font-size: 0.7rem;
    background: var(--panel);
    color: var(--muted);
  }
  .modes a.current {
    --b: var(--accent);
    background: var(--button);
    color: var(--text);
  }
  table {
    width: 100%;
    border-collapse: collapse;
  }
  th {
    text-align: left;
    font-family: var(--font-display);
    font-weight: normal;
    font-size: 0.625rem;
    text-transform: uppercase;
    color: var(--muted);
    padding-bottom: 0.75rem;
  }
  th,
  td {
    padding-left: 1rem;
    padding-right: 1rem;
  }
  td {
    padding-top: 0.4rem;
    padding-bottom: 0.4rem;
    font-size: 1.75rem;
  }
  tbody tr:nth-child(odd) td {
    background: var(--panel);
  }
  tbody tr:first-child td {
    color: var(--accent-text);
  }
  .rank,
  td a {
    font-family: var(--font-display);
    font-size: 0.8rem;
  }
  .num {
    text-align: right;
    font-variant-numeric: tabular-nums;
  }
  td a {
    color: inherit;
    text-decoration: none;
  }
  td a:hover {
    text-decoration: underline;
  }
  tbody tr.you td {
    background: var(--button);
  }
  .note {
    margin-top: 1.5rem;
    text-align: center;
  }
  @media (max-width: 560px) {
    th:nth-child(4),
    td:nth-child(4) {
      display: none;
    }
    th,
    td {
      padding-left: 0.5rem;
      padding-right: 0.5rem;
    }
  }
</style>
