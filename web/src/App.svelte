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
  import Logo from './lib/Logo.svelte'
  import { account } from './lib/account.svelte'
  import { paths, router } from './lib/router.svelte'

  // A new player can put off choosing a username and play as a guest.
  let signupPutOff = $state(false)
  const choosingUsername = $derived(account.status === 'pending' && !signupPutOff)
  // The menu shows the big logo, so the header leaves out the small one.
  const onMenu = $derived(
    router.route.page === 'play' && !choosingUsername && (game.phase === 'menu' || game.phase === 'joining'),
  )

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
    {#if !onMenu}<a class="logo" href="/" aria-label="LastKey home"><Logo /></a>{/if}
    {#if !game.inMatch}
      <a href={paths.leaderboard()} aria-current={router.route.page === 'leaderboard' ? 'page' : undefined}>High scores</a>
    {/if}
  </nav>
  {#if game.inMatch}
    {#if game.rtt !== null}<span class="muted ping">Ping {game.rtt} ms</span>{/if}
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
    flex-wrap: wrap;
    gap: 1rem;
    justify-content: space-between;
    align-items: center;
    max-width: 1040px;
    min-height: 5rem;
    margin: 0 auto;
    padding: 1.5rem 16px 0;
  }
  nav {
    display: flex;
    align-items: center;
    gap: 1.75rem;
    font-family: var(--font-display);
    font-size: 0.75rem;
    text-transform: uppercase;
  }
  nav a {
    color: var(--muted);
    text-decoration: none;
  }
  nav a:hover,
  nav a[aria-current] {
    color: var(--text);
  }
  .ping {
    text-transform: uppercase;
  }
  .notfound {
    max-width: 460px;
    margin: 2rem auto 0;
  }
  footer {
    max-width: 1040px;
    margin: 0 auto;
    padding: 1rem 16px 2rem;
    text-transform: uppercase;
  }
  footer a {
    color: var(--muted);
  }
  main {
    max-width: 1040px;
    margin: 0 auto;
    padding: 2rem 16px 3rem;
  }
</style>
