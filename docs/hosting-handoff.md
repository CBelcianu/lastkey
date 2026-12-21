# Hosting and deployment: handoff

Status: **running** at https://lastkeygame.com since December 2026, with
Google sign-in. The Pulumi program is in `infra/` and the
deploy workflow in `.github/workflows/ci.yml`; [infra/README.md](../infra/README.md)
is the runbook. This document records the hosting decisions and their
reasons.

## Decisions

| Topic | Decision | Why |
|---|---|---|
| Cloud provider | **DigitalOcean** | Official Pulumi provider that manages Droplets, firewalls and IPs fully. Billed per second (since January 2026), so servers can be created and destroyed freely while testing. |
| Infrastructure as code | **Pulumi, written in Go**, from day one | The server can be rebuilt with one command, and its setup is reviewed like code. Same language as the game server. |
| Pulumi state | **Pulumi Cloud** (free individual tier) | Simplest; no storage bucket to manage. |
| Region | **Europe: `ams3` (Amsterdam).** `fra1` (Frankfurt) offered no Droplet sizes to our new account in December 2026 | Most players are expected in Europe; latency affects every keystroke. |
| Domain | **`lastkeygame.com`**, registered at INWX (December 2026, 1-year period). The game is served on the bare domain; `www.lastkeygame.com` redirects to it. | Its own name, so sign-in, links and cookies never depend on another site. |
| DNS | **Stays at INWX**; two records added by hand (below) | The reserved IP never changes, so the records are set once. No Cloudflare account or API token to manage. |
| Database | **Neon free tier** (serverless Postgres), using **plain Postgres only** | Accounts and ratings need durable storage. Free: 1 GB storage and 100 compute-hours per month per project. Keeping the game server free of data means it stays disposable. Plain Postgres keeps the move to a paid database a dump, restore and connection-string change. |
| Sign-in | **Sign in with Google** for now | Most players already have a Google account; no passwords to store. Guests can still play; only signed-in players are rated. |

Alternatives considered: OVH VPS-1 (slightly cheaper, but a monthly
subscription, and it is unconfirmed whether Pulumi can order and cancel it);
Hetzner (good Pulumi support, but its cheap plans were reported unavailable
for new orders in October 2026); Oracle Cloud free tier (capacity and
reclamation risk). Serverless hosts (Vercel, Netlify) can't hold the
long-lived WebSocket connections the game needs.

Database alternatives considered: DigitalOcean Managed Postgres (~$15/month
for 1 vCPU, 1 GB RAM, 10 GB; backups and updates handled; the planned upgrade
path); Postgres on our own Droplet (cheapest paid option, but we'd own
backups and upgrades, and the server would no longer be disposable); SQLite
(only one server can write to it, which blocks running several game nodes).

### Neon: what to know

- **It sleeps when idle.** Compute pauses after 5 minutes without queries, so
  the next query waits while it wakes. Saving game results happens in the
  background and doesn't notice; a sign-in after a quiet spell may be
  slightly slower.
- **Hard limits, no overage billing.** Writes that would take a project past
  1 GB fail until space is freed or the plan is upgraded. Watch the size.
- **It runs outside DigitalOcean,** over the public internet with TLS. The
  project is in AWS Europe Central 1 (Frankfurt), a few milliseconds from
  the Droplet in `ams3`, and runs Postgres 18. Test against the same major version.
- **Upgrading.** Neon's paid plan keeps the same connection string. Moving to
  DigitalOcean Managed Postgres instead is `pg_dump`, restore, and a new
  connection string. Move when the free limits or the wake-up delay start to
  matter.
- **Use the direct connection string,** not the pooled one (host without
  `-pooler`); `pulumi preview` rejects the pooled one. The game node holds at
  most 4 connections, so a pooler adds nothing, and pgx caches prepared
  statements per connection, which works through Neon's transaction pooler
  only because it tracks them. (Migrations use a transaction-scoped lock,
  so they would work either way.) Idle connections close after a minute, so
  an idle game node holds no connections.
- **Stay portable:** no Neon-specific features (branching, its serverless
  driver, its auth); connect with a standard Postgres driver.
- **Created by hand for now.** The Neon project is set up once in Neon's
  console; its connection string goes into Pulumi as a secret. Managing it
  with Pulumi would need a third-party Neon provider (not evaluated).

### Open decisions

- [x] **Domain:** `lastkeygame.com` at INWX. Turn on auto-renew there (it
      was registered for one year) and check that WHOIS privacy is on.
