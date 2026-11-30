#!/bin/sh
# shellcheck shell=sh
# Source from the workspace root.

sandbox_name=olist-sandbox
sandbox_data=$PWD/.agents/scratch/sandbox
sandbox_database=olist_sandbox
sandbox_pilot=olist-pilot_postgres_1
sandbox_database_url="postgres://postgres@127.0.0.1:5432/$sandbox_database?sslmode=disable"
sandbox_api_port=${SANDBOX_API_PORT:-18090}
sandbox_web_port=${SANDBOX_WEB_PORT:-18787}
sandbox_fake_port=${SANDBOX_FAKE_PORT:-18788}
sandbox_api_url=http://127.0.0.1:8788/public-api/v3
sandbox_token_url=http://127.0.0.1:8788/oauth/token

sandbox_die() {
    printf 'sandbox: %s\n' "$1" >&2
    exit 1
}

sandbox_normalize_port() {
    case "$1" in ''|*[!0-9]*) return 1 ;; esac
    port=${1#"${1%%[!0]*}"}
    [ "${#port}" -le 5 ] && [ "${port:-0}" -ge 1024 ] && [ "$port" -le 65535 ] || return 1
    printf '%s\n' "$port"
}

sandbox_guard() {
    # Exact loopback URLs also rule out DNS changes, redirects through other
    # listeners, proxy credentials, and a path that names a different service.
    [ "${GATEWAY_API_URL-$sandbox_api_url}" = "$sandbox_api_url" ] || sandbox_die 'GATEWAY_API_URL must point to the sandbox fake.'
    [ "${GATEWAY_TOKEN_URL-$sandbox_token_url}" = "$sandbox_token_url" ] || sandbox_die 'GATEWAY_TOKEN_URL must point to the sandbox fake.'
    sandbox_api_port=$(sandbox_normalize_port "$sandbox_api_port") &&
        sandbox_web_port=$(sandbox_normalize_port "$sandbox_web_port") &&
        sandbox_fake_port=$(sandbox_normalize_port "$sandbox_fake_port") || sandbox_die 'Use numeric host ports from 1024 to 65535.'
    [ "$sandbox_api_port" != "$sandbox_web_port" ] &&
        [ "$sandbox_api_port" != "$sandbox_fake_port" ] &&
        [ "$sandbox_web_port" != "$sandbox_fake_port" ] || sandbox_die 'Use three distinct host ports.'
    if [ "${1-}" != --reset ]; then
        sandbox_guard_free_ports
    fi
}

sandbox_guard_free_ports() {
    for sandbox_port in "$sandbox_api_port" "$sandbox_web_port" "$sandbox_fake_port"; do
        sandbox_socket=$(ss -H -tn state listening state bound-inactive "sport = :$sandbox_port") ||
            sandbox_die 'Could not check host TCP ports with ss.'
        [ -z "$sandbox_socket" ] || sandbox_die "Host TCP port $sandbox_port is already in use."
    done
}

sandbox_podman() {
    timeout 30 podman "$@" 9>&-
}

sandbox_pod_exists() {
    sandbox_podman pod exists "$sandbox_name"
}

sandbox_is_owner() {
    sandbox_owner=$(sandbox_podman pod inspect --format '{{index .Labels "org.olist.sandbox.workspace"}}' "$sandbox_name")
    [ "$sandbox_owner" = "$PWD" ] || sandbox_die 'The sandbox belongs to a different workspace.'
}

sandbox_stop() {
    if sandbox_pod_exists; then
        sandbox_is_owner
        sandbox_podman pod rm --force --time 2 "$sandbox_name" >/dev/null
    fi
    if sandbox_podman network exists "$sandbox_name"; then
        sandbox_owner=$(sandbox_podman network inspect --format '{{index .Labels "org.olist.sandbox.workspace"}}' "$sandbox_name")
        [ "$sandbox_owner" = "$PWD" ] || sandbox_die 'The sandbox network belongs to a different workspace.'
        sandbox_podman network rm "$sandbox_name" >/dev/null
    fi
}

sandbox_spec() {
    sandbox_contract=${OLIST_SPEC:-$PWD/.refs/olist-api-v3/swagger.json}
    if [ ! -r "$sandbox_contract" ] && [ -z "${OLIST_SPEC:-}" ]; then
        sandbox_contract=$PWD/../../.refs/olist-api-v3/swagger.json
    fi
    [ -r "$sandbox_contract" ] || sandbox_die 'Set OLIST_SPEC to the pinned swagger.json.'
}

sandbox_wait_database() {
    sandbox_attempt=0
    until timeout 5 podman exec "$sandbox_name-db" pg_isready -q -h 127.0.0.1 -U postgres -d "$sandbox_database" 2>/dev/null; do
        sandbox_attempt=$((sandbox_attempt + 1))
        [ "$sandbox_attempt" -lt 30 ] || sandbox_die 'The sandbox database did not start.'
        sleep 1
    done
}

sandbox_wait_http() {
    sandbox_attempt=0
    until curl --noproxy '*' --fail --silent --max-time 2 "$1" >/dev/null; do
        sandbox_attempt=$((sandbox_attempt + 1))
        [ "$sandbox_attempt" -lt 30 ] || sandbox_die "The $2 listener did not start."
        sleep 1
    done
}
