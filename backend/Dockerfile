FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
ENV GOTOOLCHAIN=local CGO_ENABLED=0
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download && go mod verify
COPY backend/cmd ./cmd
COPY backend/internal ./internal
COPY backend/migrations ./migrations
RUN mkdir /out && go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/server ./cmd/migrate ./cmd/admin ./cmd/healthcheck

FROM scratch
ARG VCS_REF=working-tree
LABEL org.opencontainers.image.title="Restaurant Management Backend" \
      org.opencontainers.image.revision=$VCS_REF
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/ /app/
WORKDIR /app
USER 65532:65532
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=5 CMD ["/app/healthcheck"]
CMD ["/app/server"]
