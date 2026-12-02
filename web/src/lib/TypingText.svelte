<script lang="ts">
  let { text, input, dim = false }: { text: string; input: string; dim?: boolean } = $props()

  const chars = $derived([...text])
  let box: HTMLDivElement
  let caret = $state<HTMLSpanElement>()

  // Keep the caret on the second visible line so upcoming text stays in view.
  $effect(() => {
    input
    if (!box || !caret) return
    // Snap to whole lines: find the caret's line, then show one line above it.
    const line = parseFloat(getComputedStyle(box).lineHeight) || 1
    const caretLine = Math.floor((caret.offsetTop + caret.offsetHeight / 2) / line)
    box.scrollTop = Math.max(0, caretLine - 1) * line
  })
</script>

<div class="box" class:dim bind:this={box} aria-label="Text to type">
  {#each chars as ch, i}
    {#if i === input.length}<span class="caret" bind:this={caret}></span>{/if}<span
      class={i < input.length ? (input[i] === ch ? 'ok' : 'bad') : 'todo'}
      class:space={ch === ' '}>{ch}</span
    >
  {/each}
  {#if input.length >= chars.length}<span class="caret" bind:this={caret}></span>{/if}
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
    user-select: none;
  }
  .dim {
    opacity: 0.35;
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
  .caret {
    display: inline-block;
    width: 0;
    height: 1.25em;
    vertical-align: text-bottom;
    border-left: 2px solid var(--accent);
    margin-right: -2px;
    animation: blink 1s step-end infinite;
  }
  @keyframes blink {
    50% {
      border-color: transparent;
    }
  }
</style>
