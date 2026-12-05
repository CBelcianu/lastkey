<script lang="ts">
  import { untrack } from 'svelte'
  import { account, usernameRules } from './account.svelte'

  let {
    initial = '',
    submitLabel,
    ondone,
    oncancel,
  }: { initial?: string; submitLabel: string; ondone?: () => void; oncancel?: () => void } = $props()

  let name = $state(untrack(() => initial)) // a starting value; the field is the player's after that
  let error = $state('')
  let busy = $state(false)
  const valid = $derived(account.validUsername(name.trim()))

  async function submit(e: SubmitEvent) {
    e.preventDefault()
    busy = true
    error = await account.chooseUsername(name.trim())
    busy = false
    if (!error) ondone?.()
  }
</script>

<form onsubmit={submit}>
  <input
    bind:value={name}
    maxlength="16"
    placeholder="username"
    aria-label="Username"
    autocomplete="username"
    spellcheck="false"
  />
  <p class="muted hint">{usernameRules}. Other players see it; you can change it once every 30 days.</p>
  <div class="actions">
    <button class="primary" disabled={busy || !valid}>{busy ? 'Saving…' : submitLabel}</button>
    {#if oncancel}<button type="button" onclick={oncancel}>Cancel</button>{/if}
  </div>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
</form>

<style>
  input {
    width: 100%;
    font-family: var(--font-mono);
  }
  .hint {
    font-size: 0.85rem;
    margin: 0.4rem 0 0;
  }
  .actions {
    display: flex;
    gap: 0.6rem;
    margin-top: 1rem;
  }
  .error {
    color: var(--bad);
  }
</style>
