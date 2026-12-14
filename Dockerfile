# Stage 1: Build CSS with Tailwind + DaisyUI
FROM node:24-alpine AS tailwind
WORKDIR /src
COPY package.json package-lock.json* ./
RUN npm ci
COPY static/css/input.css ./static/css/input.css
COPY static/js/ ./static/js/
COPY templates/ ./templates/
COPY internal/ ./internal/
RUN npx @tailwindcss/cli -i static/css/input.css -o static/css/styles.css --minify

# Stage 2: Build Go binary
FROM golang:1.27.5-alpine AS builder
ARG TARGETARCH
# Defaults produce a stripped release build; for a coverage-instrumented build
# override with --build-arg GO_LDFLAGS="" --build-arg GO_COVER=-cover
ARG GO_LDFLAGS="-s -w"
ARG GO_COVER=""
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=tailwind /src/static/css/styles.css ./static/css/styles.css
RUN CGO_ENABLED=0 GOARCH=${TARGETARCH} go build -ldflags="${GO_LDFLAGS}" ${GO_COVER} -o /bin/deckel ./cmd/server

# Stage 3: Minimal runtime. Templates, static assets and migrations are
# embedded in the binary, so the image holds nothing but the binary and runs
# as the distroless "nonroot" user (65532) on a read-only filesystem.
# The container healthcheck uses the binary's own "healthcheck" subcommand.
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=builder /bin/deckel /deckel
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/deckel"]
