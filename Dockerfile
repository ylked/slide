FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go linestyles.csv ./
COPY web ./web
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /slide .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /slide /slide
EXPOSE 8090
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s CMD ["/slide", "healthcheck"]
ENTRYPOINT ["/slide"]
