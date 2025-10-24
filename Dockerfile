# Stage 1: build
FROM golang:1.22 AS builder

WORKDIR /build

# cache deps
COPY go.mod go.sum ./
RUN go mod download

# build binary
COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o app -ldflags="-w -s" .

# Stage 2: runtime (distroless)
FROM gcr.io/distroless/base-debian12:nonroot

WORKDIR /

# copy artifact and default routes (if present)
COPY --from=builder /build/app /app
COPY --from=builder /build/routes.yaml /routes.yaml

USER nonroot:nonroot

ENV PORT=8080

EXPOSE 8080

ENTRYPOINT ["/app"]

