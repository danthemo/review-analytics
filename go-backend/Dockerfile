# syntax=docker/dockerfile:1

# -------------------------------------------------------------
# Stage 1: Build the Go binary using Go 1.26.5
# -------------------------------------------------------------
FROM golang:1.26.5-alpine AS builder

WORKDIR /app

RUN apk add --no-cache ca-certificates git tzdata

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags="-w -s" \
    -o /app/server ./cmd/server/main.go

# -------------------------------------------------------------
# Stage 2: Minimal, secure runtime
# -------------------------------------------------------------
FROM alpine:3.20

WORKDIR /app

RUN addgroup -S appgroup && adduser -S appuser -G appgroup

COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=builder /app/server /app/server

USER appuser

EXPOSE 8000

ENTRYPOINT ["/app/server"]
