#!/usr/bin/env fish
# Create a local olist-mcp install: data directory, owner password, token key and
# config.json. Safe to re-run: existing secrets are never overwritten.
#
# Usage:
#     ./scripts/setup.fish                 # defaults, loopback on port 8094
#     ./scripts/setup.fish 8094 my.example.com
#
# Fill in the two Olist placeholders in config.json with the client id and secret
# from your Olist app (https://erp.tiny.com.br/apps), then register this redirect
# URI there:
#
#     https://<public_url host>/oauth/olist/callback
#
# Olist only accepts an https redirect URI, so a local-only trial needs either a
# tunnel (Cloudflare, ngrok, tailscale funnel) or a hostname that resolves to
# this machine.

set -l port 8094
set -l host olist.example.com
if test (count $argv) -ge 1
    set port $argv[1]
end
if test (count $argv) -ge 2
    set host $argv[2]
end

set -l state $HOME/.local/share/olist-mcp
set -l confdir $HOME/.config/olist-mcp
mkdir -p $state/data $confdir
chmod 700 $state $confdir

set -l binary olist-mcp
if test -x ./olist-mcp
    set binary ./olist-mcp
else if type -q olist-mcp
    set binary olist-mcp
else
    echo "build first: CGO_ENABLED=0 go build -o olist-mcp ./cmd/olist-mcp" >&2
    exit 1
end

if not test -f $confdir/token-key
    $binary -generate-token-key > $confdir/token-key
    chmod 600 $confdir/token-key
    echo "wrote $confdir/token-key"
end

if not test -f $confdir/olist-secret
    printf 'REPLACE-WITH-YOUR-OLIST-CLIENT-SECRET' > $confdir/olist-secret
    chmod 600 $confdir/olist-secret
    echo "wrote $confdir/olist-secret (fill it in)"
end

if test -f $confdir/config.json
    echo "$confdir/config.json already exists, leaving it alone"
else
    $binary -generate-owner-secret 2> $confdir/owner-hash.tmp > $confdir/owner-password
    set -l ownerhash (string replace 'owner_password_hash: ' '' < $confdir/owner-hash.tmp | string trim)
    rm -f $confdir/owner-hash.tmp
    chmod 600 $confdir/owner-password

    printf '{\n  "listen": "127.0.0.1:%s",\n  "public_url": "https://%s",\n  "data_dir": "%s/data",\n  "owner_password_hash": "%s",\n  "token_key_file": "%s/token-key",\n  "sync_interval_minutes": 15,\n  "accounts": [\n    {\n      "id": "loja-a",\n      "display_name": "Loja A",\n      "client_id": "REPLACE-WITH-OLIST-CLIENT-ID",\n      "client_secret_file": "%s/olist-secret",\n      "reads_per_minute": 30\n    }\n  ]\n}\n' \
        $port $host $state $ownerhash $confdir $confdir > $confdir/config.json
    chmod 600 $confdir/config.json

    echo "wrote $confdir/config.json"
    echo
    echo "owner password (shown once, saved to $confdir/owner-password):"
    cat $confdir/owner-password
end

echo
echo "next:"
echo "  1. edit $confdir/config.json  -> accounts[0].client_id"
echo "  2. edit $confdir/olist-secret -> the app's client secret"
echo "  3. register the redirect URI in the Olist app:"
echo "         https://$host/oauth/olist/callback"
echo "  4. start:"
echo "         $binary -config $confdir/config.json"
echo "  5. open /admin, sign in, press Connect, approve in Olist"
