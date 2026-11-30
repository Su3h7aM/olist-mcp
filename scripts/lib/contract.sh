# shellcheck shell=sh
# Source from the workspace root. Pass true to allow a temporary CI download.

contract_prepare() {
    if [ -z "${OLIST_SPEC:-}" ]; then
        primary=$PWD
        if [ -f .jj/repo ]; then
            # A linked workspace has a pointer to the shared .jj/repo directory.
            shared_repo=$(cat .jj/repo)
            case "$shared_repo" in
                /*) ;;
                *) shared_repo=.jj/$shared_repo ;;
            esac
            primary=$(cd -P -- "$shared_repo/../.." && pwd)
        fi
        contract=$primary/.refs/olist-api-v3/swagger.json
        if [ -f "$contract" ]; then
            OLIST_SPEC=$contract
        elif [ "${1:-}" = true ]; then
            url=$(awk -F '|' '$2 == " `olist-api-v3/` " { print $4; exit }' .refs/REFERENCES.md | tr -d ' ')
            if [ -z "$url" ]; then
                echo 'contract: Olist contract URL missing from .refs/REFERENCES.md.' >&2
                exit 1
            fi
            spec_dir=$(mktemp -d)
            trap 'rm -rf -- "$spec_dir"' EXIT
            OLIST_SPEC=$spec_dir/swagger.json
            curl --fail --silent --show-error --location --retry 3 --max-time 120 \
                --output "$OLIST_SPEC" "$url"
        fi
    fi

    case "${OLIST_SPEC:-}" in
        '') echo 'contract: Set OLIST_SPEC to the pinned swagger.json or put it in .refs/olist-api-v3/ in the primary checkout.' >&2; exit 1 ;;
        /*) ;;
        *) OLIST_SPEC=$PWD/$OLIST_SPEC ;;
    esac
    if [ ! -f "$OLIST_SPEC" ] || [ ! -r "$OLIST_SPEC" ]; then
        echo "contract: Cannot read the Olist contract at $OLIST_SPEC." >&2
        exit 1
    fi
    if ! expected=$(sed -n 's/^const SpecSHA256 = "\([0-9a-f]*\)"$/\1/p' internal/catalog/catalog_gen.go 2>/dev/null) || [ "${#expected}" -ne 64 ]; then
        echo 'contract: cannot read SpecSHA256 from internal/catalog/catalog_gen.go' >&2
        exit 1
    fi
    actual=$(sha256sum < "$OLIST_SPEC")
    if [ "${actual%% *}" != "$expected" ]; then
        echo "contract: SHA-256 of $OLIST_SPEC does not match catalog.SpecSHA256 ($expected)." >&2
        exit 1
    fi
    printf 'contract: %s\n' "$OLIST_SPEC" >&2
    export OLIST_SPEC
}
