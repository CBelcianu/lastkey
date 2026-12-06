<script lang="ts" module>
  // The LastKey pixel logo, built from letter grids so there is no image to
  // load. Each letter is 11 pixels tall and drawn in five colour bands.
  const glyphs: Record<string, string[]> = {
    L: ['##.....', '##.....', '##.....', '##.....', '##.....', '##.....', '##.....', '##.....', '##.....', '#######', '#######'],
    A: ['.#####.', '#######', '##...##', '##...##', '##...##', '#######', '#######', '##...##', '##...##', '##...##', '##...##'],
    S: ['.######', '#######', '##.....', '##.....', '######.', '.######', '.....##', '.....##', '.....##', '#######', '######.'],
    T: ['######', '######', '..##..', '..##..', '..##..', '..##..', '..##..', '..##..', '..##..', '..##..', '..##..'],
    K: ['##...##', '##...##', '##..##.', '##.##..', '####...', '###....', '####...', '##.##..', '##..##.', '##...##', '##...##'],
    E: ['#######', '#######', '##.....', '##.....', '######.', '######.', '##.....', '##.....', '##.....', '#######', '#######'],
    Y: ['##...##', '##...##', '##...##', '##...##', '#######', '.#####.', '..###..', '..###..', '..###..', '..###..', '..###..'],
  }
  const lastBands = ['#F3E6F8', '#D9C3E6', '#AE97CB', '#7C6AA6', '#4F4485']
  const keyBands = ['#F6DDF3', '#E0AEDD', '#B97BBA', '#8A5596', '#5B3A7A']
  const bandRows = [0, 3, 5, 7, 9, 11] // band i covers rows bandRows[i] to bandRows[i+1]

  /** Path data for the filled runs of rows [from, to) of a glyph at x. */
  function runs(rows: string[], x: number, from: number, to: number) {
    let d = ''
    for (let r = from; r < to; r++) {
      for (const m of rows[r].matchAll(/#+/g)) {
        const w = m[0].length
        d += `M${x + m.index} ${r}h${w}v1h-${w}z`
      }
    }
    return d
  }

  let x = 0
  const letters = [...'LASTKEY'].map((ch, i) => {
    const rows = glyphs[ch]
    const colours = i < 4 ? lastBands : keyBands
    const bands = colours.map((fill, b) => ({ fill, d: runs(rows, x, bandRows[b], bandRows[b + 1]) }))
    const all = runs(rows, x, 0, rows.length)
    x += rows[0].length + 1
    return { bands, all }
  })
  const width = x - 1
  const silhouette = letters.map((l) => l.all).join('')
</script>

<script lang="ts">
  /** animated: the big title version, whose letters drop in, a glint
   *  sweeps across and a cursor blinks. Otherwise a small static mark. */
  let { animated = false }: { animated?: boolean } = $props()
  const clip = $props.id()
</script>

{#if animated}
  <svg class="big" role="img" aria-label="LastKey" viewBox="-1 -3 {width + 5} 16">
    <defs><clipPath id={clip}><path d={silhouette} /></clipPath></defs>
    <path transform="translate(1 1)" fill="var(--deep)" d={silhouette} />
    {#each letters as l, i}
      <g class="drop" style:animation-delay="{i * 90}ms">
        {#each l.bands as b}<path fill={b.fill} d={b.d} />{/each}
      </g>
    {/each}
    <g clip-path="url(#{clip})">
      <rect class="glint" x="-6" y="-2" width="3" height="16" fill="#fff" opacity="0.55" />
    </g>
    <rect class="cursor" x={width + 2} y="9" width="2" height="2" fill="var(--accent)" />
  </svg>
{:else}
  <svg class="small" aria-hidden="true" viewBox="0 0 {width + 1} 12">
    <path transform="translate(1 1)" fill="var(--deep)" d={silhouette} />
    {#each letters as l}
      {#each l.bands as b}<path fill={b.fill} d={b.d} />{/each}
    {/each}
  </svg>
{/if}

<style>
  svg {
    display: block;
    shape-rendering: crispEdges;
  }
  .small {
    width: 110px;
    height: 24px;
  }
  .big {
    width: min(100%, 720px);
    height: auto;
    overflow: visible;
  }
  .drop {
    animation: drop 600ms steps(6) both;
  }
  @keyframes drop {
    from {
      transform: translateY(-14px);
      opacity: 0;
    }
    to {
      transform: none;
      opacity: 1;
    }
  }
  .glint {
    transform: skewX(-20deg);
    animation: glint 4s steps(40) 1.2s infinite;
  }
  @keyframes glint {
    0% {
      transform: skewX(-20deg) translateX(0);
    }
    35%,
    100% {
      transform: skewX(-20deg) translateX(66px);
    }
  }
  .cursor {
    animation: blink 1s steps(1) infinite;
  }
</style>
