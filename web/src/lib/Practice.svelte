<script lang="ts">
  // Solo speed test. Runs entirely in the browser: no server connection.
  // Scoring matches a real match: only the correctly typed prefix counts,
  // so a typo stops your progress until you backspace it.
  import { game } from './game.svelte'
  import TypingText from './TypingText.svelte'
  import { randomWords } from './words'

  const DURATIONS = [15, 30, 60]
  const CHUNK = 100 // words added at a time; more are appended as you near the end

  function load(key: string, fallback: string) {
    try {
      return localStorage.getItem(key) ?? fallback
    } catch {
      return fallback
    }
  }
  function save(key: string, value: string) {
    try {
      localStorage.setItem(key, value)
    } catch {
      // storage unavailable: settings and bests just aren't remembered
    }
  }

  const initialSeconds = Number(load('practice.seconds', '30')) || 30
  let seconds = $state(initialSeconds)
  let text = $state(randomWords(CHUNK))
  let input = $state('')
  let startedAt = $state(0)
  let now = $state(0)
  let done = $state(false)
  let keystrokes = $state(0) // characters typed, not counting backspaces
  let correctKeystrokes = $state(0)
  let best = $state(Number(load(`practice.best.${initialSeconds}`, '0')))
  let newBest = $state(false)

  const elapsed = $derived(startedAt ? Math.min(now - startedAt, seconds * 1000) : 0)
  const remaining = $derived(Math.ceil((seconds * 1000 - elapsed) / 1000))
  const correct = $derived.by(() => {
    let i = 0
    while (i < input.length && input[i] === text[i]) i++
    return i
  })
  const minutes = $derived(elapsed / 60000)
  const wpm = $derived(minutes > 0 ? Math.round(correct / 5 / minutes) : 0)
  const raw = $derived(minutes > 0 ? Math.round(keystrokes / 5 / minutes) : 0)
  const accuracy = $derived(keystrokes ? Math.round((100 * correctKeystrokes) / keystrokes) : 100)

  function reset(newSeconds = seconds) {
    seconds = newSeconds
    save('practice.seconds', String(seconds))
    best = Number(load(`practice.best.${seconds}`, '0'))
    text = randomWords(CHUNK)
    input = ''
    startedAt = 0
    now = 0
    done = false
    keystrokes = 0
    correctKeystrokes = 0
    newBest = false
  }

  function finish() {
    done = true
    if (wpm > best) {
      best = wpm
      newBest = true
      save(`practice.best.${seconds}`, String(wpm))
    }
  }

  $effect(() => {
    if (!startedAt || done) return
    const id = setInterval(() => {
      now = performance.now()
      if (now - startedAt >= seconds * 1000) finish()
    }, 100)
    return () => clearInterval(id)
  })

  function onkeydown(e: KeyboardEvent) {
    if (e.key === 'Tab') {
      e.preventDefault()
      reset()
      return
    }
    if (e.key === 'Escape') {
      game.phase = 'menu'
      return
    }
    if (done || e.ctrlKey || e.metaKey || e.altKey) return
    if (e.key === 'Backspace') {
      e.preventDefault()
      input = input.slice(0, -1)
    } else if (e.key.length === 1 && e.key >= ' ' && e.key <= '~') {
      e.preventDefault()
      if (!startedAt) startedAt = now = performance.now() // the clock starts on the first key
      const i = input.length
      keystrokes++
      if (e.key === text[i]) correctKeystrokes++
      input += e.key
      if (text.length - input.length < 200) text += ' ' + randomWords(CHUNK)
    }
  }
</script>

<svelte:window {onkeydown} />

<section>
  <div class="bar">
    <div class="durations" role="group" aria-label="Test length">
      {#each DURATIONS as d}
        <button class:active={d === seconds} onclick={(e) => (reset(d), e.currentTarget.blur())}>{d}s</button>
      {/each}
    </div>
    {#if !done}
      <span class="live">
        {#if startedAt}<b>{remaining}</b> <span class="muted">{wpm} wpm</span>{:else}<span class="muted"
            >Start typing to begin</span
          >{/if}
      </span>
    {/if}
  </div>

  {#if done}
    <div class="results">
      <div class="big">
        <span class="label muted">wpm</span>
        <span class="value">{wpm}</span>
        {#if newBest}<span class="pb">New personal best</span>{:else if best}<span class="muted"
            >Best: {best}</span
          >{/if}
      </div>
      <dl>
        <div><dt class="muted">accuracy</dt><dd>{accuracy}%</dd></div>
        <div><dt class="muted">raw</dt><dd>{raw}</dd></div>
        <div><dt class="muted">characters</dt><dd>{correct}</dd></div>
        <div><dt class="muted">test</dt><dd>{seconds}s</dd></div>
      </dl>
    </div>
  {:else}
    <TypingText {text} {input} />
  {/if}

  <div class="actions">
    <button class:primary={done} onclick={(e) => (reset(), e.currentTarget.blur())}>
      {done ? 'Try again' : 'Restart'}
    </button>
    <button onclick={() => (game.phase = 'menu')}>Menu</button>
    <span class="muted hint">Tab restarts · Esc for menu</span>
  </div>
</section>

<style>
  section {
    display: grid;
    gap: 2rem;
  }
  .bar {
    display: flex;
    align-items: center;
    gap: 1rem;
    flex-wrap: wrap;
  }
  .durations {
    display: flex;
    gap: 0.75rem;
  }
  .durations button {
    padding: 0.6rem 0.9rem;
    font-size: 0.625rem;
    background: var(--panel);
    color: var(--muted);
  }
  .durations button.active {
    --b: var(--accent);
    background: var(--button);
    color: var(--text);
  }
  .live {
    margin-left: auto;
    font-size: 1.5rem;
    text-transform: uppercase;
  }
  .live b {
    font-family: var(--font-display);
    font-weight: normal;
    color: var(--accent);
    font-size: 1.75rem;
    margin-right: 0.75rem;
  }
  .results {
    display: flex;
    flex-wrap: wrap;
    gap: 2rem 3rem;
    align-items: flex-end;
    min-height: 10rem;
  }
  .big {
    display: grid;
    gap: 0.5rem;
  }
  .label,
  dt {
    font-family: var(--font-display);
    font-size: 0.625rem;
    text-transform: uppercase;
  }
  .value {
    font-family: var(--font-display);
    font-size: 4rem;
    line-height: 1;
    color: var(--accent);
    text-shadow: 4px 4px 0 var(--button);
  }
  .pb {
    color: var(--up);
    text-transform: uppercase;
  }
  dl {
    display: flex;
    flex-wrap: wrap;
    gap: 1rem 2.5rem;
    margin: 0;
  }
  dl div {
    display: grid;
    gap: 0.5rem;
  }
  dd {
    margin: 0;
    font-size: 2.25rem;
    line-height: 1;
  }
  .actions {
    display: flex;
    gap: 1rem;
    align-items: center;
    flex-wrap: wrap;
  }
  .hint {
    margin-left: auto;
    text-transform: uppercase;
  }
</style>
