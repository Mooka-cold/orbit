FROM golang:1.24-alpine AS go-build
WORKDIR /src/orbit-runtime
COPY orbit-runtime/go.mod orbit-runtime/go.sum ./
RUN go mod download
COPY orbit-runtime/ ./
RUN CGO_ENABLED=0 go build -o /out/orbit-api ./cmd/runtime-server
RUN CGO_ENABLED=0 go build -o /out/orbit-worker ./cmd/orbit-worker
RUN CGO_ENABLED=0 go build -o /out/orbit-runtime-worker ./cmd/orbit-runtime-worker

FROM node:24-alpine AS dsh
WORKDIR /dsh
COPY orbit-dsh-runtime/package*.json ./
RUN npm ci --omit=dev
COPY orbit-dsh-runtime/runtime.cordis.yml ./
COPY orbit-dsh-runtime/plugins ./plugins

FROM alpine:3.22
RUN apk add --no-cache ca-certificates docker-cli nodejs
COPY --from=go-build /out/orbit-api /usr/local/bin/orbit-api
COPY --from=go-build /out/orbit-worker /usr/local/bin/orbit-worker
COPY --from=go-build /out/orbit-runtime-worker /usr/local/bin/orbit-runtime-worker
COPY --from=dsh /dsh /opt/orbit-dsh
WORKDIR /var/lib/orbit
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/orbit-api"]
CMD ["--addr", "0.0.0.0:8080", "--data-dir", "/var/lib/orbit/tasks", "--work-dir", "/var/lib/orbit/task-workspaces", "--enterprise-data-dir", "/var/lib/orbit/enterprise", "--dsh-command", "/opt/orbit-dsh/node_modules/.bin/dsh-jsonrpc-agent", "--dsh-config", "/opt/orbit-dsh/runtime.cordis.yml"]
