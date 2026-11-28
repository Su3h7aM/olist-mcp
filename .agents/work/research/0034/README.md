# MCP SDK spike

Measured on 2026-11-27 with Go `1.27.4` on Linux amd64. The spike uses fictional bearer tokens, an in-memory grant lookup, and real HTTP requests to `httptest.NewServer`. The two tools use fixture data. The delete tool has no side effects.

## Results

| Option | Adapter lines | Runtime dependency modules | Isolated module graph | Protocol tested |
| --- | ---: | ---: | ---: | --- |
| Official `modelcontextprotocol/go-sdk` `v1.8.0` | 72 | 9 (SDK + 8) | 12 (SDK + 11) | `2025-11-25` with sessions. `2026-07-28` without sessions. |
| `mark3labs/mcp-go` `v1.6.0` | 79 | 7 (SDK + 6) | 14 (SDK + 13) | `2025-11-25` with sessions. `2026-07-28` without sessions. |
| Standard library | 182 | 0 | 0 | A JSON-response subset of `2025-11-25` with sessions. |

Line counts from `wc -l` after `gofmt`. The counts include imports, build tags and blank lines. Each adapter also uses 91 shared lines for the fake Gateway middleware, grants and tool fixtures. Runtime counts use unique non-standard-library modules from `go list -deps` with one build tag and no tests. The isolated graph counts use `go list -m all` with only that SDK as a direct requirement. They include modules the handler does not import. The combined spike graph selects `jsonschema-go v0.4.3` for Mark3Labs, whose own `go.mod` names `v0.4.2`.

- Official runtime modules: `google/jsonschema-go v0.4.3`, `segmentio/encoding v0.5.4`, `segmentio/asm v1.1.3`, `yosida95/uritemplate/v3 v3.0.2`, `golang.org/x/oauth2 v0.35.0`, `golang.org/x/sync v0.20.0`, `golang.org/x/sys v0.41.0`, `golang.org/x/time v0.15.0`, and the SDK. The Gateway already uses the four `golang.org/x` modules at newer versions.
- Mark3Labs runtime modules: `google/jsonschema-go v0.4.3`, `google/uuid v1.6.0`, `santhosh-tekuri/jsonschema/v6 v6.0.2`, `spf13/cast v1.7.1`, `yosida95/uritemplate/v3 v3.0.2`, `golang.org/x/text v0.14.0`, and the SDK. The Gateway already uses `golang.org/x/text v0.44.0`.
- The standard-library handler demonstrates the fixture contract. Its line count is a lower bound. It lacks full initialization validation, session expiry, general JSON-RPC validation, SSE, and modern protocol support.

## Releases and licences

| Option | Exact release pin | Module checksum | `go.mod` checksum | Maintenance and licence |
| --- | --- | --- | --- | --- |
| Official | `v1.8.0` at `3f3b699b2b67e1ed033a63d6651671dab53c2d32` | `h1:KIvahhYqwtbeniWVPs3TcXEA7b8jEtwfBpOTAI+Urx4=` | `h1:dL7u98E/zjJTGzEq+j30jQ8K2k1mb6LeAH4inEcSGts=` | Latest stable on 2026-11-27. Stable dated 2026-09-14. `v1.9.0-pre.1` dated 2026-11-17 shows current development. `LICENSE:1` describes the Apache-2.0 transition, with MIT for contributions that retain it and CC-BY-4.0 for non-spec documentation. |
| Mark3Labs | `v1.6.0` at `077651fd11326d4e6e7cfbf2382bf4b4a6f0a995` | `h1:Nzj5dbKV2c++oRbyPyhHC1iNwk36uvTeFO6HXnPft6o=` | `h1:6L8eBboqlAMnYrvl8rpbUeV2qE/SJh52aVGrXIomVb0=` | Latest stable on 2026-11-27. Stable dated 2026-11-19, following `v1.5.0` on 2026-10-30. `LICENSE:1` says MIT. |
| Standard library | Go `1.27.4` | Go toolchain pin | Go toolchain pin | Go release maintenance and BSD-3-Clause library licence. The Gateway owns MCP updates. |

