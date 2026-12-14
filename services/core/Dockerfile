# syntax=docker/dockerfile:1.7
# Builder pinned to the runner's native arch ($BUILDPLATFORM) so multi-arch
# builds cross-compile via Go's toolchain instead of running the whole stage
# under QEMU emulation. TARGETOS/TARGETARCH come from buildx --platform.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS builder

ARG TARGETOS
ARG TARGETARCH

# The build context is the repo root, and go.work is not copied, so the module
# graph comes from the replace line in services/core/go.mod.
ENV GOWORK=off
WORKDIR /src

# Each module's go.mod and go.sum sit at the same relative path as in the repo,
# so the replace lines resolve.
COPY platform/go.mod platform/go.sum ./platform/
COPY services/core/go.mod services/core/go.sum ./services/core/
WORKDIR /src/services/core

# Download deps. Layer is cache-keyed on go.mod/go.sum; the cache mount
# persists the module cache across builds so partial bumps only download the
# delta.
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

# Copy the source
WORKDIR /src
COPY platform/ ./platform/
COPY services/core/ ./services/core/
WORKDIR /src/services/core

# Build the Go app. Cache mounts on the Go build cache + module cache so
# unchanged packages are not recompiled. No `-a`/`-installsuffix cgo`:
# `-a` forces rebuild of every package incl. stdlib, defeating the cache;
# `-installsuffix cgo` is a pre-modules relic.
RUN --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/go/pkg/mod \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -o /app/bin/ ./cmd/api ./cmd/workers ./cmd/dev

# Final image is per-target-arch; buildx assembles the multi-arch manifest.
FROM alpine:latest

RUN apk --no-cache add curl

WORKDIR /root/

COPY --from=builder /app/bin/ ./bin/

# Each ECS service sets its own command. A task with no command runs only the
# API, so it does not start a second set of background work.
CMD ["./bin/api"]
