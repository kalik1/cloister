# Cloister's image: ghcr.io/kalik1/cloister:<version>
#
# One static binary with the subcommands controller, gateway, boot and agent. The image also carries the agent for
# both architectures (/agents/cloister-linux-<arch>): the boot server gives it to the physical machines.
#
# Build context: the repository root. The builder cross-compiles and the final stage only copies: no emulation.

# GO_VERSION is the toolchain line of operator/go.mod (CI checks it).
ARG GO_VERSION=1.26.12
ARG GO_IMAGE=docker.io/library/golang:${GO_VERSION}-alpine
ARG BASE_IMAGE=gcr.io/distroless/static-debian12:nonroot

FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS build
WORKDIR /src
COPY operator/go.mod operator/go.sum ./
RUN go mod download
ARG VERSION=dev
COPY operator/ ./
RUN --mount=type=cache,target=/root/.cache/go-build \
    for arch in amd64 arm64; do \
      CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
        -o /out/cloister-linux-$arch ./cmd/cloister || exit 1; \
    done

FROM ${BASE_IMAGE}
ARG TARGETARCH
ARG VERSION=dev
LABEL org.opencontainers.image.title="Cloister" \
      org.opencontainers.image.description="Hosted Kubernetes clusters inside Kubernetes: controllers, gateway API, bare-metal boot server and agent" \
      org.opencontainers.image.source="https://github.com/kalik1/cloister" \
      org.opencontainers.image.licenses="GPL-3.0-only" \
      org.opencontainers.image.version="${VERSION}"
COPY --from=build /out/cloister-linux-${TARGETARCH} /cloister
COPY --from=build /out/ /agents/
USER 65532:65532
ENTRYPOINT ["/cloister"]
