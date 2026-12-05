<script lang="ts">
  import { game } from './lib/game.svelte'
  import Menu from './lib/Menu.svelte'
  import Lobby from './lib/Lobby.svelte'
  import Arena from './lib/Arena.svelte'
  import Results from './lib/Results.svelte'
  import Practice from './lib/Practice.svelte'
  import Signup from './lib/Signup.svelte'
  import AccountMenu from './lib/AccountMenu.svelte'
  import Leaderboard from './lib/Leaderboard.svelte'
  import Profile from './lib/Profile.svelte'
  import GamePage from './lib/GamePage.svelte'
  import Privacy from './lib/Privacy.svelte'
  import { account } from './lib/account.svelte'
  import { paths, router } from './lib/router.svelte'

  // A new player can put off choosing a username and play as a guest.
  let signupPutOff = $state(false)
  const choosingUsername = $derived(account.status === 'pending' && !signupPutOff)

  function chooseUsername() {
    signupPutOff = false
    router.navigate('/')
  }

  // A match needs the play page: going Back mid-game returns to it.
  $effect(() => {
    if (game.inMatch && router.route.page !== 'play') router.navigate('/', true)
  })
</script>

<header>
  <nav>
    <a class="logo" href="/">last<b>key</b></a>
    {#if !game.inMatch}
      <a href={paths.leaderboard()} aria-current={router.route.page === 'leaderboard' ? 'page' : undefined}>Leaderboard</a>
    {/if}
  </nav>
  {#if game.inMatch}
    {#if game.rtt !== null}<span class="muted ping">{game.rtt} ms</span>{/if}
  {:else}
    <AccountMenu onchoose={choosingUsername && router.route.page === 'play' ? undefined : chooseUsername} />
  {/if}
</header>

<main>
  {#if router.route.page === 'leaderboard'}
    <Leaderboard mode={router.route.mode} />
  {:else if router.route.page === 'profile'}
    {#key router.route.username}<Profile username={router.route.username} />{/key}
  {:else if router.route.page === 'game'}
    <GamePage id={router.route.id} />
  {:else if router.route.page === 'privacy'}
    <Privacy />
  {:else if router.route.page === 'notfound'}
    <section class="notfound">
      <h2>Page not found</h2>
      <p><a href="/">Back to the game</a></p>
    </section>
  {:else if choosingUsername && game.phase === 'menu'}
    <Signup onskip={() => (signupPutOff = true)} />
  {:else if game.phase === 'menu' || game.phase === 'joining'}
    <Menu />
  {:else if game.phase === 'practice'}
    <Practice />
  {:else if game.phase === 'lobby'}
    <Lobby />
  {:else if game.phase === 'over'}
    <Results />
  {:else}
    <Arena />
  {/if}
</main>

{#if !game.inMatch}
  <footer>
    <a href="/privacy">Privacy</a>
  </footer>
{/if}

<style>
  header {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    max-width: 960px;
    margin: 0 auto;
    padding: 1.25rem 16px;
  }
  nav {
    display: flex;
    align-items: baseline;
    gap: 1.5rem;
  }
  nav a {
    color: var(--muted);
    text-decoration: none;
  }
  nav a:hover,
  nav a[aria-current] {
    color: var(--text);
  }
  .logo {
    font-family: var(--font-mono);
    font-size: 1.4rem;
  }
  .logo b {
    color: var(--accent);
  }
  .ping {
    font-family: var(--font-mono);
    font-size: 0.85rem;
  }
  .notfound {
    max-width: 460px;
    margin: 2rem auto 0;
  }
  footer {
    max-width: 960px;
    margin: 0 auto;
    padding: 1rem 16px 2rem;
    font-size: 0.85rem;
  }
  footer a {
    color: var(--muted);
  }
  main {
    max-width: 960px;
    margin: 0 auto;
    padding: 1rem 16px 3rem;
  }
</style>
