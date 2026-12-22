# Mindon hub: web app + API + agent gateway + local agent in one image.
#   docker build -f deploy/Dockerfile -t mindon .
ARG NODE_IMAGE=node:22-alpine
ARG GO_IMAGE=golang:1.27-alpine
# The -nvidia tags use a base with glibc, which nvidia-smi needs.
ARG BASE_IMAGE=alpine:3.21

FROM --platform=$BUILDPLATFORM ${NODE_IMAGE} AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npx vite build

FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS build
ARG TARGETOS TARGETARCH TARGETVARIANT
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN GOARM=${TARGETVARIANT#v} CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X github.com/aljaz-h/mindon/internal/version.Version=${VERSION}" -o /out/mindon ./cmd/hub \
 && mkdir -p /out/data

FROM ${BASE_IMAGE}
COPY --from=build /out/mindon /usr/local/bin/mindon
COPY --from=build /out/data /data
ENV MINDON_DATA=/data \
    MINDON_ADDR=:8090 \
    HOST_PROC=/host/proc \
    HOST_SYS=/host/sys
VOLUME /data
EXPOSE 8090
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["mindon", "healthcheck"]
ENTRYPOINT ["mindon"]
