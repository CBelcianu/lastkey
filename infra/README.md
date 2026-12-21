# infra: the production server

A Pulumi program (Go) that runs LastKey on one DigitalOcean Droplet. The
design and its reasons are in
[docs/hosting-handoff.md](../docs/hosting-handoff.md); this file is the
runbook.

**What it creates:** a Droplet (`ams3`, `s-1vcpu-1gb`, Ubuntu 24.04 by
default), a reserved IP that DNS points at, a firewall (only 22, 80 and 443
open), the admin SSH key, and a DigitalOcean project grouping them. It also
makes, once, and keeps in the Pulumi state:

- the server's SSH host key, so a replaced server keeps its fingerprint;
- the deploy key, which can only install releases (it is limited to
  `lastkey-deploy`);
- the session signing key (`SESSION_KEY`).

**First boot** (cloud-init, [cloudinit.go](cloudinit.go) and
[server/](server/)): installs Caddy, the `lastkey@` service and the deploy
commands, and writes the secrets to `/etc/lastkey/env` (root only). The game
itself arrives with the first deploy.

**Releases** don't go through Pulumi. The CI workflow
([.github/workflows/ci.yml](../.github/workflows/ci.yml)) builds every push
to `main` and sends it to the server. Each release runs as its own service,
`lastkey@<commit>`: the new one starts next to the old one, on the same port,
and takes every new connection once it is up. The old one finishes the games
being played on it, for up to five minutes, and stops. If the new one doesn't
start, the old one carries on and the deploy fails. The last five releases
are kept.

## First time

Needs the [Pulumi CLI](https://www.pulumi.com/docs/install/), a Pulumi
Cloud account, a DigitalOcean API token, and the GitHub CLI (`gh`). Run
everything from `infra/`; type secrets at the prompts, never on the command
line.

```bash
pulumi login
pulumi stack init prod
pulumi config set --secret digitalocean:token
pulumi config set domain lastkeygame.com
pulumi config set adminSshPublicKey "$(cat ~/.ssh/id_ed25519.pub)"
pulumi config set --secret databaseUrl
pulumi up
```

`databaseUrl` is the Neon connection string (direct, not pooled). Without
it the game runs with guests only. The Google settings can come later (see
below); until then sign-in is off.

Then:

1. **DNS:** point the `A` records for `lastkeygame.com` and
   `www.lastkeygame.com` at `pulumi stack output ip` (at INWX; see the
   hosting doc). Caddy gets the HTTPS certificates once they resolve.
2. **Deploys:** give the workflow the server's address, host key and the
   deploy key:
   ```bash
   gh variable set DEPLOY_HOST --body "$(pulumi stack output ip)"
   pulumi stack output knownHosts | gh variable set DEPLOY_KNOWN_HOSTS
   pulumi stack output deployKey --show-secrets | gh secret set DEPLOY_SSH_KEY
   ```
3. **First release:** `gh workflow run CI --ref main` (or push to `main`).
   A deploy that arrives during the first boot waits for it to finish.
4. **Check:** `curl https://lastkeygame.com/healthz` answers `ok`, and
   `https://lastkeygame.com/metrics` answers 404.

## Day to day

| Task | How |
|---|---|
| Deploy | Push to `main`. |
| Roll back | `ssh root@<ip> 'sudo -u deploy env SSH_ORIGINAL_COMMAND=rollback /usr/local/bin/lastkey-deploy'` switches to the release before the current one. If that one is still finishing games, they are cut short. Or re-run the deploy job of an older commit in GitHub Actions. |
| Logs | `ssh root@<ip> "journalctl -u 'lastkey@*' -f"` (Caddy: `-u caddy`). First boot: `/var/log/cloud-init-output.log`. |
| What is running | `ssh root@<ip> "systemctl list-units 'lastkey@*'"`; `deactivating` is an old release finishing its games |
| Counters | `ssh root@<ip> curl -s localhost:8080/metrics` |
| Profiling | `ssh -L 6060:localhost:6060 root@<ip>`, then `go tool pprof http://localhost:6060/debug/pprof/profile` |
| Change a setting or secret | `pulumi config set [--secret] <name>`, `pulumi up`, then `gh workflow run CI --ref main`. |

**Changing settings replaces the server.** The secrets and the files in
[server/](server/) are part of its first-boot setup, so `pulumi up` after
changing either builds a new Droplet, moves the reserved IP
to it and deletes the old one. The new one has no release until the deploy
workflow runs, so the game is down for a few minutes, and games in progress
end. The host key, deploy key and session key don't change, so deploys keep
working and players stay signed in.

**Google sign-in**, once the OAuth client exists (hosting doc, "Google
sign-in setup"):

```bash
pulumi config set --secret googleClientId
pulumi config set --secret googleClientSecret
pulumi up
gh workflow run CI --ref main
```

## Settings

| Name | Default | |
|---|---|---|
| `domain` | (required) | Served name; `www.` redirects to it |
| `adminSshPublicKey` | (required) | Signs in as `root` |
| `region` | `ams3` | Must stay in the EU (privacy notice). New accounts couldn't create Droplets in `fra1` in December 2026. |
| `size` | `s-1vcpu-1gb` | `doctl compute size list` |
| `image` | `ubuntu-24-04-x64` | `doctl compute image list-distribution` |
| `databaseUrl` | (none: guests only) | Secret |
| `googleClientId`, `googleClientSecret` | (none: sign-in off) | Secrets |
| `digitalocean:token` | | Secret; or set `DIGITALOCEAN_TOKEN` |

## Checks

```bash
cd infra && gofmt -l . && go vet ./... && go test ./...
```

The tests render the first-boot setup and check it with cloud-init's
schema (when cloud-init is installed), run the deploy command against a
fake server (without systemd, so `lastkey-switch` is only parsed), and run the Pulumi program against mocks. They don't create
anything.
