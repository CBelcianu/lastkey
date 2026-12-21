<script lang="ts">
  // Solo speed test. Scoring matches a real match: only the correctly typed
  // prefix counts, so a typo stops your progress until you backspace it.
  //
  // Signed-in players' runs are scored by the server, which picks the text,
  // so their results can count on their profile. Guests' runs stay in the
  // browser. Either way the screen counts as you type, for the live numbers.
  import { untrack } from 'svelte'
  import { account } from './account.svelte'
  import { game } from './game.svelte'
  import * as P from './protocol'
  import TypingText from './TypingText.svelte'
  import { randomWords } from './words'
  import { practiceLengths } from './stats'

  const CHUNK = 100 // words added at a time in a guest's run; more are appended as you near the end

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

  const server = account.signedIn // decided once: a run doesn't switch midway

  const initialSeconds = Number(load('practice.seconds', '30')) || 30
  let seconds = $state(initialSeconds)
  let localText = $state(server ? '' : randomWords(CHUNK))
  let input = $state('')
  let startedAt = $state(0)
  let now = $state(0)
  let done = $state(false)
  let keystrokes = $state(0) // characters typed, not counting backspaces
  let correctKeystrokes = $state(0)
  let best = $state(Number(load(`practice.best.${initialSeconds}`, '0')))
  let newBest = $state(false)

  const text = $derived(server ? game.practiceText : localText)
  const elapsed = $derived(startedAt ? Math.min(now - startedAt, seconds * 1000) : 0)
  const remaining = $derived(Math.ceil((seconds * 1000 - elapsed) / 1000))
  const correct = $derived.by(() => {
    let i = 0
    while (i < input.length && input[i] === text[i]) i++
    return i
  })
  const minutes = $derived(elapsed / 60000)
  const wpm = $derived(minutes > 0 ? Math.round(correct / 5 / minutes) : 0)

  /** The run's result: the server's score in a server run, else what the
   *  browser counted. Null while the server is still scoring. */
  const result = $derived.by(() => {
    if (!server) {
      return {
        wpm,
        accuracy: keystrokes ? Math.round((100 * correctKeystrokes) / keystrokes) : 100,
        raw: minutes > 0 ? Math.round(keystrokes / 5 / minutes) : 0,
        correct,
      }
    }
    const end = game.practiceEnd
    if (!end) return null
    return {
      wpm: end.wpm,
      accuracy: Math.round(end.accuracy / 100),
      raw: Math.round(end.typed / 5 / (seconds / 60)),
      correct: end.correct,
    }
  })
  const notCounted = $derived(server ? game.disqualified : '')

  $effect(() => {
    if (server) untrack(() => game.startPractice(seconds))
    return () => game.dropConnection() // leaving the screen drops the run
  })

  // The lengths on offer come from the server. Until they do, or if they
  // can't, the length last used is the only one shown.
  let lengths = $state<number[]>([])
  practiceLengths().then((offered) => {
    lengths = offered
    if (offered.length && !offered.includes(seconds)) reset(offered[0]) // no longer offered
  })

  function reset(newSeconds = seconds) {
    seconds = newSeconds
    save('practice.seconds', String(seconds))
    best = Number(load(`practice.best.${seconds}`, '0'))
    if (server) game.startPractice(seconds)
    else localText = randomWords(CHUNK)
    input = ''
    startedAt = 0
    now = 0
    done = false
    keystrokes = 0
    correctKeystrokes = 0
    newBest = false
  }

  // A best counts once the run is scored, and not if it was disqualified.
  $effect(() => {
    if (!done || !result || notCounted) return
    const score = result.wpm
    untrack(() => {
      if (score > best) {
        best = score
        newBest = true
        save(`practice.best.${seconds}`, String(score))
      }
    })
  })

  $effect(() => {
    if (!startedAt || done) return
    const id = setInterval(() => {
      now = performance.now()
      if (now - startedAt >= seconds * 1000) {
        done = true
        if (server) game.endPractice()
      }
    }, 100)
    return () => clearInterval(id)
  })

  function onkeydown(e: KeyboardEvent) {
    if (e.key === 'Tab') {
      e.preventDefault()
      reset()
    } else if (e.key === 'Escape') {
      game.phase = 'menu'
    }
  }

  function type(ch: string) {
    if (done || input.length >= text.length) return // includes a server run whose text hasn't arrived
    if (!startedAt) startedAt = now = performance.now() // the clock starts on the first key
    keystrokes++
    if (ch === text[input.length]) correctKeystrokes++
    input += ch
    if (server) game.practiceKey(ch.charCodeAt(0))
    else if (text.length - input.length < 200) localText += ' ' + randomWords(CHUNK)
  }

  function backspace() {
    if (done || !input) return
    input = input.slice(0, -1)
    if (server) game.practiceKey(P.BACKSPACE)
  }
</script>

<svelte:window {onkeydown} />

<section>
  <div class="bar">
    <div class="durations" role="group" aria-label="Test length">
      {#each lengths.length ? lengths : [seconds] as d}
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

  {#if game.error}
    <p class="error" role="alert">{game.error}</p>
  {/if}

  {#if done && notCounted}
    <div class="results">
      <p class="notcounted">This run doesn't count: {notCounted}.</p>
    </div>
  {:else if done && !result}
    <div class="results">
      <p class="muted scoring">Scoring…</p>
    </div>
  {:else if done && result}
    <div class="results">
      <div class="big">
        <span class="label muted">wpm</span>
        <span class="value">{result.wpm}</span>
        {#if newBest}<span class="pb">New personal best</span>{:else if best}<span class="muted"
            >Best: {best}</span
          >{/if}
      </div>
      <dl>
        <div><dt class="muted">accuracy</dt><dd>{result.accuracy}%</dd></div>
        <div><dt class="muted">raw</dt><dd>{result.raw}</dd></div>
        <div><dt class="muted">characters</dt><dd>{result.correct}</dd></div>
        <div><dt class="muted">test</dt><dd>{seconds}s</dd></div>
      </dl>
    </div>
  {:else}
    <TypingText {text} {input} ontype={type} onbackspace={backspace} />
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
  .scoring,
  .notcounted {
    font-size: 1.5rem;
    text-transform: uppercase;
    align-self: center;
  }
  .notcounted {
    color: var(--bad);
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
  @media (pointer: coarse) {
    .hint {
      display: none; /* keyboard shortcuts */
    }
  }
</style>
