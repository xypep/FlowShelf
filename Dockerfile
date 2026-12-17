# FlowShelf – one image: static Go binary + a minimal libvips for thumbnails.
#
#   docker build -t flowshelf .
#   docker run -p 8080:8080 -v flowshelf-data:/data flowshelf

# ---------- Build stage ----------
FROM golang:1.26-alpine AS build
WORKDIR /src

# Dependencies first, so this layer is cached until go.mod/go.sum change.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath \
      -ldflags "-s -w -X github.com/xypep/flowshelf/internal/version.Version=${VERSION}" \
      -o /out/flowshelf ./cmd/flowshelf

# ---------- libvips stage ----------
# libvips is built from source with only the formats FlowShelf needs (JPEG,
# PNG, WebP, GIF, AVIF/HEIC). The distribution package would pull in
# ImageMagick, Poppler, OpenSlide and more: several hundred MB and a much
# larger attack surface for a service that processes uploaded images.
FROM ubuntu:24.04 AS vips
ARG VIPS_VERSION=8.18.3
ARG VIPS_SHA256=f41285b61bfb495605494f074ca341f7791a1d406e2f157dcea606ef1ae1b146
RUN apt-get update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      build-essential meson ninja-build pkg-config xz-utils \
      libglib2.0-dev libexpat1-dev zlib1g-dev libjpeg-turbo8-dev libpng-dev \
      libwebp-dev libheif-dev liblcms2-dev libexif-dev libhwy-dev \
 && rm -rf /var/lib/apt/lists/*
ADD --checksum=sha256:${VIPS_SHA256} \
    https://github.com/libvips/libvips/releases/download/v${VIPS_VERSION}/vips-${VIPS_VERSION}.tar.xz \
    /tmp/vips.tar.xz
RUN mkdir /tmp/vips && tar -xJf /tmp/vips.tar.xz -C /tmp/vips --strip-components=1 \
 && cd /tmp/vips \
 && meson setup build --prefix=/opt/vips --libdir=lib --buildtype=release \
      -Dauto_features=disabled \
      -Djpeg=enabled -Dpng=enabled -Dwebp=enabled -Dheif=enabled \
      -Dlcms=enabled -Dexif=enabled -Dzlib=enabled -Dhighway=enabled \
      -Dnsgif=true -Dppm=false -Danalyze=false -Dradiance=false \
      -Dmodules=disabled -Dintrospection=disabled -Dvapi=false \
      -Ddeprecated=false -Dexamples=false -Dcplusplus=false -Ddocs=false -Dcpp-docs=false \
 && ninja -C build install \
 && strip /opt/vips/bin/* /opt/vips/lib/libvips.so.*.*.*

# ---------- Runtime stage ----------
FROM ubuntu:24.04

# Runtime libraries for the libvips build above.
# libheif-plugin-aomenc/-dav1d: AV1 encoder and decoder, needed for AVIF.
RUN apt-get update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      libglib2.0-0t64 libexpat1 zlib1g libjpeg-turbo8 libpng16-16t64 \
      libwebp7 libwebpmux3 libwebpdemux2 libheif1 libheif-plugin-aomenc libheif-plugin-dav1d \
      liblcms2-2 libexif12 libhwy1t64 ca-certificates tzdata \
 && rm -rf /var/lib/apt/lists/* \
 && groupadd --system --gid 10001 flowshelf \
 && useradd --system --uid 10001 --gid flowshelf --no-create-home --shell /usr/sbin/nologin flowshelf \
 && mkdir -p /data /config \
 && chown flowshelf:flowshelf /data /config

COPY --from=vips /opt/vips/bin/vips /opt/vips/bin/vipsthumbnail /opt/vips/bin/vipsheader /usr/local/bin/
COPY --from=vips /opt/vips/lib/libvips.so* /usr/local/lib/
RUN ldconfig

COPY --from=build /out/flowshelf /usr/local/bin/flowshelf

USER flowshelf
# The server sets a soft memory limit of 80 MB at start (setting memory_limit,
# FLOWSHELF_MEMORY_LIMIT). GOMEMLIMIT is left unset so that setting applies;
# a GOMEMLIMIT given at run time wins over it.
ENV FLOWSHELF_DATA_DIR=/data \
    FLOWSHELF_LISTEN_ADDR=:8080
VOLUME ["/data", "/config"]
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD ["flowshelf", "healthcheck"]

ENTRYPOINT ["flowshelf"]
