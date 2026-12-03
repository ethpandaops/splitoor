# syntax=docker/dockerfile:1.29.0@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183

# Images, this frontend included, are pinned by tag and digest. Dependabot
# refreshes the digests weekly; the Go version moves by hand with go.mod and
# .tool-versions. `docker buildx imagetools inspect <image>:<tag>` prints a
# digest.
#
# Release images are built by goreleaser (goreleaser-*.Dockerfile); this
# Dockerfile is for local builds and CI.

# The build stage runs on the build machine whatever the target: Go
# cross-compiles, so another architecture needs no emulation.
FROM --platform=$BUILDPLATFORM golang:1.27.4-trixie@sha256:0265811751813d84b20ece57dc7af6c2f9832595c5e8dc3d138f05aca9f9bf28 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    GOWORK=off go mod download
COPY main.go ./
COPY cmd/ cmd/
COPY pkg/ pkg/
ARG VERSION=dev
ARG COMMIT=none
ARG TARGETOS TARGETARCH
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    GOWORK=off CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath \
      -ldflags="-s -w -X github.com/ethpandaops/splitoor/cmd.Release=${VERSION} -X github.com/ethpandaops/splitoor/cmd.GitCommit=${COMMIT}" \
      -o /out/splitoor .

# Static binary on distroless, running as nonroot.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /out/splitoor /splitoor
EXPOSE 9090
ENTRYPOINT ["/splitoor"]
