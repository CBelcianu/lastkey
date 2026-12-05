#!/bin/bash
# Runs once, as root, at the end of the server's first boot (cloud-init
# runcmd), after the users and files in the cloud-config exist.
set -euxo pipefail
export DEBIAN_FRONTEND=noninteractive

# Caddy from its own repository (Ubuntu's package is years behind).
curl -1sLf https://dl.cloudsmith.io/public/caddy/stable/gpg.key |
	gpg --dearmor -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg
curl -1sLf https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt \
	>/etc/apt/sources.list.d/caddy-stable.list
apt-get update
apt-get install -y caddy
install -m 0644 /etc/lastkey/Caddyfile /etc/caddy/Caddyfile
systemctl restart caddy

# Releases belong to the deploy user; the game node only reads them.
install -d -o deploy -g deploy -m 0755 /opt/lastkey /opt/lastkey/releases
visudo -cf /etc/sudoers.d/lastkey-deploy
systemctl daemon-reload
systemctl enable lastkey # starts after the first deploy