- [x] **Region**: `ams3` (Amsterdam), in the EU and close to the Neon
      database in Frankfurt. `fra1` offered no Droplet sizes to our new
      account.
- [x] **Droplet size**: `s-1vcpu-1gb`, the smallest bundled plan with 1 GB
      RAM (capped monthly price). Changeable in the stack config.
- [x] **Who may SSH in**: any address, keys only. Deploys come from GitHub's
      runners, whose addresses change; the deploy key can only run the
      deploy command, and administrators sign in as root with their own key.
- [x] **Neon project**: created by hand in AWS Europe Central 1
      (Frankfurt), Postgres 18. It must stay in the EU: the privacy notice
      says so. Its direct (not pooled) connection string is kept by the
      operator and goes into Pulumi as a secret.
- [x] **Google OAuth client**: in its own Google Cloud project, "LastKey",
      published, with no billing account linked (see "Google sign-in setup" below).
- [x] **Privacy contact**: `privacy@lastkeygame.com`, shown on `/privacy`
      (`web/src/lib/site.ts`). It forwards to the operator's own mailbox
      through ImprovMX (free plan, receive only).

## Target architecture (one server)

```
player ──HTTPS/WSS──▶ Caddy :443 ──▶ gamenode 127.0.0.1:8080 ──TLS──▶ Neon Postgres
                      (TLS certs,       (serves the web client,          (accounts,
                       auto-renewed)     /ws, Google sign-in)             ratings, history)
```

- **One Droplet** runs Caddy and the `gamenode` binary. The game node serves
  both the web client and the WebSocket, so no separate static host is needed.
