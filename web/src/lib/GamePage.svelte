<script lang="ts">
  import { get } from './api'
  import { formatDate, gameModes, modeName, type SavedGame } from './stats'
  import { paths } from './router.svelte'
  import Placements from './Placements.svelte'

  let { id }: { id: string } = $props()

  const data = $derived(Promise.all([gameModes(), get<SavedGame>(`/api/games/${encodeURIComponent(id)}`)]))
</script>

<svelte:head><title>Game · LastKey</title></svelte:head>

<section>
  {#await data}
    <p class="muted">Loading…</p>
  {:then [modes, r]}
    {#if !r.ok}
      <h2>Game</h2>
      <p class="error">
        {r.status === 404 || r.status === 400 ? 'There is no such game. A game that just ended can take a moment to save.' : r.error}
      </p>
    {:else}
      {@const g = r.data}
      <h2>{modeName(modes, g.mode)}</h2>
      <p class="muted">
        {formatDate(g.endedAt)} · {g.players.length} players · {g.rounds}
        {g.rounds === 1 ? 'round' : 'rounds'} · {g.rated ? 'rated' : 'unrated'}
      </p>
      <Placements
        rows={g.players.map((p) => ({
          name: p.name,
          href: p.signedIn ? paths.profile(p.name) : undefined,
          guest: !p.signedIn && !p.deleted,
          deleted: p.deleted,
          disqualified: p.disqualified,
          before: p.ratingBefore,
          after: p.ratingAfter,
        }))}
      />
    {/if}
  {/await}
</section>

<style>
  section {
    max-width: 520px;
    margin: 2rem auto 0;
  }
  h2 {
    margin: 0 0 0.2rem;
  }
  p {
    margin: 0 0 1.2rem;
  }
  .error {
    color: var(--bad);
  }
</style>
