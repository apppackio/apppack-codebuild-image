FROM golang:1.27-alpine AS builder
# Set by BuildKit to the architecture being built for (amd64, arm64).
ARG TARGETARCH
RUN apk add --no-cache curl
ENV PACK_VER=0.40.11
RUN set -ex && \
    mkdir -p /tmp/pack && \
    cd /tmp/pack && \
    case "${TARGETARCH:-amd64}" in \
      amd64) PACK_ASSET="pack-v$PACK_VER-linux.tgz" ;; \
      arm64) PACK_ASSET="pack-v$PACK_VER-linux-arm64.tgz" ;; \
      *) echo "unsupported TARGETARCH: $TARGETARCH" >&2; exit 1 ;; \
    esac && \
    curl -sLO "https://github.com/buildpacks/pack/releases/download/v$PACK_VER/$PACK_ASSET" && \
    tar xvzf "$PACK_ASSET"

WORKDIR /go/src/github.com/apppackio/codebuild-image/builder
COPY ./builder .
RUN go build -o /go/bin/apppack-builder main.go

FROM docker:29-dind
COPY --from=builder /tmp/pack/pack /usr/local/bin/pack
# CodeBuild runs /bin/bash on ARM hosts (the x86 agent copes without it).
RUN apk add --no-cache git bash
COPY --from=builder /go/bin/apppack-builder /usr/local/bin/apppack-builder
