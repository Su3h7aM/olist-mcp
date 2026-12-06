# shellcheck shell=sh
# Source from the repository root. Helpers of the scripts that run an isolated
# Compose project in a scratch directory.

engine=${CONTAINER_ENGINE:-podman}
container() { timeout 30s "$engine" "$@"; }

# scratch_project TICKET NAME sets work (a private directory) and project (its
# Compose project name).
scratch_project() {
    mkdir -p ".agents/scratch/$1"
    work=$(mktemp -d "$PWD/.agents/scratch/$1/$2-XXXXXXXX")
    project=$(printf '%s' "${work##*/}" | tr '[:upper:]' '[:lower:]')
}

service_id() {
    container ps -aq --filter "label=com.docker.compose.project=$project" --filter "label=com.docker.compose.service=$1"
}
