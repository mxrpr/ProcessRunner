# Builds the Angular UI and the Go server into one image.
# docker build -t process-runner . && docker run -d -p 8080:8080 -v process-runner-data:/data process-runner

FROM node:24-bookworm-slim AS ui
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY frontend/ ./
RUN npx ng build

FROM golang:1.27-alpine AS server
WORKDIR /src/backend
ENV GOTOOLCHAIN=local CGO_ENABLED=0
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN go build -trimpath -ldflags="-s -w" -o /out/process-runner .

FROM alpine:3
# bash and coreutils for run_bash_ps steps; ca-certificates for SMTP/IMAP/AI over TLS.
RUN apk add --no-cache bash coreutils ca-certificates tzdata \
 && adduser -D -H -u 10001 runner \
 && mkdir /data && chown runner /data
COPY --from=server /out/process-runner /app/process-runner
COPY --from=ui /src/frontend/dist/frontend/browser /app/static
ENV ADDR=0.0.0.0:8080 DATA_DIR=/data STATIC_DIR=/app/static
USER runner
VOLUME /data
EXPOSE 8080
# busybox wget of the base image; port 8080 of ADDR (change both together).
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/app/process-runner"]
