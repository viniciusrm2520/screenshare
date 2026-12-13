# The site: page + rooms + signaling. Media never passes through it.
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
EXPOSE 8080
HEALTHCHECK CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/screenshare", "-server", "-addr", ":8080"]
