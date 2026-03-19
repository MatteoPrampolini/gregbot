# build
FROM golang:1.24-alpine3.24 AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/gregbot .

# run
FROM alpine:3.24
RUN apk add --no-cache ca-certificates
WORKDIR /app

COPY --from=build /out/gregbot /app/gregbot

CMD ["/app/gregbot"]