- **Caddy** terminates TLS (automatic Let's Encrypt certificates) and proxies
  to the game node. `reverse_proxy` handles WebSocket upgrades on its own.
- **gamenode** listens on `127.0.0.1:8080` only (`-addr 127.0.0.1:8080`), so
  it is reachable only through Caddy. pprof stays on `localhost:6060` (the
  default) and is never exposed; reach it through an SSH tunnel.
- **Origins:** the browser connects to the same host that served the page,
  which the WebSocket origin check allows by default. `-origins` only needs
  changing if the client is ever hosted on a different domain.
- **The Droplet holds no data.** Accounts, ratings and match history live in
  Neon, so the server needs no backups and can be replaced at any time.
  A deploy lets games in progress finish; replacing the server ends them.
- **Database writes stay off the game path.** Rooms report finished games
  through the non-blocking `Hub.OnResult` hook; a background worker in the
  same process saves results and updates ratings in batches. With several
  game nodes, that worker moves behind a queue (Redis).
- **Sessions:** the browser holds a session cookie scoped to
  `lastkeygame.com` only (host-only, no `Domain` attribute), so no subdomain
  ever receives it. `www` only redirects, so it never needs the cookie.
- **Private endpoints:** `/metrics` is served by the game node on the same
  port as the game, so Caddy must refuse it (see the Caddyfile below). pprof
  is on a separate localhost port and never proxied.

Capacity: in the load test, one 4-core machine held 2,000 concurrent players
at about 180 MB of memory while also running the bots. The smallest 1 GB
Droplet is enough to launch.

## What goes where

**Pulumi (infrastructure that changes rarely), in `infra/`:**

| Resource | Notes |
|---|---|
| `digitalocean.SshKey` | Admin key and a separate deploy key for CI. |
| `digitalocean.Droplet` | Ubuntu LTS image, region and size from stack config, `user_data` = cloud-init below. Enable the free monitoring agent. |
| `digitalocean.ReservedIp` | A static IP that survives replacing the Droplet, so DNS never has to change. Free while assigned. |
| `digitalocean.Firewall` | Inbound: 80 and 443 from anywhere, 22 from admins (or anywhere with key-only auth). Everything else closed. |
| `digitalocean.Project` | Groups the resources in the DigitalOcean console. |

Stack config (`Pulumi.prod.yaml`): `region`, `size`, `image`, `domain`,
`adminSshPublicKey`, and secrets `databaseUrl`, `googleClientId`,
`googleClientSecret`. Pulumi also makes, once, the server's SSH host key,
the deploy key and the session key, so they survive replacing the server.
Outputs: `ip`, `url`, `knownHosts` and `deployKey` (secret), the last two
for the deploy workflow.

The secrets reach the server as an environment file
(`/etc/lastkey/env`, readable only by root; systemd reads it before
starting the game node as `lastkey`) written by cloud-init and loaded with
`EnvironmentFile=`. They are also in the Droplet's user data, which any
process on the server can read from DigitalOcean's metadata service; the
server runs nothing but Caddy and the game node, which has them anyway. The game
node reads `DATABASE_URL`, `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`,
`SESSION_KEY` and `PUBLIC_URL` (`https://lastkeygame.com`, not a secret;
from the `domain` config). Without the database it runs with guests
only and saves nothing; without the Google settings, sign-in is off. Changing a
secret means `pulumi up`, which replaces the Droplet (it's disposable).

**Cloud-init (runs once when the Droplet is created):**

1. Install Caddy from its official apt repository.
2. Create a `lastkey` system user and `/opt/lastkey/releases`.
3. Install a systemd template unit, `lastkey@.service`, that runs the release
   `/opt/lastkey/releases/<commit-sha>/` as `lastkey` on `127.0.0.1:8080`,
   with `Restart=always` and `-handoff 5m` (see "Deploys without downtime").
4. Write `/etc/caddy/Caddyfile`:
   ```
   lastkeygame.com {
       # Internal counters: reach them over SSH (curl localhost:8080/metrics).
       @private path /metrics /metrics/*
       respond @private 404
       reverse_proxy 127.0.0.1:8080
   }
   www.lastkeygame.com {
       redir https://lastkeygame.com{uri} permanent
   }
   ```
   Caddy gets certificates for both names once DNS points at the server.
   **Don't add a `log` directive:** Caddy keeps no access logs by default,
   and the privacy notice promises that IP addresses aren't logged.
   Until the domain exists, use `:80` instead of the hostname (plain HTTP on
   the IP, for testing only).
5. Let the deploy user run only `lastkey-switch` as root (a single sudoers rule).
6. Install the server's host key from the Pulumi state, and the deploy key
   for the `deploy` user, limited to one command, `lastkey-deploy`.

**CI (application releases, which change often), in GitHub Actions:**

On every push to `main`, after tests pass:

1. Build the web client (`npm ci && npm run build`).
2. Build `gamenode` for `linux/amd64` with `CGO_ENABLED=0`.
3. Send both over SSH with the deploy key to `lastkey-deploy`, which unpacks
   them into `/opt/lastkey/releases/<commit-sha>/` and runs `lastkey-switch`,
   which starts it and then stops the release that was running.
4. If the new release doesn't start, the previous one carries on and the
   workflow fails.
5. It keeps the last five releases, so a rollback needs no upload. The
   `/opt/lastkey/current` symlink names the one that is running.

**Deploys without downtime.** With `-handoff`, game nodes share their port
(`SO_REUSEPORT`), so the new one starts while the old one still runs, and
systemd reports it started only once it takes connections (`Type=notify`).
The old one is then stopped:

- It closes its listener, so every new connection reaches the new one.
- Quick-play lobbies and practice runs not yet begun move over by themselves
  (WebSocket close code 4001 tells the client to connect again).
- Matches and practice runs being played go on to their end, are saved, and
  only then are their players moved.
- Private rooms close, after their current game: their codes belong to the
  old process. Players are asked to create a new one.
- It exits when nothing is being played, or after five minutes.

While both run, the limits per IP address and "one game per account" are
kept by each on its own. Both use the database, so migrations must work for
the release before too (they already had to, for rollbacks).

Releases from before `-handoff` existed don't start under this unit.

App releases deliberately don't go through Pulumi: mixing the two would make
every deploy an infrastructure change.

## Secrets

Never commit these. Store them as Pulumi config secrets or GitHub Actions
secrets.

| Secret | Used by | Where it lives |
|---|---|---|
| `PULUMI_ACCESS_TOKEN` | Pulumi CLI | Local env, and CI if infra ever runs there |
| `DIGITALOCEAN_TOKEN` | Pulumi DigitalOcean provider | Local env, or `pulumi config set --secret` |
| Deploy SSH private key | GitHub Actions | Made by Pulumi; GitHub repository secret `DEPLOY_SSH_KEY` |
| `DATABASE_URL` (Neon connection string) | gamenode | `pulumi config set --secret databaseUrl`; local `.env` for development |
| Google OAuth client ID and secret | gamenode (sign-in) | Pulumi config secrets |
| Session signing key (random, 32+ bytes) | gamenode | Made by Pulumi, kept in its state |

## DNS records (at INWX, by hand)

Add these once the reserved IP exists (`pulumi stack output ip`). The IP
survives replacing the Droplet, so they never need changing.

| Name | Type | Value | Why |
|---|---|---|---|
| `lastkeygame.com` | A | reserved IP | The game |
| `www.lastkeygame.com` | A | reserved IP | Redirects to the bare domain |
| `lastkeygame.com` | CAA | `0 issue "letsencrypt.org"` | Only Let's Encrypt (Caddy's default) may issue certificates for the domain |
| `lastkeygame.com` | TXT | `v=spf1 include:spf.improvmx.com -all` | Only ImprovMX may send as the domain (it sends nothing for us today, but its dashboard flags forwarding as broken without this); receivers can reject anything else |
| `_dmarc.lastkeygame.com` | TXT | `v=DMARC1; p=reject` | Same, for receivers that check DMARC |
| `lastkeygame.com` | MX | `10 mx1.improvmx.com` | Receives mail for `privacy@`, forwarded by ImprovMX |
| `lastkeygame.com` | MX | `20 mx2.improvmx.com` | Backup for the above |

No AAAA record: DigitalOcean reserved IPs are IPv4 only.

Email is receive only: ImprovMX forwards `privacy@lastkeygame.com` and
nothing else (no catch-all, which would only collect spam). The MX records
don't depend on the server, so they can be added any time. Replies go out
from the operator's own mailbox. There must be only one SPF record; if
email is ever sent as the domain from somewhere else, add that sender to
it, and set up DKIM.

## Google sign-in setup

In Google Cloud Console, in a project for LastKey:

1. **OAuth consent screen:** external; app name "LastKey"; home page
   `https://lastkeygame.com`; authorized domain `lastkeygame.com`; privacy
   policy `https://lastkeygame.com/privacy`; scopes: only `openid`. With only `openid`, Google
   doesn't require app verification, but the app must be **published** (not
   left in "Testing") for anyone outside the test-user list to sign in.
