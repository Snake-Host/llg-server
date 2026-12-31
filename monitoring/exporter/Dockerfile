FROM golang:1.27-alpine AS build

WORKDIR /src
COPY go.mod ./
COPY *.go ./
RUN CGO_ENABLED=0 go build -o /exporter .

FROM scratch

COPY --from=build /exporter /exporter
USER 65532:65532
EXPOSE 9101
ENTRYPOINT ["/exporter"]
