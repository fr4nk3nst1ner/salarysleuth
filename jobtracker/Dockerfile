# Build both modules together; version matches the locally checked Go toolchain.
FROM golang:1.27.5-bookworm AS build
WORKDIR /build
COPY . .
RUN CGO_ENABLED=0 go build -mod=vendor -trimpath -o /out/salarysleuth ./cmd/salarysleuth
WORKDIR /build/jobtracker
RUN CGO_ENABLED=0 go build -mod=vendor -trimpath -o /out/jobtracker .

# The running image has no compiler, source or package cache for an intruder to use.
FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl nftables tzdata \
    && rm -rf /var/lib/apt/lists/* \
    && find / -xdev -type f -perm /6000 -exec chmod a-s {} +
COPY --from=build /out/ /app/
# findConfigPath checks /app/config.yaml; Compose mounts this same path.
COPY jobtracker/config.yaml /app/config.yaml
COPY jobtracker/docker-entrypoint.sh /app/entrypoint.sh
RUN chmod +x /app/entrypoint.sh && mkdir -p /app/data
WORKDIR /app
ENV DATA_DIR=/app/data SALARYSLEUTH_BIN=/app/salarysleuth WEB_PORT=9090
ENV SCRAPE_PAGES=20 TZ=America/Chicago
EXPOSE 9090
VOLUME ["/app/data"]
ENTRYPOINT ["/app/entrypoint.sh"]
CMD ["web"]
