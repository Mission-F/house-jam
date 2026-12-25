# House Jam - one static Go binary, nothing else in the final image.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH TARGETVARIANT
WORKDIR /src
COPY app .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} \
    go build -trimpath -ldflags "-s -w" -o /out/jam . && mkdir /out/data

FROM scratch
LABEL org.opencontainers.image.title="House Jam" \
      org.opencontainers.image.description="A shared Spotify queue for your Sonos: guests scan a QR code and pick the next song" \
      org.opencontainers.image.source="https://github.com/Mission-F/house-jam" \
      org.opencontainers.image.licenses="PolyForm-Noncommercial-1.0.0"
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/jam /jam
COPY --from=build --chown=65532:65532 /out/data /data
ENV GOMEMLIMIT=20MiB GOGC=40
USER 65532:65532
EXPOSE 8899
VOLUME /data
HEALTHCHECK --interval=60s --timeout=5s --start-period=5s CMD ["/jam", "-health"]
CMD ["/jam"]
