FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN go test ./... && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /discover ./cmd/discover

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /discover /discover
ENTRYPOINT ["/discover"]
CMD ["run"]
