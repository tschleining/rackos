ARG GO_VERSION=1.27.4

FROM golang:${GO_VERSION}-bookworm AS golang

FROM node:24-bookworm AS base

COPY --from=golang /usr/local/go /usr/local/go

ENV PATH="/usr/local/go/bin:${PATH}" \
    GOTOOLCHAIN=local \
    GOMODCACHE=/cache/go-mod \
    GOCACHE=/cache/go-build \
    npm_config_cache=/cache/npm \
    CI=true

RUN apt-get update && \
    apt-get install -y --no-install-recommends \
        ca-certificates \
        curl \
        gcc \
        git \
        libc6-dev \
        libnss3-tools && \
    rm -rf /var/lib/apt/lists/*

RUN mkdir -p \
    /cache/go-mod \
    /cache/go-build \
    /cache/npm

WORKDIR /workspace

FROM base AS browser

ARG PLAYWRIGHT_VERSION

ENV PLAYWRIGHT_BROWSERS_PATH=/opt/playwright-browsers

RUN test -n "${PLAYWRIGHT_VERSION}" && \
    npm install \
        --prefix /tmp/rackos-playwright \
        --no-audit \
        --no-fund \
        --no-package-lock \
        "@playwright/test@${PLAYWRIGHT_VERSION}" && \
    /tmp/rackos-playwright/node_modules/.bin/playwright \
        install --with-deps chromium && \
    rm -rf \
        /tmp/rackos-playwright \
        /var/lib/apt/lists/*
