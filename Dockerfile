# ── Build stage ──
FROM golang:1.27.5-alpine3.24 AS builder
WORKDIR /app

COPY go.mod ./
COPY go.sum ./
RUN go mod download

COPY main.go ./
COPY serve.go ./
COPY scan.go ./
COPY db.go ./
COPY discord.go ./
COPY web/ ./web/

ARG VERSION=dev
RUN CGO_ENABLED=0 go build -ldflags "-X main.version=$VERSION" -o /repo-leak-scanner .

# -- Gitleaks
FROM  golang:1.27.5-alpine3.24 AS gitleaks
WORKDIR /build 
RUN go mod init build
RUN go get \
    github.com/zricethezav/gitleaks/v8@v8.30.1 \
    golang.org/x/crypto@v0.62.0 \
    golang.org/x/text@v0.45.0 \
    github.com/klauspost/compress@v1.21.0

RUN CGO_ENABLED=0 go build -tags gore2regex -o /gitleaks github.com/zricethezav/gitleaks/v8

# ── Run stage ──
FROM alpine:3.24.4
RUN apk upgrade --no-cache && apk add --no-cache git 
COPY --from=gitleaks /gitleaks /usr/bin/gitleaks   
WORKDIR /services

COPY --from=builder /repo-leak-scanner .
ENV PORT=8080
EXPOSE 8080
USER 1000:1000
ENTRYPOINT [ "/services/repo-leak-scanner" ]
CMD ["serve"]