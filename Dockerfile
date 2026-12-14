# The site (page + rooms + signaling) and, with TURN_PUBLIC_IP set, the TURN
# relay. See compose.yaml.
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /screenshare .

FROM alpine:3
RUN adduser -D -H app
USER app
COPY --from=build /screenshare /screenshare
# ADDR is ":<port>"; the health check reuses it.
ENV ADDR=:8080
EXPOSE 8080 3478/udp 3478/tcp
HEALTHCHECK CMD wget -qO- "http://127.0.0.1${ADDR}/healthz" || exit 1
ENTRYPOINT ["/screenshare", "-server"]
