<script lang="ts">
  import { account } from './account.svelte'
  import { router } from './router.svelte'

  let open = $state(false)
  let typed = $state('')
  let busy = $state(false)
  let error = $state('')
  const confirmed = $derived(typed.trim().toLowerCase() === account.username.toLowerCase())

  async function remove(e: SubmitEvent) {
    e.preventDefault()
    busy = true
    error = await account.deleteAccount()
    busy = false
    if (!error) router.navigate('/')
  }
</script>

<section>
  {#if !open}
    <button class="quiet" onclick={() => (open = true)}>Delete account…</button>
  {:else}
    <h3>Delete your account</h3>
    <p class="muted">
      This deletes your account, ratings and sessions now, and can't be undone. Your past games stay in the history as
      "deleted player", with nothing that leads back to you. See <a href="/privacy">Privacy</a>.
    </p>
    <form onsubmit={remove}>
      <label>
        <span class="muted">Type your username, <b>{account.username}</b>, to confirm</span>
        <input bind:value={typed} autocomplete="off" spellcheck="false" aria-label="Your username" />
      </label>
      <div class="actions">
        <button class="danger" disabled={!confirmed || busy}>{busy ? 'Deleting…' : 'Delete my account'}</button>
        <button type="button" onclick={() => ((open = false), (typed = ''), (error = ''))}>Cancel</button>
      </div>
      {#if error}<p class="error" role="alert">{error}</p>{/if}
    </form>
  {/if}
</section>

<style>
  section {
    margin-top: 2.5rem;
    padding-top: 1rem;
    border-top: 2px dashed var(--panel);
  }
  h3 {
    margin: 0 0 0.3rem;
  }
  label {
    display: grid;
    gap: 0.3rem;
    max-width: 360px;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 1rem;
    margin-top: 1.25rem;
  }
  .quiet {
    padding: 0.5rem 0.8rem;
    font-size: 0.625rem;
    background: none;
    box-shadow: none;
    color: var(--muted);
  }
  .quiet:hover {
    color: var(--text);
  }
  .danger {
    --b: var(--bad);
    background: var(--bad);
    color: var(--deep);
  }
  .error {
    color: var(--bad);
  }
</style>
