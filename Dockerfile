FROM node:24-alpine3.23 AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.26-alpine3.23 AS modules
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

FROM modules AS agent-build
COPY cmd/singprobe-agent/ cmd/singprobe-agent/
COPY internal/ internal/
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags="-s -w" -o /out/singprobe-agent ./cmd/singprobe-agent

FROM modules AS controller-build
RUN apk add --no-cache gcc musl-dev
COPY cmd/singprobe/ cmd/singprobe/
COPY internal/ internal/
COPY ui_*.go ./
COPY --from=web /src/web/dist/ web/dist/
RUN go test -mod=readonly -tags ui -run '^TestEmbeddedUI$' . && \
    CGO_ENABLED=1 go build -mod=readonly -trimpath -tags ui -ldflags="-s -w" -o /out/singprobe ./cmd/singprobe

FROM alpine:3.23 AS runtime
WORKDIR /var/lib/singprobe
RUN addgroup -S -g 10001 singprobe && \
    adduser -S -D -H -u 10001 -G singprobe singprobe && \
    mkdir data keys && chown 10001:10001 data keys && chmod 0700 data keys
USER 10001:10001

FROM runtime AS agent
COPY --from=agent-build /out/singprobe-agent /usr/local/bin/
ENV SP_AGENT_STATE=/var/lib/singprobe/data/singprobe-agent-state.json
ENTRYPOINT ["/usr/local/bin/singprobe-agent"]

FROM runtime AS controller
COPY --from=controller-build /out/singprobe /usr/local/bin/
ENV SP_ADDR=0.0.0.0:9000
EXPOSE 9000
HEALTHCHECK --interval=15s --timeout=5s --start-period=30s --retries=3 \
    CMD ["/usr/local/bin/singprobe", "-check"]
ENTRYPOINT ["/usr/local/bin/singprobe"]
