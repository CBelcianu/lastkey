<script lang="ts">
  import { game } from './lib/game.svelte'
  import Menu from './lib/Menu.svelte'
  import Lobby from './lib/Lobby.svelte'
  import Arena from './lib/Arena.svelte'
  import Results from './lib/Results.svelte'
  import Practice from './lib/Practice.svelte'
</script>

<header>
  <span class="logo">last<b>key</b></span>
  {#if game.rtt !== null && game.phase !== 'menu'}
    <span class="muted ping">{game.rtt} ms</span>
  {/if}
</header>

<main>
  {#if game.phase === 'menu' || game.phase === 'joining'}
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
