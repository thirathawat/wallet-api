FROM docker.io/library/golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS build
WORKDIR /src
ENV GOTOOLCHAIN=local CGO_ENABLED=0
COPY go.mod go.sum ./
RUN go mod download
COPY main.go ./
COPY internal/ ./internal/
COPY cmd/healthcheck/ ./cmd/healthcheck/
RUN go build -trimpath -ldflags="-s -w" -o /out/ . ./cmd/healthcheck

FROM scratch AS runtime
ENV APP_ENV=production HTTP_ADDR=:1323
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/wallet-api /wallet-api
USER 65532:65532
EXPOSE 1323
ENTRYPOINT ["/wallet-api"]

FROM runtime AS local
COPY --from=build /out/healthcheck /healthcheck

# Keep the local HTTP probe out of the default production image.
FROM runtime AS production
