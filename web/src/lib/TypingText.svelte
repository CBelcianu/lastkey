<script lang="ts">
  let { text, input, dim = false }: { text: string; input: string; dim?: boolean } = $props()

  const chars = $derived([...text])
  let box: HTMLDivElement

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
</script>

<!--
  The caret is drawn by CSS on the current character (.cur) rather than as its
  own element: an extra inline-block between letters gives the browser a place
  to wrap, which split words across lines.
-->
<div class="px panel">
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
