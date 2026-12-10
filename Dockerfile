FROM golang:1.24-alpine AS builder

WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
COPY web ./web

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/bithop ./cmd/bithop

FROM gcr.io/distroless/static-debian12:nonroot

WORKDIR /app
COPY --from=builder /out/bithop /app/bithop

EXPOSE 8080
ENV PORT=8080
ENV DATA_FILE=/tmp/bithop.json

ENTRYPOINT ["/app/bithop"]
