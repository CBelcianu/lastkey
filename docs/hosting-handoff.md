# Hosting and deployment: handoff

Status: **decided, not built.** This document records the hosting decisions
for LastKey and the plan for whoever builds them next.

## Decisions

| Topic | Decision | Why |
|---|---|---|
| Cloud provider | **DigitalOcean** | Official Pulumi provider that manages Droplets, firewalls and IPs fully. Billed per second (since January 2026), so servers can be created and destroyed freely while testing. |
| Infrastructure as code | **Pulumi, written in Go**, from day one | The server can be rebuilt with one command, and its setup is reviewed like code. Same language as the game server. |
| Pulumi state | **Pulumi Cloud** (free individual tier) | Simplest; no storage bucket to manage. |
| Region | **Europe.** Default `fra1` (Frankfurt); `ams3` (Amsterdam) or `lon1` (London) also fine | Most players are expected in Europe; latency affects every keystroke. |
| Domain | A subdomain of a personal domain, e.g. `lastkey.cbelcianu.com` | Main domain hosts the personal site. A subdomain costs nothing extra and can be redirected later if LastKey gets its own domain. |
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
- **It runs outside DigitalOcean,** over the public internet with TLS. Pick
  the Neon region closest to the Droplet (Frankfurt if available; not yet
  confirmed).
- **Upgrading.** Neon's paid plan keeps the same connection string. Moving to
  DigitalOcean Managed Postgres instead is `pg_dump`, restore, and a new
  connection string. Move when the free limits or the wake-up delay start to
  matter.
- **Use the direct connection string,** not the pooled one (host without
  `-pooler`). The game node holds at most 4 connections, and migrations take
  an advisory lock that a transaction pooler can't hold. Idle connections
  close after a minute, so an idle game node holds no connections.
- **Stay portable:** no Neon-specific features (branching, its serverless
  driver, its auth); connect with a standard Postgres driver.
- **Created by hand for now.** The Neon project is set up once in Neon's
  console; its connection string goes into Pulumi as a secret. Managing it
  with Pulumi would need a third-party Neon provider (not evaluated).

### Open decisions

- [ ] **Domain spelling and registrar.** Check the spelling: the name is
      `cbelcianu`. Buying at Cloudflare lets Pulumi manage the DNS record too;
      with another registrar the record is added by hand (or DNS is moved to
      Cloudflare, which is free).
- [ ] **Exact region**: `fra1` unless there's a reason for another.
- [ ] **Droplet size.** Start with the smallest bundled plan with 1 GB RAM.
      Check the current size slugs and prices with `doctl compute size list`.
      Prefer a bundled plan (capped monthly price) over a v5 plan (uncapped).
- [ ] **Who may SSH in**: everyone with the key, or only from fixed IPs.
- [ ] **Neon region**: confirm a Frankfurt (or nearby European) region.
- [ ] **Google OAuth client**: create it in Google Cloud Console once the
      domain is known; the redirect URI must use the final hostname.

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
  In-progress games are lost on restart (see open issues).
- **Database writes stay off the game path.** Rooms report finished games
  through the non-blocking `Hub.OnResult` hook; a background worker in the
  same process saves results and updates ratings in batches. With several
  game nodes, that worker moves behind a queue (Redis).
- **Sessions:** the browser holds a session cookie scoped to the game's
  hostname only (not the parent domain), so the personal site on the main
  domain can't read it.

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
| `cloudflare.DnsRecord` (optional) | Only if the domain's DNS is on Cloudflare: `A lastkey -> reserved IP`, not proxied at first. |

Stack config (`Pulumi.prod.yaml`): `region`, `size`, `domain`,
`adminSshPublicKey`, `deploySshPublicKey`, `manageDns` (bool), and secrets
`databaseUrl`, `googleClientId`, `googleClientSecret`, `sessionKey`.
Outputs: `ip`, `url`.

The secrets reach the server as an environment file
(`/etc/lastkey/env`, readable only by the `lastkey` user) written by
cloud-init and loaded by the systemd unit with `EnvironmentFile=`. The game
node reads `DATABASE_URL`, `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`,
`SESSION_KEY` and `PUBLIC_URL` (e.g. `https://lastkey.cbelcianu.com`, not a
secret; from the `domain` config). Without the database it runs with guests
only and saves nothing; without the Google settings, sign-in is off. Changing a
secret means `pulumi up`, which replaces the Droplet (it's disposable).

**Cloud-init (runs once when the Droplet is created):**

1. Install Caddy from its official apt repository.
2. Create a `lastkey` system user and `/opt/lastkey/releases`.
3. Install a systemd unit, `lastkey.service`, that runs
   `/opt/lastkey/current/gamenode -addr 127.0.0.1:8080 -static /opt/lastkey/current/web`
   as `lastkey`, with `Restart=always`.
4. Write `/etc/caddy/Caddyfile`:
   ```
   lastkey.cbelcianu.com {
       reverse_proxy 127.0.0.1:8080
   }
   ```
   Until the domain exists, use `:80` instead of the hostname (plain HTTP on
   the IP, for testing only).
5. Let the deploy user restart only `lastkey.service` (a single sudoers rule).

**CI (application releases, which change often), in GitHub Actions:**

On every push to `main`, after tests pass:

1. Build the web client (`npm ci && npm run build`).
2. Build `gamenode` for `linux/amd64` with `CGO_ENABLED=0`.
3. Copy both to `/opt/lastkey/releases/<commit-sha>/` over SSH with the
   deploy key.
4. Point the `/opt/lastkey/current` symlink at the new release, then
   `systemctl restart lastkey`.
5. Keep the last few releases, so a rollback is a symlink change.

App releases deliberately don't go through Pulumi: mixing the two would make
every deploy an infrastructure change.

## Secrets

Never commit these. Store them as Pulumi config secrets or GitHub Actions
secrets.

| Secret | Used by | Where it lives |
|---|---|---|
| `PULUMI_ACCESS_TOKEN` | Pulumi CLI | Local env, and CI if infra ever runs there |
| `DIGITALOCEAN_TOKEN` | Pulumi DigitalOcean provider | Local env, or `pulumi config set --secret` |
| `CLOUDFLARE_API_TOKEN` (optional) | Pulumi Cloudflare provider | As above; scope it to DNS edits for one zone |
| Deploy SSH private key | GitHub Actions | GitHub repository secret |
| `DATABASE_URL` (Neon connection string) | gamenode | `pulumi config set --secret databaseUrl`; local `.env` for development |
| Google OAuth client ID and secret | gamenode (sign-in) | Pulumi config secrets |
| Session signing key (random, 32+ bytes) | gamenode | Pulumi config secret |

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

1. Register the domain (or skip and test on the IP over HTTP).
2. `infra/`: Pulumi Go program with the resources above; `pulumi up` on a
   test stack, check the server comes up, `pulumi destroy`.
3. Cloud-init: Caddy, user, systemd unit. Check `curl https://<domain>/healthz`.
4. GitHub Actions deploy workflow; check a push to `main` updates the site.
5. Point DNS at the reserved IP (Pulumi or by hand) and confirm HTTPS works.
6. Write a short runbook: deploy, roll back, read logs (`journalctl -u lastkey`),
   open pprof through an SSH tunnel.

## Open issues to handle before or soon after launch

- **Restarts drop live games.** A deploy restarts the process and ends every
  match in progress. Later: graceful shutdown (stop starting new games, wait
  for current ones to finish, with a time limit).
- **No rate limit on connections or joins.** Add a per-IP limit (in the game
  node or Caddy) before sharing the link widely.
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