2. **OAuth client:** type "Web application", authorized redirect URI
   `https://lastkeygame.com/auth/google/callback`. Add
   `http://localhost:8080/auth/google/callback` too for local testing.
   No JavaScript origins are needed: the whole flow runs on the server.
3. Store the client ID and secret as Pulumi config secrets
   (`googleClientId`, `googleClientSecret`).

## Cost

| Item | Approximate cost |
|---|---|
| Smallest 1 GB Droplet | ~$6/month (check the current price) |
| Reserved IP, firewall, monitoring | Free while in use |
| Pulumi Cloud, individual tier | Free |
| Neon Postgres, free tier | Free (DigitalOcean Managed Postgres later: ~$15/month) |
| Google sign-in | Free |
| Domain (.com) | ~$10–11/year |
| **Total** | **about $7/month** |

## Build order

1. **Done.** Register the domain: `lastkeygame.com`.
2. **Built.** `infra/`: Pulumi Go program with the resources above.
3. **Built.** Cloud-init: Caddy, users, systemd unit, deploy command.
4. **Built.** GitHub Actions workflow: tests (server against Postgres 18,
   infra, web) on every push, then deploy of `main`.
   Running: the first deploy went out in December 2026.
5. **Done.** DNS records added at INWX; the site is served over HTTPS.
6. **Done.** Runbook: [infra/README.md](../infra/README.md).

## Open issues to handle before or soon after launch

- **Done: deploys don't drop live games** (see "Deploys without downtime").
  Replacing the server with `pulumi up` still ends them.
- **Done: limits per IP address** on connections, requests and joins, in the
  game node (`server/internal/server/limits.go`). They rely on Caddy being
  the only way in and writing the player's address in `X-Forwarded-For`.
  Another proxy in front (a CDN, a load balancer) would make everyone share
  its address, so Caddy's `trusted_proxies` must be set along with it.
- **Logging and alerts.** Only stdout logs via journald and `/metrics` exist
  today. Decide whether to scrape `/metrics` (it should stay private, like
  pprof) and alert on the Droplet being down.

## Later: more than one server

IaC makes adding servers repeatable, but scaling past one server is app work:
a matchmaker that assigns matches to game nodes, Redis for queues and the node
registry, and routing each player to the node that owns their match. The
rating worker moves out of the game node to consume results from the queue.
At that point, consider moving from Neon's free tier to DigitalOcean Managed
Postgres in the same region. Each of these becomes another resource in the
same Pulumi program.
