# syntax=docker/dockerfile:1
# Multi-stage build: compile a static Go binary, ship it on distroless nonroot.

FROM golang:1.27-alpine AS build

WORKDIR /src

# Dependencies first so source edits keep the module cache layer warm.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=dev
ARG COMMIT=none

RUN CGO_ENABLED=0 GOOS=linux go build \
      -trimpath \
      -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
      -o /out/flowguard ./cmd/flowguard

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=build /out/flowguard /usr/local/bin/flowguard

USER 65532:65532
EXPOSE 8080

# The binary itself performs container healthchecks (`flowguard healthcheck`),
# so the runtime image needs no shell or curl.
ENTRYPOINT ["/usr/local/bin/flowguard"]
CMD ["serve"]
