FROM node:22-alpine AS web-builder
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
ARG BASE_PATH=/clusternet
ENV BASE_PATH=${BASE_PATH}
RUN npm run build

FROM golang:1.26-alpine AS server-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
ARG DASHBOARD_VERSION
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w -X github.com/chxcode/clusternet-dashboard/internal/config.releaseVersion=${DASHBOARD_VERSION}" -o /out/clusternet-dashboard ./cmd/clusternet-dashboard

# The kubectl command window runs this binary. Update the version together
# with both checksums: https://dl.k8s.io/release/<version>/bin/linux/<arch>/kubectl.sha256
FROM --platform=$BUILDPLATFORM alpine:3.22 AS kubectl
ARG TARGETARCH
ARG KUBECTL_VERSION=v1.37.3
ARG KUBECTL_SHA256_AMD64=9a1b55af2795b25dd288dbef62387db9b5530087ab918d28c6ad067f2e3cb07c
ARG KUBECTL_SHA256_ARM64=da160b41491cc5c5e575d78bb665810fb900f70fad666d834094b24ec56d304f
RUN set -eu; \
    case "$TARGETARCH" in \
      amd64) sum="$KUBECTL_SHA256_AMD64" ;; \
      arm64) sum="$KUBECTL_SHA256_ARM64" ;; \
      *) echo "no kubectl checksum for $TARGETARCH" >&2; exit 1 ;; \
    esac; \
    wget -q -O /kubectl "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/${TARGETARCH}/kubectl"; \
    echo "$sum  /kubectl" | sha256sum -c -; \
    chmod 0755 /kubectl

FROM alpine:3.22
WORKDIR /app
RUN adduser -D -H -u 65532 dashboard
COPY --from=server-builder /out/clusternet-dashboard /app/clusternet-dashboard
COPY --from=kubectl /kubectl /usr/local/bin/kubectl
COPY --from=web-builder /src/web/dist /app/web/dist
ENV PORT=8080
ENV BASE_PATH=/clusternet
ENV STATIC_DIR=/app/web/dist
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/app/clusternet-dashboard"]
