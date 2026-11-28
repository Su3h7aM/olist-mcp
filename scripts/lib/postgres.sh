# shellcheck shell=sh
# Throwaway PostgreSQL for the local stacks. Source this file, do not run it.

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

# start_postgres DATABASE CONTAINER starts a container named CONTAINER with the
# empty database DATABASE on a free loopback port. The name tells who owns the
# container, and a second start with the same name fails. It sets container (for
# stop_postgres, also after a failure) and database_port.
start_postgres() {
    container=$(timeout 180 "$runtime" run --detach --rm --name "$2" -e POSTGRES_HOST_AUTH_METHOD=trust -e "POSTGRES_DB=$1" \
        -p 127.0.0.1::5432 docker.io/library/postgres:18-alpine)
    database_port=$(timeout 10 "$runtime" port "$container" 5432/tcp)
    database_port=${database_port##*:}

    attempt=0
    until timeout 5 "$runtime" exec "$container" pg_isready -q -h 127.0.0.1 -U postgres; do
        attempt=$((attempt + 1))
        if [ "$attempt" -ge 30 ]; then
            echo 'The database did not start.' >&2
            return 1
        fi
        sleep 1
    done
}

# stop_postgres removes the container of start_postgres, if one started.
stop_postgres() {
    if [ -n "${container:-}" ]; then
        timeout 15 "$runtime" stop -t 2 "$container" >/dev/null 2>&1 || :
        container=
    fi
}
