FROM golang:1.27-alpine AS build

WORKDIR /src
RUN apk add --no-cache ca-certificates
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/signalmapd ./cmd/signalmapd

FROM alpine:3.22

RUN apk add --no-cache ca-certificates wget && adduser -D -u 10001 app
WORKDIR /app
COPY --from=build /out/signalmapd /app/signalmapd
COPY migrations /app/migrations
RUN mkdir -p /data && chown -R app:app /app /data
USER app
EXPOSE 8080
ENTRYPOINT ["/app/signalmapd"]
CMD ["serve"]
