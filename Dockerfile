# syntax=docker/dockerfile:1

FROM golang:1.24-alpine AS builder

WORKDIR /app
ENV CGO_ENABLED=1 GOOS=linux GOARCH=amd64
ARG app_env=prod
ENV APP_ENV=$app_env


COPY go.mod ./
COPY go.sum ./
COPY . ./

RUN go mod download
RUN apk add build-base

RUN go build -ldflags="-s -w -race" -o ./mobility-api ./cmd/main.go

## Deploy
FROM alpine:3.11.3

RUN addgroup -S appgroup && adduser -S appuser -G appgroup
USER appuser
WORKDIR /home/appuser

EXPOSE 60061

COPY --from=builder --chown=user:appuser /app/mobility-api .

CMD ./mobility-api
