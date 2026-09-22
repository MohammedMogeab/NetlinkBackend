# One Dockerfile for every Go service. CMD picks which one.
#
#   docker build --build-arg CMD=netlink-aaa .

ARG GO_VERSION=1.25

FROM golang:${GO_VERSION}-alpine AS build
ARG CMD

WORKDIR /src

# Dependencies first, so a code change does not re-download them.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# CGO off so the binary carries nothing with it. -trimpath keeps build paths
# out of the binary, which also makes the build reproducible.
RUN CGO_ENABLED=0 go build \
      -trimpath \
      -ldflags="-s -w" \
      -o /out/app ./cmd/${CMD}

# Nothing but the binary and CA certificates. No shell, no package manager.
# There is nothing for an attacker to use if they ever get inside.
FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=build /out/app /app

USER nonroot:nonroot
ENTRYPOINT ["/app"]
