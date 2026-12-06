# shellcheck shell=sh
# Source this file from the repository root.

# The base Compose service owns the pin for local tests, CI and backup builds.
postgres_image() {
    awk '
        /^  [^ ]/ { postgres = ($0 == "  postgres:") }
        postgres && $1 == "image:" { print $2; found = 1; exit }
        END { if (!found) exit 1 }
    ' compose.yaml
}

# find_runtime sets runtime to a working container engine.
find_runtime() {
    if command -v podman >/dev/null 2>&1 && timeout 10 podman info >/dev/null 2>&1; then
        runtime=podman
    elif command -v docker >/dev/null 2>&1 && timeout 10 docker info >/dev/null 2>&1; then
        runtime=docker
    else
        echo 'Start Podman or Docker to run this stack.' >&2
        return 1
    fi
}

# wait_for SECONDS MESSAGE COMMAND... runs COMMAND once a second until it
# succeeds. After SECONDS failures it prints MESSAGE, if any, and returns 1.
wait_for() {
    wait_left=$1
    wait_message=$2
    shift 2
    until "$@"; do
        wait_left=$((wait_left - 1))
        if [ "$wait_left" -le 0 ]; then
            [ -z "$wait_message" ] || echo "$wait_message" >&2
            return 1
        fi
        sleep 1
    done
}

# start_postgres DATABASE CONTAINER starts a container named CONTAINER with the
# empty database DATABASE on a free loopback port. The name tells who owns the
# container, and a second start with the same name fails. It sets container (for
# stop_postgres, also after a failure) and database_port.
start_postgres() {
    pg_image=$(postgres_image)
    container=$(timeout 180 "$runtime" run --detach --rm --name "$2" -e POSTGRES_HOST_AUTH_METHOD=trust -e "POSTGRES_DB=$1" \
        -p 127.0.0.1::5432 "$pg_image")
    database_port=$(timeout 10 "$runtime" port "$container" 5432/tcp)
    database_port=${database_port##*:}

    wait_for 30 'The database did not start.' timeout 5 "$runtime" exec "$container" pg_isready -q -h 127.0.0.1 -U postgres
}

# stop_postgres removes the container of start_postgres, if one started.
stop_postgres() {
    if [ -n "${container:-}" ]; then
        timeout 15 "$runtime" stop -t 2 "$container" >/dev/null 2>&1 || :
        container=
    fi
}
