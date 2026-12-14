# Build from the Luminyra workspace root, so that weir compiles against the
# local libraries listed in go.work rather than published releases:
#
#	make image
#	docker build -f weir/Dockerfile ..        (from the weir directory)
#
# Dockerfile.dockerignore keeps the rest of the workspace out of the context.
FROM golang:1.27.5-trixie AS build

ARG GOPROXY=https://proxy.golang.org,direct
ENV GOPROXY=${GOPROXY}
ENV CGO_ENABLED=0

WORKDIR /src
COPY . .
WORKDIR /src/weir
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -o /out/weir ./cmd/weir

FROM gcr.io/distroless/static-debian13:nonroot

COPY --from=build /out/weir /weir
USER 65532:65532
EXPOSE 8080/tcp 9902/tcp
ENTRYPOINT ["/weir"]
CMD ["serve", "-config", "/etc/weir/weir.yaml"]
