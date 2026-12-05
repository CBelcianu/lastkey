<script lang="ts">
  import UsernameForm from './UsernameForm.svelte'

  let { onskip }: { onskip: () => void } = $props()
</script>

<section>
  <h2>Choose a username</h2>
  <p class="muted">
    You're signed in with Google. Pick the name you'll play and be ranked under. Your Google name and email are never
    shown or stored (see <a href="/privacy">Privacy</a>).
  </p>
  <UsernameForm submitLabel="Start playing" oncancel={onskip} />
</section>

<style>
  section {
    max-width: 460px;
    margin: 2rem auto 0;
  }
  h2 {
    margin: 0 0 0.3rem;
  }
  p {
    margin: 0 0 1.2rem;
  }
</style>
