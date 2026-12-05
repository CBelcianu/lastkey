<script lang="ts">
  import { game } from './game.svelte'
  import { account } from './account.svelte'
  import { get } from './api'
  import { paths } from './router.svelte'
  import type { SavedGame } from './stats'
  import Placements from './Placements.svelte'
  import RatingChange from './RatingChange.svelte'

  const myPlace = $derived(game.placements.indexOf(game.you) + 1)

  // The game as saved, with rating changes. Saving happens in the
  // background on the server, so ask a few times before giving up (no
  // database, or the save failed: then there is simply nothing to show).
  const firstAskMs = 800
  const retryMs = 2000
  const asks = 6
  let saved = $state<SavedGame | null>(null)

  $effect(() => {
    const id = game.gameId
    saved = null
    if (!id) return
    let stopped = false
    let timer = 0
    const ask = async (left: number) => {
      const r = await get<SavedGame>(`/api/games/${encodeURIComponent(id)}`)
      if (stopped) return
      if (r.ok) saved = r.data
      else if (r.status === 404 && left > 1) timer = window.setTimeout(() => ask(left - 1), retryMs)
    }
    timer = window.setTimeout(() => ask(asks), firstAskMs)
    return () => {
      stopped = true
      clearTimeout(timer)
    }
  })

  const rows = $derived(
    game.standings.map((p, i) => {
      const s = saved?.players[i]
      return {
        name: p.name,
        href: p.signedIn ? paths.profile(p.name) : undefined,
        guest: !p.signedIn,
        disqualified: s?.disqualified ?? false,
        you: game.placements[i] === game.you,
        before: s?.ratingBefore,
        after: s?.ratingAfter,
      }
    }),
  )
  const mine = $derived(myPlace > 0 ? saved?.players[myPlace - 1] : undefined)
</script>

<section>
  {#if game.disqualified}
    <h2>You were disqualified.</h2>
    <p class="muted sub">Reason: {game.disqualified}.</p>
  {:else if myPlace === 1}
    <h2>You won.</h2>
  {:else}
    <h2>You placed #{myPlace} of {game.placements.length}.</h2>
  {/if}

  <p class="muted sub rating">
    {#if mine?.ratingBefore !== undefined && mine?.ratingAfter !== undefined}
      Rating {mine.ratingBefore} → <RatingChange before={mine.ratingBefore} after={mine.ratingAfter} />
    {:else if saved && account.signedIn && !saved.rated}
      {game.isQuick
        ? 'Unrated: a game needs at least two signed-in players to count.'
        : "Unrated: private rooms don't count toward ratings."}
    {:else if account.status === 'guest' && game.isQuick}
      <a href={account.signInHref()}>Sign in</a> to get a rating for games like this.
    {/if}
  </p>

  <Placements {rows} />

  <div class="actions">
    <button class="primary" onclick={() => game.playAgain()}>
      {game.isQuick ? 'Play again' : `Back to room ${game.code}`}
    </button>
    <button onclick={() => game.leave()}>Menu</button>
    {#if saved}<a class="details" href={paths.game(saved.id)}>Game details</a>{/if}
  </div>
</section>

<style>
  section {
    max-width: 460px;
    margin: 2rem auto 0;
  }
  h2 {
    margin: 0;
  }
  .sub {
    margin: 0.2rem 0 0;
  }
  .rating {
    min-height: 1.5em; /* no jump when the rating arrives */
    margin-bottom: 1rem;
  }
  .actions {
    display: flex;
    align-items: center;
    gap: 0.6rem;
    margin-top: 1.5rem;
  }
  .details {
    margin-left: auto;
    font-size: 0.9rem;
  }
</style>
