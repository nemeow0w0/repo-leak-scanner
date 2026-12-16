# ── Build stage ──
FROM golang:1.27.4-alpine3.23 AS builder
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


# ── Run stage ──
FROM alpine:3.24.4
RUN apk upgrade --no-cache && apk add --no-cache git 
COPY --from=zricethezav/gitleaks:v8.30.1@sha256:c00b6bd0aeb3071cbcb79009cb16a60dd9e0a7c60e2be9ab65d25e6bc8abbb7f /usr/bin/gitleaks /usr/bin/gitleaks   
WORKDIR /services

COPY --from=builder /repo-leak-scanner .
ENV PORT=8080
EXPOSE 8080
USER 1000:1000
ENTRYPOINT [ "/services/repo-leak-scanner" ]
CMD ["serve"]