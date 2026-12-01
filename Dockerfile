FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/tv_exporter ./cmd/tv_exporter

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/tv_exporter /tv_exporter
USER nonroot:nonroot
EXPOSE 9805
ENTRYPOINT ["/tv_exporter"]
CMD ["--config", "/etc/tv_exporter/config.yaml"]
