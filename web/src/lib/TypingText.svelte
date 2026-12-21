<script lang="ts">
  let {
    text,
    input,
    dim = false,
    ontype,
    onbackspace,
  }: {
    text: string
    input: string
    dim?: boolean
    ontype: (ch: string) => void
    onbackspace: () => void
  } = $props()

  const chars = $derived([...text])
  let box: HTMLDivElement
  let field: HTMLInputElement
  let focused = $state(false)

  // Keep the caret on the second visible line so upcoming text stays in view.
  $effect(() => {
    input
    if (!box) return
    const cur = box.querySelector<HTMLElement>('.cur, .end')
    if (!cur) return
    // Snap to whole lines: find the caret's line, then show one line above it.
    const line = parseFloat(getComputedStyle(box).lineHeight) || 1
    const caretLine = Math.floor((cur.offsetTop + cur.offsetHeight / 2) / line)
    box.scrollTop = Math.max(0, caretLine - 1) * line
  })

  // Keys reach the game two ways, and both end in ontype and onbackspace:
  //
  // - Physical keyboards (and iOS) report each key in keydown. Those are
  //   handled there and cancelled, so they never reach the hidden field.
  // - Android keyboards report only "Unidentified" in keydown and edit the
  //   field directly, sometimes a whole word at once (suggestions, swipe,
  //   autocorrect). Those are read from the field: each change is turned
  //   into backspaces and characters by comparing it with the last value.
  //
  // The field always starts from one space, so a backspace has something
  // to delete and is seen even when nothing has been typed yet.
  const blank = ' '
  let last = blank

  function onkeydown(e: KeyboardEvent) {
    if (e.ctrlKey || e.metaKey || e.altKey) return
    if (e.key === 'Backspace') {
      e.preventDefault()
      onbackspace()
    } else if (e.key.length === 1 && printable(e.key)) {
      e.preventDefault() // stops space from scrolling and ' / from opening find-in-page
      ontype(e.key)
    }
  }

  function oninput(e: Event) {
    const now = field.value
    let same = 0
    while (same < last.length && same < now.length && last[same] === now[same]) same++
    for (let i = same; i < last.length; i++) onbackspace()
    for (const ch of now.slice(same)) {
      const c = plain(ch)
      if (printable(c)) ontype(c)
    }
    last = now
    // Start over from the blank, but not while the keyboard is still
    // composing a word: changing the field then confuses it.
    if (!(e as InputEvent).isComposing) reset()
  }

  // A physical keyboard needs no focus: keys are read from the whole page.
  // A phone opens its keyboard only for a focus that follows a tap, and not
  // for a field that is already focused (say, after the keyboard was
  // dismissed), so a tap on the text always focuses the field afresh.
  function openKeyboard() {
    field.blur()
    field.focus({ preventScroll: true })
  }

  function reset() {
    field.value = last = blank
  }

  /** Phone keyboards' curly quotes and dashes, as the plain characters in the text. */
  function plain(ch: string) {
    return ({ '‘': "'", '’': "'", '“': '"', '”': '"', '–': '-', '—': '-', '\u00a0': ' ' } as Record<string, string>)[ch] ?? ch
  }

  function printable(ch: string) {
    return ch >= ' ' && ch <= '~'
  }
</script>

<svelte:window {onkeydown} />

<!--
  The caret is drawn by CSS on the current character (.cur) rather than as its
  own element: an extra inline-block between letters gives the browser a place
  to wrap, which split words across lines.
-->
<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div class="px panel" onclick={openKeyboard}>
<input
  bind:this={field}
  class="field"
  value={blank}
  {oninput}
  onfocus={() => ((focused = true), reset())}
  onblur={() => (focused = false)}
  aria-label="Type the text here"
  autocomplete="off"
  autocorrect="off"
  autocapitalize="off"
  spellcheck="false"
  enterkeyhint="done"
/>
{#if !focused}<p class="tap" aria-hidden="true">Tap to type</p>{/if}
<div class="box" class:dim bind:this={box} aria-label="Text to type">
  {#each chars as ch, i}<span
      class={i < input.length ? (input[i] === ch ? 'ok' : 'bad') : 'todo'}
      class:cur={i === input.length}
      class:end={i === chars.length - 1 && input.length >= chars.length}>{ch}</span
    >{/each}
</div>
</div>

<style>
  /* The panel pads; the box inside scrolls by whole lines, so it has no padding. */
  .panel {
    --b: var(--button);
    margin: 4px;
    padding: 1.25rem 1.5rem;
    background: var(--deep);
  }
  .panel {
    position: relative;
  }
  /* Invisible but focusable; 16px stops iOS from zooming in on focus. */
  .field {
    position: absolute;
    top: 0;
    left: 0;
    width: 1px;
    height: 1px;
    padding: 0;
    margin: 0;
    border: 0;
    box-shadow: none;
    opacity: 0;
    font-size: 16px;
    caret-color: transparent;
  }
  /* Only touch screens need the hint: a physical keyboard types without focus. */
  .tap {
    display: none;
  }
  @media (pointer: coarse) {
    .tap {
      display: block;
      position: absolute;
      inset: auto 0 -1.9rem;
      margin: 0;
      text-align: center;
      font-family: var(--font-display);
      font-size: 0.625rem;
      text-transform: uppercase;
      color: var(--accent-text);
      animation: blink 1s steps(1) infinite;
    }
  }
  .box {
    position: relative;
    font-family: var(--font-body);
    font-size: clamp(1.6rem, 4vw, 2.5rem);
    line-height: 1.35;
    height: calc(1.35em * 3);
    overflow: hidden;
    white-space: pre-wrap;
    word-break: keep-all;
    overflow-wrap: normal;
    user-select: none;
  }
  .dim {
    opacity: 0.35;
  }
  span {
    position: relative;
  }
  .todo {
    color: var(--todo);
  }
  .ok {
    color: var(--text);
  }
  .bad {
    color: var(--deep);
    background: var(--bad);
  }
  /* The current character is a light block with a blinking bar under it.
     Only the bar blinks, so the letter itself is always readable. */
  .cur {
    color: var(--deep);
    background: var(--text);
    box-shadow: inset 0 -0.12em var(--accent);
    animation: underline 1s steps(1) infinite;
  }
  @keyframes underline {
    50% {
      box-shadow: inset 0 -0.12em var(--text);
    }
  }
  /* When the text is done: a bar after the last character. */
  .end::after {
    content: '';
    position: absolute;
    top: 0.1em;
    bottom: 0.1em;
    right: -0.15em;
    width: 0.1em;
    background: var(--accent);
    animation: blink 1s steps(1) infinite;
  }
</style>
