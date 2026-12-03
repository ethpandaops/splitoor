# Debian variant, for when a shell is needed. Pinned by digest; Dependabot
# refreshes it.
FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
RUN apt-get update && apt-get -y upgrade && apt-get install -y --no-install-recommends \
  ca-certificates \
  && apt-get clean \
  && rm -rf /var/lib/apt/lists/* \
  && useradd --system --uid 65532 --user-group --no-create-home --shell /usr/sbin/nologin nonroot
COPY splitoor* /splitoor
USER 65532:65532
ENTRYPOINT ["/splitoor"]
