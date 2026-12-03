ARG GO_VERSION=1.27.4
ARG NODE_VERSION=24

# Build the web console
FROM node:${NODE_VERSION}-bookworm AS frontend

WORKDIR /src

COPY web/ ./web/

RUN npm --prefix web ci
RUN npm --prefix web run typecheck
RUN npm --prefix web run build

# Build the appliance
FROM golang:${GO_VERSION}-bookworm AS backend

WORKDIR /src

ENV CGO_ENABLED=0
ENV GOTOOLCHAIN=local

COPY go.mod go.sum ./

RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY api/ ./api/

COPY --from=frontend \
    /src/web/apps/console/dist/ \
    ./internal/appliance/webconsole/dist/

RUN mkdir -p /out && \
    go build \
      -tags webconsole \
      -trimpath \
      -ldflags="-s -w" \
      -o /out/rackosd \
      ./cmd/rackosd && \
    go build \
      -trimpath \
      -ldflags="-s -w" \
      -o /out/rackosctl \
      ./cmd/rackosctl

# Production runtime
FROM debian:bookworm-slim

LABEL org.opencontainers.image.title="RackOS"
LABEL org.opencontainers.image.description="Local-first infrastructure monitoring appliance"
LABEL org.opencontainers.image.source="https://github.com/tschleining/rackos"

RUN apt-get update && \
    apt-get install -y --no-install-recommends \
      ca-certificates && \
    rm -rf /var/lib/apt/lists/*

RUN groupadd --gid 10001 rackos && \
    useradd --uid 10001 \
      --gid 10001 \
      --no-create-home \
      --shell /usr/sbin/nologin \
      rackos && \
    install -d -m 0700 \
      -o rackos -g rackos \
      /var/lib/rackos/data

COPY --from=backend /out/rackosd /usr/local/bin/
COPY --from=backend /out/rackosctl /usr/local/bin/

ENV RACKOS_DATA_DIR=/var/lib/rackos/data
ENV RACKOS_HTTP_ADDR=127.0.0.1:8080
ENV RACKOS_GRPC_ADDR=127.0.0.1:50051

WORKDIR /var/lib/rackos/data

USER rackos

EXPOSE 8080 50051

CMD ["rackosd"]