Release dates came from GitHub. Commit IDs and checksums came from `go mod download -json`. The official SDK declares Go `1.25.0`. Mark3Labs declares Go `1.25.5`. Both declare support through `2026-07-28` and back to `2024-11-05`. The oldest version used the earlier HTTP+SSE transport. The tests cover the two protocol versions in the results table. The XERJ reference is a separate source snapshot. Use the release pins above for dependency resolution. [Official releases](https://github.com/modelcontextprotocol/go-sdk/releases) · [Mark3Labs releases](https://github.com/mark3labs/mcp-go/releases)

## HTTP evidence

The common test checks exact `/mcp` routing, rejection without a bearer, different tool lists for two credentials, read and delete annotations, a denied direct call, and a successful `structuredContent` result with accounts, fixed filters and `complete`. It also checks `413` above 4 KiB, grant changes and revocation during one session, rejection of a second credential's list, cancel and delete requests for that session, and `404` after the owner deletes it. A separate authenticated POST with `notifications/cancelled` must cancel the waiting tool's Go context. For `2026-07-28`, each SDK must list tools without creating a session and cancel a waiting tool when its HTTP POST ends.

The official SDK returned `403` for a known session with another credential. The Mark3Labs adapter and the standard-library handler returned `404`. The tests allow both status codes. In the official SDK, the handler reads the live grant from `RequestExtra.TokenInfo.Extra`, and `TokenInfo.UserID` binds the legacy session to the Gateway credential ID. Mark3Labs passes the request context to `WithToolFilter`, which filters both list and call. Its adapter adds session ownership because the bundled stateful ID manager checks session existence without a credential. The fixture uses its in-memory manager and does not set an idle TTL. A production Mark3Labs adapter would need bounded expiry and cleanup for both stores.

The official SDK needs one stateful handler for legacy clients and one stateless handler for `2026-07-28`. The modern request needs `Mcp-Method`, `Mcp-Name` for a named call, and protocol and client capability metadata. The Mark3Labs handler accepts both versions on one route. With the official SDK, the list middleware filters after SDK pagination. The SDK cursor carries the last tool name before filtering as a base64-encoded Go `gob` value. For the first small catalog, test that all tools fit on one page. If the catalog needs multiple pages, filter by grant before creating cursors. Always enforce policy on the call path. [Stable tool keys](https://github.com/modelcontextprotocol/go-sdk/blob/v1.8.0/mcp/server.go#L261) · [Stable cursor code](https://github.com/modelcontextprotocol/go-sdk/blob/v1.8.0/mcp/server.go#L2185)

## Gateway integration for issue 0028

Mount one exact `/mcp` path in `server.NewAPI`, with the API observer, forwarding-header handling and the shared Gateway credential lookup. The current `requireCredential` resolves a digest, records the credential, puts the live grant in context, and removes `Authorization`. The spike verified the SDK auth adapter after the fake lookup and removed the header before the transport. Issue 0028 must preserve the Gateway's auth error and logging behavior when it passes that verified identity and grant to the SDK. Keep request logging in the API wrapper and policy, filters and write logs in the Gateway. Set a response row and byte limit before encoding, and set completeness from paging and replica coverage. The fixture only measures a request body limit.

The API listener uses a finite `WriteTimeout`, and its observer's writer implements `Unwrap`, which the official SDK's `http.ResponseController` can follow for SSE. Use bounded JSON POSTs for the first tool set. If clients need SSE, test streaming with the real listener deadline, access log behavior and shutdown. The official SDK's default loopback protection rejects a non-loopback `Host` on a loopback socket. Verify Cloudflare's forwarded Host for the api hostname. If needed, enforce the configured Host and Origin at the Gateway boundary before disabling the SDK's loopback check. The spike used a loopback Host. Cloudflare and client OAuth discovery behavior remain unverified.

Legacy sessions also need an idle timeout, a capacity limit and a restart policy. The official SDK holds raw session IDs as in-memory map keys. Confirm how the session-hash invariant in `ARCH.md` applies before enabling legacy sessions in production. If the invariant applies in memory, arrange for a hash-based lookup or use the modern transport wherever clients support it. The spike confirmed the SDK's credential binding and explicit DELETE. It did not test a full session inventory, restart, or client support matrix.

## Vulnerability checks

- XERJ `go-vulndb` found official SDK advisories `GO-2026-5771` and `GO-2026-4569`. The public OSV records confirm fixes in `v1.4.0` and `v1.3.1`. `v1.8.0` is outside both affected ranges. The Mark3Labs query returned cross-module matches. I found no advisory naming its module in those hits or in the live scan. [GO-2026-5771](https://vuln.go.dev/ID/GO-2026-5771.json) · [GO-2026-4569](https://vuln.go.dev/ID/GO-2026-4569.json)
- `govulncheck v1.10.0` with the live Go database reported zero reachable and zero imported-package findings for all three Linux builds. It reported one official adapter module-level finding in `x/sys v0.41.0` (Windows only, fixed in `v0.44.0`) and two Mark3Labs module-level findings in `x/text v0.14.0` (fixed in `v0.39.0` and `v0.41.0`). The Gateway's current `x/sys v0.50.0` and `x/text v0.44.0` contain those fixes. Recheck the resolved 0028 module graph at integration. [GO-2026-5024](https://pkg.go.dev/vuln/GO-2026-5024) · [GO-2026-5970](https://pkg.go.dev/vuln/GO-2026-5970) · [GO-2026-6629](https://pkg.go.dev/vuln/GO-2026-6629)

## Reproduce

Run from the `agent-3` workspace. The spike sources, exact `go.sum` and raw logs are in ignored `.agents/scratch/0034/`. The fixtures use no database or Olist API.

`go test -race -tags 'official,mark,native' -count=5 -timeout 20s` passed all 15 subtests. `go vet` passed for each tag. The Gateway gate passed with `mise run gate` on `dev` commit `4c07ef1b` plus the issue change. The gate output ends with `gate: passed`.

```sh
scratch="$PWD/.agents/scratch/0034"
export GOMODCACHE="$scratch/mod" GOCACHE="$scratch/cache" GOWORK=off
for tag in official mark native; do
    timeout 30 go -C "$scratch/spike" test -v -race -tags "$tag" -count=1 -timeout 15s
    timeout 30 go -C "$scratch/spike" vet -tags "$tag" .
    timeout 30 go -C "$scratch/spike" list -deps -tags "$tag" -f '{{with .Module}}{{.Path}} {{.Version}}{{end}}' . |
        sed '/^$/d; /^spike.local/d' | sort -u
done
```

## Sources read

- `mcp-go go-sdk/mcp/streamable.go:288`, `:624` and `:955` (commit `13d3c71f7f58d668d74ed67df680e686e9e09709`). The constructor, owner check, and protocol split are also in the stable release at `mcp/streamable.go:231`, `:559` and `:871` (commit `3f3b699b2b67e1ed033a63d6651671dab53c2d32`). [Official stable source](https://github.com/modelcontextprotocol/go-sdk/blob/v1.8.0/mcp/streamable.go)
- `mcp-go go-sdk/mcp/protocol.go:2065` and `mcp-go go-sdk/mcp/shared.go:726` (commit `13d3c71f7f58d668d74ed67df680e686e9e09709`). In the stable release, `mcp/protocol.go:1964` defines the hints, `mcp/shared.go:631` defines `RequestExtra`, and `mcp/server.go:979` shows pagination before the middleware receives the result. [Stable protocol](https://github.com/modelcontextprotocol/go-sdk/blob/v1.8.0/mcp/protocol.go#L1964) · [Stable request metadata](https://github.com/modelcontextprotocol/go-sdk/blob/v1.8.0/mcp/shared.go#L631) · [Stable list implementation](https://github.com/modelcontextprotocol/go-sdk/blob/v1.8.0/mcp/server.go#L979)
- Mark3Labs `mcp/version.go:12`, `server/server.go:463`, `server/streamable_http.go:2389`, and `server/inflight_request.go:24` (commit `077651fd11326d4e6e7cfbf2382bf4b4a6f0a995`). [Version support](https://github.com/mark3labs/mcp-go/blob/v1.6.0/mcp/version.go#L12) · [Tool filter](https://github.com/mark3labs/mcp-go/blob/v1.6.0/server/server.go#L463) · [Session manager](https://github.com/mark3labs/mcp-go/blob/v1.6.0/server/streamable_http.go#L2389) · [Cancellation](https://github.com/mark3labs/mcp-go/blob/v1.6.0/server/inflight_request.go#L24)
- `olist-erp olist-mcp/README.en.md:40` (commit `be6723cdbf65047cbf2ff21d83108a10855aa8fd`) describes one hosted discovery tool. Line 56 says the server is proprietary. `olist-erp DataCore/docs/superpowers/plans/2026-10-09-inadimplencia.md:3699` (commit `5aecf770dcf5e018d14c2d0ef24785524c36536d`) describes a production check. These sources supplied no Go transport code for the spike.
