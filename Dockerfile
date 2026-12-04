FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /tableorder ./cmd/tableorder

FROM alpine:3.23
RUN apk add --no-cache ca-certificates && addgroup -S app && adduser -S -G app app
COPY --from=build /tableorder /usr/local/bin/tableorder
USER app
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/tableorder"]
