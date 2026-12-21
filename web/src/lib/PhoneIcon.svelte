<script lang="ts">
  // Marks a player who types on a touch screen's keyboard: a pixel phone.
</script>

<span class="phone" title="Playing on a touch screen">
  <svg aria-hidden="true" viewBox="0 0 5 8">
    <path d="M0 0h5v8h-5zM1 1v4h3v-4zM2 6v1h1v-1z" fill-rule="evenodd" />
  </svg>
  <span class="sr-only">on a phone</span>
</span>

<style>
  .phone {
    display: inline-flex;
    flex: none;
    align-items: center;
    margin-left: 0.5em;
    color: var(--muted);
    vertical-align: middle;
  }
  svg {
    width: 10px; /* two screen pixels per icon pixel */
    height: 16px;
    fill: currentColor;
    shape-rendering: crispEdges;
  }
</style>
