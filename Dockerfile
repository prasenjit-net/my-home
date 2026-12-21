# Release image, built by GoReleaser (see dockers_v2 in .goreleaser.yml).
# GoReleaser puts each platform's binary at $TARGETPLATFORM/my-home in the
# build context, so this file does not build from source.

# Distroless has no shell, so make the data directory here. It runs on the
# build machine's platform, so no emulation is needed for arm64.
FROM --platform=$BUILDPLATFORM busybox:1.37 AS data
RUN mkdir /data

FROM gcr.io/distroless/static-debian13:nonroot

ARG TARGETPLATFORM

# Owned by the nonroot user (65532) so a named volume mounted here is writable.
COPY --from=data --chown=65532:65532 /data /data
COPY $TARGETPLATFORM/my-home /usr/bin/my-home

# config.yaml and .env are read from the working directory: mount them into
# /app. Without them my-home runs on its defaults and APP_* variables.
WORKDIR /app
ENV APP_APP_ENV=production \
    APP_TASKS_DATABASE_PATH=/data/my-home.db

VOLUME ["/data"]
EXPOSE 8080

ENTRYPOINT ["/usr/bin/my-home"]
CMD ["serve"]
