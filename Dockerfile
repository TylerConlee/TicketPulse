# Build stage. Runs on the build machine's own architecture and cross-compiles
# for the target, which is much faster than emulating arm64. The binary is pure
# Go (CGO disabled; the SQLite driver is pure Go), so cross-compiling is safe.
FROM --platform=$BUILDPLATFORM golang:1.25 AS builder

WORKDIR /app

# Copy dependency files and download dependencies
COPY go.mod go.sum ./
RUN go mod download

# Copy the rest of the source code
COPY . .

ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG VERSION=dev
ARG COMMIT=""
ARG BUILD_DATE=""

ENV CGO_ENABLED=0
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
      -ldflags="-s -w \
        -X github.com/TylerConlee/TicketPulse/buildinfo.Version=${VERSION} \
        -X github.com/TylerConlee/TicketPulse/buildinfo.Commit=${COMMIT} \
        -X github.com/TylerConlee/TicketPulse/buildinfo.Date=${BUILD_DATE}" \
      -o ticketpulse .

# Final Stage
FROM alpine:3.22

ARG VERSION=dev
LABEL org.opencontainers.image.title="TicketPulse" \
      org.opencontainers.image.description="Zendesk and Slack companion for support and customer success teams" \
      org.opencontainers.image.source="https://github.com/TylerConlee/TicketPulse" \
      org.opencontainers.image.documentation="https://tylerconlee.github.io/TicketPulse/" \
      org.opencontainers.image.version="${VERSION}"

RUN apk add --no-cache ca-certificates wget

# Create a non-root user for security
RUN adduser -D appuser
WORKDIR /home/appuser

# Copy the statically built binary from the builder stage
COPY --from=builder /app/ticketpulse .

# Copy templates and static assets required at runtime
COPY --from=builder /app/templates ./templates
COPY --from=builder /app/static ./static

# Create the data directory for the SQLite database volume mount
RUN mkdir /data && chown appuser:appuser /data
VOLUME /data

# Expose the application port
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget --no-verbose --tries=1 --spider http://localhost:8080/healthz || exit 1

# Switch to the non-root user
USER appuser

# Run the application
CMD ["./ticketpulse"]
