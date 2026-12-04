FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /warehouse ./cmd/api

FROM build AS test
CMD ["go", "test", "-count=1", "-v", "-tags=integration", "./tests"]

FROM alpine:3.22 AS runtime
COPY --from=build /warehouse /usr/local/bin/warehouse
USER 65534:65534
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/warehouse"]
