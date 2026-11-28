# Harness is a TUI, so the image is built to be run attached to a terminal:
#   podman compose run --rm harness
# The runtime is alpine because the bundled `shell` tool executes /bin/sh and
# the Ctrl-E fallback editor is busybox `vi`.

# ---- build ------------------------------------------------------------------
FROM golang:1.22-alpine AS build

WORKDIR /src

# No third-party modules: only go.mod, not go.sum, is needed.
COPY go.mod ./
COPY main.go ./
COPY types/ ./types/
COPY service/ ./service/
COPY tools-src/ ./tools-src/

ENV CGO_ENABLED=0 GOOS=linux

RUN go build -trimpath -ldflags="-s -w" -o /out/harness . \
 && go build -trimpath -ldflags="-s -w" -o /out/tools/read_file ./tools-src/read_file \
 && go build -trimpath -ldflags="-s -w" -o /out/tools/shell ./tools-src/shell \
 && cp tools-src/*/*.json /out/tools/

# ---- runtime ----------------------------------------------------------------
FROM alpine:3.20

# ca-certificates: for an https:// llama_server_url.
RUN apk add --no-cache ca-certificates \
 && mkdir -p /harness/tools /work

COPY --from=build /out/harness /usr/local/bin/harness

# Default harness home: config.toml and system-context.txt come straight from
# the repo ...
COPY harness/ /harness/
# ... then the freshly built static tools and their manifests replace the
# host-arch binaries and are placed next to config.toml.
COPY --from=build /out/tools/ /harness/tools/
RUN chmod 0755 /harness/tools/read_file /harness/tools/shell

# The container runs as root inside the user namespace. With rootless podman
# that maps to your own user, so files written under /work stay yours.
ENV HARNESS_HOME=/harness \
    TERM=xterm-256color

WORKDIR /work
ENTRYPOINT ["/usr/local/bin/harness"]
