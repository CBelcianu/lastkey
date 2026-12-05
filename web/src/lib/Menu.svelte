<script lang="ts">
  import { game } from './game.svelte'
  import { Mode } from './protocol'
  import { account } from './account.svelte'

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
  <h1>Last typist standing.</h1>
  <p class="muted">
    Everyone types the same text. After each round the slowest are eliminated, until one player is left.
  </p>

  {#if account.signedIn}
    <p class="playing-as">Playing as <b>{account.username}</b></p>
  {:else}
    <label>
      <span class="muted">Name</span>
      <input bind:value={name} maxlength="16" placeholder="anon" autocomplete="nickname" />
    </label>
    {#if account.status === 'guest'}
      <p class="muted signin">
        Playing as a guest. <a href={account.signInHref()}>Sign in with Google</a> to get a rating and keep your games.
      </p>
    {/if}
  {/if}

  <div class="actions">
    <button class="primary" disabled={busy} onclick={() => go(Mode.Quick)}>
      {busy ? 'Finding a game…' : 'Quick play'}
    </button>
    <button disabled={busy} onclick={() => go(Mode.Create)}>Create private room</button>
  </div>
  <button class="practice" disabled={busy} onclick={() => game.practice()}>Practice solo</button>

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

  {#if game.error}
    <p class="error">{game.error}</p>
  {:else if account.signinError}
    <p class="error">{account.signinError}</p>
  {:else if account.notice}
    <p class="muted" role="status">{account.notice}</p>
  {/if}
</section>

<style>
  section {
    max-width: 460px;
    margin: 2rem auto 0;
    display: grid;
    gap: 1.1rem;
  }
  h1 {
    margin: 0;
    font-size: 2rem;
    line-height: 1.2;
  }
  p {
    margin: 0;
  }
  label {
    display: grid;
    gap: 0.35rem;
  }
  .actions {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 0.6rem;
  }
  .join {
    display: grid;
    grid-template-columns: 1fr auto;
    gap: 0.6rem;
  }
  .join input {
    text-transform: uppercase;
    font-family: var(--font-mono);
  }
  .playing-as b {
    font-family: var(--font-mono);
    color: var(--accent);
  }
  .signin {
    font-size: 0.9rem;
    margin: 0.4rem 0 0;
  }
  .error {
    color: var(--bad);
  }
  @media (max-width: 420px) {
    .actions {
      grid-template-columns: 1fr;
    }
  }
</style>
