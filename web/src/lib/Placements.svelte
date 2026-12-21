<script lang="ts" module>
  export interface PlacementRow {
    name: string
    href?: string // the player's profile, if signed in
    guest: boolean
    touch?: boolean // typed on a touch screen; known only for the game just played
    deleted?: boolean // shown as "deleted player"
    disqualified: boolean
    you?: boolean
    before?: number // rating before and after, for rated signed-in players
    after?: number
  }
</script>

<script lang="ts">
  import RatingChange from './RatingChange.svelte'
  import PhoneIcon from './PhoneIcon.svelte'

  /** A game's finishing order, winner first. */
  let { rows }: { rows: PlacementRow[] } = $props()
</script>

<ol>
  {#each rows as row, i (i)}
    <li class:you={row.you} class:winner={i === 0} class:px={i === 0 || row.you}>
      <span class="place">#{i + 1}</span>
      <span class="name">
        {#if row.deleted}<span class="muted deleted">deleted player</span>
        {:else if row.href}<a href={row.href}>{row.name}</a>{:else}{row.name}{/if}
        {#if row.touch}<PhoneIcon />{/if}
        {#if row.guest}<span class="muted tag">guest</span>{/if}
        {#if row.disqualified}<span class="tag dq">disqualified</span>{/if}
      </span>
      {#if row.before !== undefined && row.after !== undefined}
        <RatingChange before={row.before} after={row.after} />
      {/if}
    </li>
  {/each}
</ol>

<style>
  ol {
    list-style: none;
    padding: 0;
    margin: 0;
    display: grid;
    gap: 0.6rem;
    text-align: left;
  }
  li {
    display: flex;
    align-items: baseline;
    gap: 1rem;
    padding: 0.6rem 1rem;
    font-size: 1.6rem;
  }
  li.px {
    margin: 4px;
  }
  li.winner {
    --b: var(--accent);
    background: var(--panel);
  }
  li.you:not(.winner) {
    --b: var(--button);
  }
  .place {
    width: 3.5rem;
    flex: none;
    font-family: var(--font-display);
    font-size: 0.8rem;
    color: var(--muted);
  }
  .winner .place {
    color: var(--accent-text);
  }
  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-family: var(--font-display);
    font-size: 0.8rem;
  }
  a {
    color: var(--text);
    text-decoration: none;
  }
  a:hover {
    text-decoration: underline;
  }
  .deleted {
    font-family: var(--font-body);
    font-size: 1.4rem;
  }
  .tag {
    font-family: var(--font-body);
    font-size: 1.3rem;
    margin-left: 0.5rem;
    text-transform: uppercase;
  }
  .dq {
    color: var(--bad);
  }
</style>
