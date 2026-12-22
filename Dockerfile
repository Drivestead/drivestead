# syntax=docker/dockerfile:1
# Drivestead - vehicle expense tracker. Multi-stage build:
#   1. web    : build the React frontend (Node, build-time only)
#   2. build  : compile a static Go binary with the frontend embedded
#   3. final  : distroless static image, non-root, no shell or package manager

# Base images are pinned by digest (multi-arch index) so a re-pushed tag
# can't change what gets built; Dependabot proposes digest updates.

FROM --platform=$BUILDPLATFORM node:26-alpine@sha256:5f34ae846dc28d3666d2929d94301a3cf79ca946c36f467525ee869dfb171e33 AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
ARG TARGETOS TARGETARCH
ARG VERSION=dev
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-trimpath
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY web/embed.go web/embed.go
COPY --from=web /src/web/dist/ web/dist/
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH go build -tags nodynamic \
      -ldflags "-s -w -X github.com/Drivestead/drivestead/internal/app.Version=${VERSION}" \
      -o /out/bin/drivestead ./cmd/drivestead \
    && ln -s drivestead /out/bin/vet
# /data and /backups must exist and belong to the runtime user so fresh
# named volumes inherit the right owner. /backups is deliberately not a
# VOLUME: if nothing is mounted there the app notices and falls back to
# /data/backups with a warning, instead of writing to an anonymous volume.
RUN mkdir -p /out/data /out/backups && chmod 0700 /out/data /out/backups

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
ARG VERSION=dev
LABEL org.opencontainers.image.title="Drivestead" \
      org.opencontainers.image.description="Self-hosted tracker for fuel, service and upgrades" \
      org.opencontainers.image.source="https://github.com/Drivestead/drivestead" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.licenses="AGPL-3.0-only"
# Copying the folder keeps /vet as a link, so health checks and commands
# written before the rename still work.
COPY --from=build /out/bin/ /
COPY LICENSE NOTICE THIRD_PARTY_NOTICES.txt /licenses/
COPY --from=build --chown=65532:65532 /out/data /data
COPY --from=build --chown=65532:65532 /out/backups /backups
# GOMEMLIMIT makes the Go GC work harder before the container's memory
# limit (compose sets 512m) is reached, instead of being OOM-killed.
ENV DRIVESTEAD_DATA_DIR=/data \
    DRIVESTEAD_LISTEN_ADDR=:8080 \
    TMPDIR=/data/tmp \
    GOMEMLIMIT=400MiB
USER 65532:65532
VOLUME ["/data"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 CMD ["/drivestead", "healthcheck"]
ENTRYPOINT ["/drivestead"]
CMD ["serve"]
