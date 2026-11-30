# syntax=docker/dockerfile:1

# Build the web UI.
FROM node:26.13.1-trixie-slim@sha256:abe7e5a82b61a8ef67b315b85497c9e65173387ccf2f4a029248184b8e020be5 AS web
WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
# Install the pnpm version named in package.json's packageManager field.
RUN npm install --global "pnpm@$(node -p 'require("./package.json").packageManager.split("@")[1]')" \
 && pnpm install --frozen-lockfile
COPY web/ ./
# Vite writes the build to /src/internal/webui/dist.
RUN pnpm build

# Build the Go binary with the web UI embedded.
FROM golang:1.27.4-trixie@sha256:430985542100b871e108ccc00e8dcc5eef08ca14ee5825e98ebf563d8ffec4ee AS go
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY --from=web /src/internal/webui/dist internal/webui/dist
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -tags webui \
      -ldflags "-s -w -X github.com/jlbyh2o/Flowalyzer/internal/version.Version=${VERSION}" \
      -o /out/flowalyzer ./cmd/flowalyzer \
 && mkdir -p /out/data

# Minimal runtime image: no shell or package manager, runs as a non-root user.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
LABEL org.opencontainers.image.title="Flowalyzer" \
      org.opencontainers.image.description="Easy-to-use NetFlow, IPFIX, and sFlow analyzer for business networks" \
      org.opencontainers.image.source="https://github.com/jlbyh2o/Flowalyzer" \
      org.opencontainers.image.licenses="Apache-2.0"
COPY --from=go /out/flowalyzer /flowalyzer
# Downloaded reference data (AS and country databases). Compose mounts a
# volume here; a new volume takes this directory's owner.
COPY --from=go --chown=nonroot:nonroot /out/data /var/lib/flowalyzer
USER nonroot:nonroot
# HTTPS for the web UI and API, plain HTTP that redirects to it, and
# NetFlow/IPFIX. Compose uses host networking, so these are informational.
EXPOSE 8443 8080 2055/udp 4739/udp 6343/udp
ENTRYPOINT ["/flowalyzer"]
CMD ["serve"]
