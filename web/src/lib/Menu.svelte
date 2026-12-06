<script lang="ts">
  import { game } from './game.svelte'
  import { Mode } from './protocol'
  import { account } from './account.svelte'
  import Logo from './Logo.svelte'

  function loadName() {
    try {
      return localStorage.getItem('name') ?? ''
    } catch {
      return ''
    }
  }

  let name = $state(loadName())
  let code = $state('')
  const busy = $derived(game.phase === 'joining')

  function go(mode: number) {
    account.signinError = ''
    account.notice = ''
    // Signed-in players play under their username; the server ignores this.
    const n = account.signedIn ? account.username : name.trim() || 'anon'
    if (!account.signedIn) {
      try {
        localStorage.setItem('name', n)
      } catch {
        // storage unavailable: the name just isn't remembered
      }
    }
    game.join(mode, n, mode === Mode.Join ? code.trim().toUpperCase() : '')
  }
</script>

<section>
  <h1><Logo animated /></h1>
  <div class="intro">
    <p class="tagline">Last typist standing</p>
    <p class="muted">
      Everyone types the same text. After each round the slowest are eliminated, until one player is left.
    </p>
  </div>

  <div class="controls">
    {#if account.signedIn}
      <p class="playing-as"><span class="muted">Playing as</span> <b>{account.username}</b></p>
    {:else}
      <label class="name">
        <span class="muted">Name</span>
        <input bind:value={name} maxlength="16" placeholder="anon" autocomplete="nickname" />
      </label>
    {/if}

    <button class="primary big" disabled={busy} onclick={() => go(Mode.Quick)}>
      {busy ? 'Finding a game…' : 'Quick play'}
    </button>
    <button disabled={busy} onclick={() => go(Mode.Create)}>Create private room</button>

    <form
      class="join"
      onsubmit={(e) => {
        e.preventDefault()
        if (code.trim()) go(Mode.Join)
      }}
    >
      <input bind:value={code} maxlength="5" placeholder="Room code" aria-label="Room code" />
      <button disabled={busy || !code.trim()}>Join</button>
    </form>

    <button class="practice" disabled={busy} onclick={() => game.practice()}>Practice solo</button>
  </div>

  {#if game.error}
    <p class="error">{game.error}</p>
  {:else if account.signinError}
    <p class="error">{account.signinError}</p>
  {:else if account.notice}
    <p class="muted" role="status">{account.notice}</p>
  {:else if account.status === 'guest'}
    <p class="muted">
      Playing as a guest? <a href={account.signInHref()}>Sign in with Google</a> to get a rating and keep your games.
    </p>
  {/if}
</section>

<style>
  section {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 2.5rem;
    margin-top: 1.5rem;
    text-align: center;
  }
  h1 {
    width: 100%;
    margin: 0;
    display: flex;
    justify-content: center;
  }
  p {
    margin: 0;
  }
  .intro {
    display: grid;
    gap: 0.6rem;
    justify-items: center;
  }
  .tagline {
    font-family: var(--font-display);
    font-size: 1rem;
    line-height: 1.6;
    text-transform: uppercase;
  }
  .intro .muted {
    max-width: 560px;
    font-size: 1.6rem;
    line-height: 1.15;
  }
  .controls {
    display: flex;
    flex-direction: column;
    gap: 1.25rem;
    width: 100%;
    max-width: 420px;
  }
  .name {
    display: grid;
    grid-template-columns: auto 1fr;
    align-items: center;
    gap: 1rem;
    text-align: left;
  }
  .big {
    font-size: 1rem;
    padding: 1.1rem 1.5rem;
  }
  .join {
    display: grid;
    grid-template-columns: 1fr auto;
    gap: 1rem;
  }
  .join input {
    text-transform: uppercase;
  }
  .practice {
    align-self: center;
    margin-top: 0.25rem;
    background: none;
    box-shadow: none;
    color: var(--muted);
    font-size: 0.7rem;
  }
  .practice:hover:not(:disabled) {
    color: var(--text);
  }
  .playing-as {
    font-size: 1.5rem;
  }
  .playing-as b {
    font-family: var(--font-display);
    font-size: 0.75rem;
    font-weight: normal;
    color: var(--accent-text);
  }
  section > p {
    max-width: 560px;
    font-size: 1.4rem;
  }
</style>
