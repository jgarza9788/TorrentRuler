# syntax=docker/dockerfile:1

FROM golang:1.26-alpine AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ cmd/
COPY internal/ internal/
# Pure Go (the SQLite driver is modernc.org/sqlite), so a static binary for whatever platform
# buildx targets; wwwroot is embedded in it.
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/torrentruler ./cmd/torrentruler

# Derive the Settings > Info card's commit/branch straight from the build context's .git dir,
# so a plain `docker build .` / `docker compose build` picks them up with no host-side steps.
# Kept after the build step above so committing (with no code change) doesn't bust the
# build cache -- only this cheap layer re-runs. Falls back to "unknown" if .git is
# somehow missing (e.g. building from a source tarball) rather than failing the build.
RUN apk add --no-cache git
COPY .git/ .git/
RUN { \
        echo "TORRENTRULER_GIT_SHA=$(git rev-parse --short HEAD 2>/dev/null || echo unknown)"; \
        echo "TORRENTRULER_GIT_BRANCH=$(git branch --show-current 2>/dev/null || echo unknown)"; \
    } > /build-info.env

FROM alpine:3 AS runtime
WORKDIR /app

# The auto-derived /build-info.env (above) is the default; these ARGs remain as a manual
# override for cases it can't cover (e.g. building from a tarball with no .git, or CI wanting
# a friendlier label than the raw branch name). Left unset, ENV below is empty and
# docker-entrypoint.sh falls back to /build-info.env at container start. Purely cosmetic --
# only feeds the Settings > Info card; empty/"unknown" counts as unset.
ARG GIT_SHA=
ARG GIT_BRANCH=
ENV TORRENTRULER_GIT_SHA=$GIT_SHA \
    TORRENTRULER_GIT_BRANCH=$GIT_BRANCH
COPY --from=build /build-info.env /build-info.env

# tzdata: rules resolve arbitrary IANA zone IDs at runtime (cron validation, the rule
# scheduler), and compose passes TZ. Alpine ships none by default.
# su-exec: ~20 KB busybox-native stand-in for gosu (~2 MB); the entrypoint uses it
# to drop from root to the non-root "app" user after fixing volume ownership.
# No curl -- busybox already provides the wget used by the HEALTHCHECK below.
#
# "app" keeps the UID/GID 1654 the .NET images used, so volumes written by earlier images
# stay owned by it. /data holds the SQLite DB and the data-protection key ring; /log holds
# the rolling log files. chown them now so "app" can write to them. A bind mount will re-set
# this to the host dir's owner, which is why the entrypoint re-applies the chown at runtime.
RUN apk add --no-cache tzdata su-exec \
    && addgroup -g 1654 app \
    && adduser -u 1654 -G app -D app \
    && mkdir -p /data /log \
    && chown app:app /data /log

COPY --from=build /out/torrentruler /app/torrentruler
COPY --chmod=0755 docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh

# ASPNETCORE_HTTP_PORTS is what the .NET base image set; URLS overrides it (with the same
# startup warning as before).
ENV ASPNETCORE_HTTP_PORTS=8080 \
    ASPNETCORE_URLS=http://+:8080 \
    ASPNETCORE_ENVIRONMENT=Production \
    TORRENTRULER_DATA_DIR=/data \
    TORRENTRULER_LOG_DIR=/log

EXPOSE 8080
VOLUME ["/data", "/log"]

# Deliberately NOT `USER app` here: the entrypoint starts as root so it can chown
# freshly bind-mounted /data and /log, then exec's the app as "app" via su-exec.

HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
CMD ["/app/torrentruler"]
