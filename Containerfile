FROM docker.io/library/golang:1.27.4-alpine3.24@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
COPY go.mod go.sum .mise/config.toml ./
RUN test "$(go env GOVERSION)" = "go$(sed -n 's/^go = "\([^"]*\)"$/\1/p' config.toml)" && go mod download
COPY cmd/gateway ./cmd/gateway
COPY internal ./internal
RUN go build -buildvcs=false -trimpath -o /out/gateway ./cmd/gateway

FROM docker.io/library/alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/gateway /usr/local/bin/gateway
COPY scripts/gateway-healthcheck /usr/local/bin/gateway-healthcheck
USER 10001:10001
HEALTHCHECK CMD ["/usr/local/bin/gateway-healthcheck"]
ENTRYPOINT ["/usr/local/bin/gateway"]
CMD ["serve"]
