FROM golang:1.22-alpine AS builder
WORKDIR /src
COPY go.mod main.go ./
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /qqbot .

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata
COPY --from=builder /qqbot /usr/local/bin/qqbot
ENTRYPOINT ["/usr/local/bin/qqbot"]
