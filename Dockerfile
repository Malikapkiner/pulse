FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/server ./cmd/server \
 && CGO_ENABLED=0 go build -o /out/migrate ./cmd/migrate

FROM alpine:3.25
WORKDIR /app
COPY --from=build /out/server /out/migrate ./
COPY migrations ./migrations
COPY server.docker.yml ./
EXPOSE 8080
CMD ["./server", "-config", "server.docker.yml"]