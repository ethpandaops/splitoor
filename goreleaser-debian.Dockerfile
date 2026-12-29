# Debian variant, for when a shell is needed. Pinned by digest; Dependabot
# refreshes it.
FROM debian:trixie-slim@sha256:faa19aad47c2bab02ff384beff2e98af8a452d6a089015a639b502e123d48979
RUN apt-get update && apt-get -y upgrade && apt-get install -y --no-install-recommends \
  ca-certificates \
  && apt-get clean \
  && rm -rf /var/lib/apt/lists/* \
  && useradd --system --uid 65532 --user-group --no-create-home --shell /usr/sbin/nologin nonroot
COPY splitoor* /splitoor
USER 65532:65532
ENTRYPOINT ["/splitoor"]
