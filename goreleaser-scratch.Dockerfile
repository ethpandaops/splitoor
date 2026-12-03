# goreleaser builds with CGO, so the binary needs glibc: distroless/cc.
# Pinned by digest; Dependabot refreshes it.
FROM gcr.io/distroless/cc-debian12:nonroot@sha256:9dac0a79194e45a7da0158a9c6da57b217585af0786db3845d1f0ec1a0dd182f
COPY splitoor* /splitoor
ENTRYPOINT ["/splitoor"]
