# One Dockerfile for every service image. Build context is the repo root and
# each compose service picks its final stage with `target: <service>`.
#
# All services share the `builder` stage: it compiles all five binaries
# once. When compose builds the five images in parallel, BuildKit runs this
# identical stage a single time and the other builds reuse it.
#
# Modules are fetched by `go build` itself into a BuildKit cache mount that
# all builds share and that survives code and go.mod changes: only the very
# first build on a machine downloads everything; later ones fetch just new
# modules. (A separate `go mod download` step over only the go.mod files
# would download next to nothing — without sources there are no packages to
# resolve — so there is none.)

FROM golang:1.26-alpine AS builder
WORKDIR /src

COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    for svc in order inventory payment assembly iam; do \
        CGO_ENABLED=0 GOOS=linux go build -o /out/$svc ./$svc/cmd || exit 1; \
    done

FROM alpine:3.22 AS runtime
RUN adduser -D -u 10001 appuser
USER appuser

FROM runtime AS order
COPY --from=builder /out/order /usr/local/bin/order
EXPOSE 8080
ENTRYPOINT ["order"]

FROM runtime AS inventory
COPY --from=builder /out/inventory /usr/local/bin/inventory
EXPOSE 50051
ENTRYPOINT ["inventory"]

FROM runtime AS payment
COPY --from=builder /out/payment /usr/local/bin/payment
EXPOSE 50052
ENTRYPOINT ["payment"]

FROM runtime AS iam
COPY --from=builder /out/iam /usr/local/bin/iam
EXPOSE 50053
ENTRYPOINT ["iam"]

FROM runtime AS assembly
COPY --from=builder /out/assembly /usr/local/bin/assembly
ENTRYPOINT ["assembly"]
