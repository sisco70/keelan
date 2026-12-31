FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS builder
ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY ["cmd", "./cmd"]
COPY ["internal", "./internal"]
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/keelan-server ./cmd/keelan-server

FROM scratch
LABEL org.opencontainers.image.source="https://github.com/sisco70/keelan" \
      org.opencontainers.image.description="Fast LAN-only KeePass (.kdbx) multi-user sync server" \
      org.opencontainers.image.licenses="Apache-2.0"
COPY --from=builder /out/keelan-server /keelan-server
VOLUME ["/data"]
EXPOSE 8443
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD ["/keelan-server", "-healthcheck"]
ENTRYPOINT ["/keelan-server"]
