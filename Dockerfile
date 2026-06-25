# Build stage
FROM golang:1.24-alpine AS builder

WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /db-branch-proxy .

# Runtime stage — minimal Alpine
FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata mysql-client

COPY --from=builder /db-branch-proxy /usr/local/bin/db-branch-proxy

EXPOSE 5009 9081

ENTRYPOINT ["db-branch-proxy"]
