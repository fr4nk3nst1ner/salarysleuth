# Build both modules together; version matches the locally checked Go toolchain.
FROM golang:1.27.5-bookworm
WORKDIR /build
COPY . .
RUN CGO_ENABLED=0 go build -mod=vendor -o /app/salarysleuth ./cmd/salarysleuth
WORKDIR /build/jobtracker
RUN CGO_ENABLED=0 go build -mod=vendor -o /app/jobtracker .
# findConfigPath checks /app/config.yaml; Compose mounts this same path.
COPY jobtracker/config.yaml /app/config.yaml
COPY jobtracker/docker-entrypoint.sh /app/entrypoint.sh
RUN chmod +x /app/entrypoint.sh && mkdir -p /app/data
WORKDIR /app
ENV DATA_DIR=/app/data SALARYSLEUTH_BIN=/app/salarysleuth WEB_PORT=9090
ENV SCRAPE_PAGES=20 SCRAPE_DESCRIPTION="Offensive Security" TZ=America/Chicago
EXPOSE 9090
VOLUME ["/app/data"]
ENTRYPOINT ["/app/entrypoint.sh"]
CMD ["web"]
