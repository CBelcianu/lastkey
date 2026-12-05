<script lang="ts">
  import { account } from './account.svelte'
  import { paths } from './router.svelte'

  /** onchoose, if set, offers a new player the username page again. */
  let { onchoose }: { onchoose?: () => void } = $props()
  let error = $state('')

  async function signOut() {
    error = await account.signOut()
  }
</script>

<div class="account">
  {#if account.status === 'guest'}
    <a class="button" href={account.signInHref()}>Sign in</a>
  {:else if account.status === 'pending' && onchoose}
    <button onclick={onchoose}>Choose a username</button>
  {:else if account.status === 'signed-in'}
    <a class="me" href={paths.profile(account.username)}>{account.username}</a>
    <button class="quiet" onclick={signOut}>Sign out</button>
  {/if}
  {#if error}<span class="error" role="alert">{error}</span>{/if}
</div>

<style>
  .account {
    display: flex;
    align-items: baseline;
    gap: 0.75rem;
    font-size: 0.9rem;
  }
  .me {
    font-family: var(--font-mono);
    color: var(--text);
    text-decoration: none;
  }
  .button,
  button {
    padding: 0.35rem 0.8rem;
  }
  .quiet {
    border-color: transparent;
    background: none;
    color: var(--muted);
  }
  .error {
    color: var(--bad);
  }
</style>
