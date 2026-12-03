FROM golang:1.24-bookworm AS go-build
WORKDIR /src/orbit-runtime
COPY orbit-runtime/go.mod orbit-runtime/go.sum ./
RUN go mod download
COPY orbit-runtime/ ./
RUN CGO_ENABLED=0 go build -o /out/orbit-runtime-worker ./cmd/orbit-runtime-worker

FROM node:24-bookworm-slim AS dsh
WORKDIR /dsh
COPY orbit-dsh-runtime/package*.json ./
RUN npm ci --omit=dev
COPY orbit-dsh-runtime/runtime.cordis.yml ./
COPY orbit-dsh-runtime/plugins ./plugins

FROM node:24-bookworm-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates git wget \
    && rm -rf /var/lib/apt/lists/* \
    && npm install --global @openai/codex@0.123.0
COPY --from=go-build /out/orbit-runtime-worker /usr/local/bin/orbit-runtime-worker
COPY --from=dsh /dsh /opt/orbit-dsh
WORKDIR /var/lib/orbit
EXPOSE 8090
ENTRYPOINT ["/usr/local/bin/orbit-runtime-worker"]
