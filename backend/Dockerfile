# Go API and its admin commands, for `docker compose up` (see docker-compose.yml).
# Build context: backend/.

FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/create-admin ./cmd/create-admin \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/import-notion ./cmd/import-notion \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/smsplanet-mock ./cmd/smsplanet-mock

FROM alpine:3.20
# CA certificates for real providers (SendGrid, SMSAPI, Notion) and the zone data
# for Polish dates in logs and e-mails.
RUN apk add --no-cache ca-certificates tzdata \
 && adduser -D -H -u 10001 app \
 && mkdir /data && chown app /data
COPY --from=build /out/ /usr/local/bin/
USER app
WORKDIR /data
# The key that encrypts API keys saved in the panel (ADR-0018) lives on the
# apidata volume, so it survives rebuilds of this image.
ENV SETTINGS_KEY_FILE=/data/settings.key
EXPOSE 8080
CMD ["api"]
