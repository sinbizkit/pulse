# syntax=docker/dockerfile:1

# ---- Build stage: compile the static binary. ----
FROM golang:1.27-alpine AS builder

WORKDIR /src

# Cache dependencies separately from the source.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/pulse .

# ---- Runtime stage: alpine, non-root, CA certs for Telegram API TLS. ----
FROM alpine:3.24

LABEL maintainer="sinbizkit@gmail.com"

# The alpine base image ships the CA bundle; verify and install only if
# the Telegram API TLS handshake would otherwise fail.
RUN [ -f /etc/ssl/certs/ca-certificates.crt ] || apk add --no-cache ca-certificates

RUN addgroup -S pulse && adduser -S -G pulse -H pulse
USER pulse:pulse

COPY --from=builder /out/pulse /usr/local/bin/pulse

ENTRYPOINT ["/usr/local/bin/pulse"]
