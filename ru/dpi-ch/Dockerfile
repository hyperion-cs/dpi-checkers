FROM --platform=$BUILDPLATFORM node:26-alpine AS frontend
WORKDIR /frontend
COPY webui/frontend/package*.json ./
COPY webui/frontend/src/win98/package.json ./src/win98/
RUN npm ci
COPY webui/frontend/ ./
RUN npm run build

FROM golang:1.27-alpine AS builder
WORKDIR /build
RUN apk add --no-cache git

COPY . .
COPY --from=frontend /frontend/dist ./webui/frontend/dist

ARG VERSION=dev
RUN \
    go build \
    -o dpich \
    -ldflags "-s -w \
      -X github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/version.Value=${VERSION} \
      -X github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/version.containerBuild=true" \
    -trimpath \
    .

FROM alpine:3.24 AS runner
RUN apk add --no-cache ca-certificates
ENV TERM=xterm-256color XDG_CONFIG_HOME=/etc XDG_DATA_HOME=/var/lib
COPY --from=builder /build/dpich /usr/bin/dpich
COPY config/template.yaml /etc/dpich/config.yaml
WORKDIR /work

ENTRYPOINT ["/usr/bin/dpich"]
