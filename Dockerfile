FROM cgr.dev/chainguard/static@sha256:218b3cb8fca3cd3a092905bf31228eaa4f1f9e5c3034ebfb3939e2661b2fec44
ARG TARGETPLATFORM
LABEL org.opencontainers.image.source https://github.com/kubecloudscaler/kubecloudscaler
ENTRYPOINT ["/kubecloudscaler"]
COPY $TARGETPLATFORM/kubecloudscaler /
