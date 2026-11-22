# Contexto de build: raiz do repositório (o módulo usa replace para ../../contracts).
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY contracts/ contracts/
COPY services/api/ services/api/
WORKDIR /src/services/api
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api && \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/useradd ./cmd/useradd

FROM alpine:3.20
RUN apk add --no-cache ca-certificates && adduser -D -u 10001 app
USER app
COPY --from=build /out/api /usr/local/bin/api
COPY --from=build /out/useradd /usr/local/bin/useradd
EXPOSE 8090
ENTRYPOINT ["/usr/local/bin/api"]
