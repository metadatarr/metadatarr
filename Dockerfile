# syntax=docker/dockerfile:1

# ---- Frontend (built once, on the build host's native platform) ----
FROM --platform=$BUILDPLATFORM node:26-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# ---- Backend (cross-compiled: no QEMU needed) ----
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
RUN apk add --no-cache ca-certificates
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
COPY --from=web /src/web/build ./web/build
ARG TARGETOS TARGETARCH TARGETVARIANT
ARG VERSION=dev COMMIT=none DATE=unknown
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} \
    go build -trimpath -tags timetzdata \
      -ldflags "-s -w \
        -X github.com/metadatarr/metadatarr/internal/version.Version=${VERSION} \
        -X github.com/metadatarr/metadatarr/internal/version.Commit=${COMMIT} \
        -X github.com/metadatarr/metadatarr/internal/version.Date=${DATE}" \
      -o /out/metadatarr ./cmd/metadatarr \
 && mkdir -p /out/config

# ---- Runtime: empty image + binary + CA certificates ----
FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build --chown=65532:65532 /out/config /config
COPY --from=build /out/metadatarr /metadatarr
USER 65532:65532
ENV METADATARR_ADDR=:8787 \
    METADATARR_CONFIG_DIR=/config
VOLUME ["/config"]
EXPOSE 8787
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s CMD ["/metadatarr", "healthcheck"]
ENTRYPOINT ["/metadatarr"]
