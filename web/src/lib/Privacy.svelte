<script lang="ts">
  import { operator, privacyUpdated } from './site'
</script>

<svelte:head><title>Privacy · LastKey</title></svelte:head>

<article>
  <h2>Privacy</h2>
  <p class="muted">Last updated {privacyUpdated}.</p>

  <p>
    LastKey is a typing game run by {operator.name}{#if operator.contact}
      , who you can reach at <a href="mailto:{operator.contact}">{operator.contact}</a>{/if}. This page says what the game
    keeps about you, why, and how to remove it. In short: as little as the game needs, no email, no real name, no ads, no
    tracking.
  </p>

  <h3>Playing as a guest</h3>
  <p>
    Nothing is stored about you as a person. When a quick-play or private game ends, its result is saved: everyone's
    finishing place and the name they chose, with no account or address attached. Your keystrokes reach the server while
    you play, for scoring and for checking that nobody cheats; they are not stored. If the checks find something
    suspicious, a short note about it (such as "key timing too regular") is saved with the game and is never shown
    publicly.
  </p>

  <h3>With an account</h3>
  <p>When you sign in with Google, the game keeps:</p>
  <ul>
    <li>Google's ID for your account (a number), so it can recognise you next time. Sign-in asks Google for nothing else, so the game never receives your email address, name or picture.</li>
    <li>The username you choose, and when you joined, last signed in and last changed your username.</li>
    <li>Your sessions: a scrambled copy of each sign-in token, and when it expires.</li>
    <li>Your rating in each game mode, and your games: finishing place, disqualifications and rating changes.</li>
    <li>
      Your typing speed: for each round of a quick-play game, your words per minute, accuracy and whether you typed on a
      touch screen, kept with the game. Practice runs are scored by the server; of those the game keeps only running
      totals and your best run, per test length and device.
    </li>
  </ul>
  <p>
    Your username, ratings, speeds and game history are public: they appear in lobbies, on the leaderboard, on your profile
    and on game pages.
  </p>

  <h3>Cookies and browser storage</h3>
  <p>The game sets only cookies it needs to work, so there is no cookie banner:</p>
  <ul>
    <li><code>lk_session</code> keeps you signed in, for up to 30 days after you last used it.</li>
    <li><code>lk_login</code> holds a sign-in in progress, for 10 minutes.</li>
    <li><code>lk_signup</code> remembers a new sign-in until you choose a username, for 30 minutes.</li>
  </ul>
  <p>
    Your browser also keeps your guest name and your practice settings and personal bests. They never leave your device.
  </p>

  <h3>Why</h3>
  <p>
    Running the game and your account is the service you asked for (GDPR article 6(1)(b)). Checking for cheating, and
    keeping finished games complete so everyone's results and ratings stay correct, are in the legitimate interest of
    fair play for all players (article 6(1)(f)).
  </p>

  <h3>Where it is kept, and who else is involved</h3>
  <ul>
    <li>DigitalOcean runs the game server, in the European Union.</li>
    <li>Neon hosts the database, in the European Union.</li>
    <li>Google handles sign-in. What Google keeps about your sign-ins is covered by Google's own privacy policy.</li>
  </ul>
  <p>
    The game server does not log IP addresses. To stop floods, it counts recent requests and open connections per address,
    in memory only, and forgets an address a few minutes after it goes quiet. Nothing is sold or shared for advertising.
  </p>

  <h3>How long</h3>
  <p>
    Your account data is kept until you delete your account. Sessions stop working 30 days after their last use; expired
    ones are deleted the next time you sign in, or with your account. Saved games are kept as the game's history.
  </p>

  <h3>Deleting your account</h3>
  <p>
    Sign in, open your profile (your username at the top of the page) and choose <b>Delete account</b>. This deletes your
    account, sessions, ratings and speed totals at once. Your past games stay in the history so other players' results
    still add up, but your seat in them, and your speed in each of their rounds, is shown as "deleted player", with nothing
    that leads back to you.
  </p>

  <h3>Your rights</h3>
  <p>
    You can ask to see the data the game holds about you, correct it (you can change your username yourself), delete it
    (above), take it with you, or object to how it is used. {#if operator.contact}Write to
      <a href="mailto:{operator.contact}">{operator.contact}</a>.{/if} You can also complain to the data protection authority
    in your country.
  </p>
</article>

<style>
  article {
    max-width: 640px;
    margin: 2rem auto 0;
  }
  h2 {
    margin: 0;
  }
  h3 {
    margin: 1.75rem 0 0.4rem;
  }
  p,
  li {
    line-height: 1.3;
  }
  ul {
    padding-left: 1.2rem;
  }
  li + li {
    margin-top: 0.35rem;
  }
  code {
    font-size: 0.6em;
  }
</style>
