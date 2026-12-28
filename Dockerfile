FROM golang:1.27.5-bookworm
WORKDIR /app
COPY . .
RUN CGO_ENABLED=0 go build -mod=vendor -o /app/salarysleuth ./cmd/salarysleuth
ENTRYPOINT ["/app/salarysleuth"]
CMD ["-help"]
