# Mindon agent: reports one machine to a hub. Tiny and static.
#   docker build -f deploy/agent.Dockerfile -t mindon-agent .
ARG GO_IMAGE=golang:1.27-alpine
ARG CERTS_IMAGE=alpine:3.21
# The -nvidia tags use a base with glibc, which nvidia-smi needs.
ARG BASE_IMAGE=scratch

FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS build
ARG TARGETOS TARGETARCH TARGETVARIANT
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/agent ./cmd/agent
COPY internal/agent ./internal/agent
COPY internal/dockerapi ./internal/dockerapi
COPY internal/protocol ./internal/protocol
COPY internal/version ./internal/version
RUN GOARM=${TARGETVARIANT#v} CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X github.com/aljaz-h/mindon/internal/version.Version=${VERSION}" -o /out/mindon-agent ./cmd/agent \
 && mkdir -p /out/state

# Alpine already ships the CA bundle; copy just that file.
FROM ${CERTS_IMAGE} AS certs

FROM ${BASE_IMAGE}
COPY --from=certs /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/mindon-agent /mindon-agent
COPY --from=build /out/state /var/lib/mindon-agent
ENV HOST_PROC=/host/proc \
    HOST_SYS=/host/sys
VOLUME /var/lib/mindon-agent
ENTRYPOINT ["/mindon-agent"]
