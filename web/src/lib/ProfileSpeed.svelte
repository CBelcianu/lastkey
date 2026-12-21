<script lang="ts">
  // A player's speeds on their profile: one row per game type, for one
  // device at a time when they have played on both.
  import type { Speed } from './stats'
  import { paths } from './router.svelte'

  let { stats }: { stats: Speed[] } = $props()

  const devices = $derived([false, true].filter((touch) => stats.some((s) => s.touch === touch)))
  // Start on the device the player has the most results on.
  const busiest = $derived.by(() => {
    const total = (touch: boolean) => stats.filter((s) => s.touch === touch).reduce((n, s) => n + s.results, 0)
    return total(true) > total(false)
  })
  let picked = $state<boolean | null>(null)
  const touch = $derived(picked ?? busiest)
  const rows = $derived(stats.filter((s) => s.touch === touch))

  const count = new Intl.NumberFormat()
  const thisYear = new Date().getFullYear()
  const short = new Intl.DateTimeFormat(undefined, { day: 'numeric', month: 'short' })
  const long = new Intl.DateTimeFormat(undefined, { day: 'numeric', month: 'short', year: 'numeric' })
  function day(iso: string) {
    const d = new Date(iso)
    return (d.getFullYear() === thisYear ? short : long).format(d)
  }
  const percent = (perTenThousand: number) => `${Math.round(perTenThousand / 100)}%`
  const label = (touch: boolean) => (touch ? 'Touch screen' : 'Keyboard')
</script>

<div class="head">
  <h3>Speed</h3>
  {#if devices.length > 1}
    <div class="tabs" role="group" aria-label="Device">
      {#each devices as d (d)}
        <button aria-pressed={d === touch} onclick={() => (picked = d)}>{label(d)}</button>
      {/each}
    </div>
  {:else}
    <span class="muted device">{label(touch)}</span>
  {/if}
</div>

<table>
  <thead>
    <tr><th>Type</th><th>Best</th><th>Average</th><th>Accuracy</th></tr>
  </thead>
  <tbody>
    {#each rows as s (s.kind)}
      <tr>
        <td class="type">
          <b>{s.name}</b>
          <span>{count.format(s.results)} {s.practice ? (s.results === 1 ? 'run' : 'runs') : s.results === 1 ? 'round' : 'rounds'}</span>
        </td>
        <td>
          {#if s.best}
            <span class="best">{s.best.wpm}</span>
            <span class="when">
              {#if s.best.game}<a href={paths.game(s.best.game)}>{day(s.best.at)}</a>{:else}{day(s.best.at)}{/if}
            </span>
          {:else}
            <span class="muted">–</span>
          {/if}
        </td>
        <td>{s.average}</td>
        <td>{percent(s.accuracy)}</td>
      </tr>
    {/each}
  </tbody>
</table>
<p class="muted note">Speeds in words per minute. A best links to its game when it was set in a match.</p>

<style>
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 1rem;
    margin: 2.5rem 0 1.25rem;
  }
  h3 {
    margin: 0;
  }
  .device {
    font-size: 1.2rem;
    text-transform: uppercase;
  }
  .tabs {
    display: flex;
    gap: 0.9rem;
  }
  .tabs button {
    font-size: 0.625rem;
    padding: 0.55rem 0.8rem;
    background: var(--panel);
    color: var(--muted);
  }
  .tabs button[aria-pressed='true'] {
    --b: var(--accent);
    background: var(--button);
    color: var(--text);
  }
  table {
    width: 100%;
    border-collapse: collapse;
  }
  th {
    text-align: right;
    font-family: var(--font-display);
    font-weight: normal;
    font-size: 0.625rem;
    text-transform: uppercase;
    color: var(--muted);
    padding: 0 1rem 0.75rem;
  }
  th:first-child {
    text-align: left;
  }
  td {
    padding: 0.55rem 1rem;
    text-align: right;
    vertical-align: top;
    font-size: 1.75rem;
    line-height: 1.1;
  }
  tbody tr:nth-child(odd) td {
    background: var(--panel);
  }
  td.type {
    text-align: left;
  }
  .type b {
    display: block;
    font-family: var(--font-display);
    font-weight: normal;
    font-size: 0.75rem;
    line-height: 1.6;
  }
  .type span,
  .when {
    display: block;
    font-size: 1.2rem;
    color: var(--muted);
  }
  .when {
    white-space: nowrap;
  }
  .best {
    color: var(--accent-text);
  }
  .when a {
    color: var(--muted);
  }
  .note {
    margin-top: 1rem;
    font-size: 1.2rem;
  }
  @media (max-width: 560px) {
    th,
    td {
      padding-left: 0.5rem;
      padding-right: 0.5rem;
    }
    td {
      font-size: 1.5rem;
    }
    .type b {
      font-size: 0.625rem;
    }
    th {
      font-size: 0.5rem;
    }
  }
</style>
