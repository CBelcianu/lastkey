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
<div class="box" class:dim bind:this={box} aria-label="Text to type">
  {#each chars as ch, i}<span
      class={i < input.length ? (input[i] === ch ? 'ok' : 'bad') : 'todo'}
      class:cur={i === input.length}
      class:end={i === chars.length - 1 && input.length >= chars.length}>{ch}</span
    >{/each}
</div>

<style>
  .box {
    position: relative;
    font-family: var(--font-mono);
    font-size: clamp(1.1rem, 2.6vw, 1.55rem);
    line-height: 1.6;
    height: calc(1.6em * 3);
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
    color: var(--muted);
  }
  .ok {
    color: var(--good);
  }
  .bad {
    color: var(--bad);
    background: var(--bad-bg);
    border-radius: 2px;
  }
  /* Caret: before the current character, or after the last one when done. */
  .cur::before,
  .end::after {
    content: '';
    position: absolute;
    top: 0.1em;
    bottom: 0.1em;
    width: 2px;
    background: var(--accent);
    animation: blink 1s step-end infinite;
  }
  .cur::before {
    left: -1px;
  }
  .end::after {
    right: -1px;
  }
  @keyframes blink {
    50% {
      opacity: 0;
    }
  }
</style>
