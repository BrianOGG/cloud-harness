# syntax=docker/dockerfile:1

FROM golang:1.27.5-alpine AS build
ENV GOTOOLCHAIN=local
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
# Only compile inputs are copied. User settings and the live workspace
# are provided separately at runtime.
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY migrations/ ./migrations/
COPY web/embed.go ./web/embed.go
COPY web/dist/ ./web/dist/
ARG VERSION=0.0.0-dev
ARG COMMIT=unknown
RUN version="${VERSION#v}" \
    && commit="$(printf '%s' "$COMMIT" | cut -c1-12)" \
    && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${version}+${commit}" -o /out/cloud-harness ./cmd/cloud-harness

FROM alpine:3.22
RUN apk add --no-cache \
    ca-certificates git bash coreutils findutils grep sed gawk curl jq make gcc musl-dev \
    python3 py3-pip nodejs npm openssh-client tar gzip unzip xz ripgrep fd sqlite \
    chromium \
    postgresql-client tzdata \
  && adduser -D -u 10001 harness \
  && mkdir -p /data/config /workspace
  && chmod 0700 /data/config \
  && chown -R harness:harness /data /workspace
WORKDIR /workspace
COPY --from=build /out/cloud-harness /usr/local/bin/cloud-harness
USER harness
ENV CLOUD_HARNESS_ADDR=0.0.0.0:19421 \
    CLOUD_HARNESS_DB=/data/harness.db \
    XDG_CONFIG_HOME=/data/config
EXPOSE 19421
ENTRYPOINT ["cloud-harness"]
CMD ["serve", "--addr", "0.0.0.0:19421", "--db", "/data/harness.db", "--workspace", "/workspace"]
