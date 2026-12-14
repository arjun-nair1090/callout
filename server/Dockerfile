# syntax=docker/dockerfile:1
FROM golang:1.27.4 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Builds the server only; the seed tool under cmd/ stays out of the image.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/callout ./cmd/callout

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/callout /callout
USER nonroot:nonroot
EXPOSE 8080 50000/udp
ENTRYPOINT ["/callout"]
