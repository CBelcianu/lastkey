<script lang="ts">
  import { game } from './lib/game.svelte'
  import Menu from './lib/Menu.svelte'
  import Lobby from './lib/Lobby.svelte'
  import Arena from './lib/Arena.svelte'
  import Results from './lib/Results.svelte'
  import Practice from './lib/Practice.svelte'
  import Signup from './lib/Signup.svelte'
  import AccountMenu from './lib/AccountMenu.svelte'
  import { account } from './lib/account.svelte'

  // A new player can put off choosing a username and play as a guest.
  let signupPutOff = $state(false)
  const choosingUsername = $derived(account.status === 'pending' && !signupPutOff)
</script>

<header>
  <span class="logo">last<b>key</b></span>
  {#if game.inMatch}
    {#if game.rtt !== null}<span class="muted ping">{game.rtt} ms</span>{/if}
  {:else}
    <AccountMenu onchoose={choosingUsername ? undefined : () => (signupPutOff = false)} />
  {/if}
</header>

<main>
  {#if choosingUsername && game.phase === 'menu'}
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

<style>
  header {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    max-width: 960px;
    margin: 0 auto;
    padding: 1.25rem 16px;
  }
  .logo {
    font-family: var(--font-mono);
    font-size: 1.4rem;
    color: var(--muted);
  }
  .logo b {
    color: var(--accent);
  }
  .ping {
    font-family: var(--font-mono);
    font-size: 0.85rem;
  }
  main {
    max-width: 960px;
    margin: 0 auto;
    padding: 1rem 16px 3rem;
  }
</style>
