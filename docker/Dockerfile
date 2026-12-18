FROM golang:1.26.12-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api

FROM alpine:3.21

RUN adduser -D -H -u 10001 appuser
WORKDIR /app
COPY --from=builder /out/api /app/api

USER appuser
EXPOSE 8080
ENTRYPOINT ["/app/api"]
