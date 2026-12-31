# The drivestead.app website: static files served by Caddy.

# Builds the current Caddy with a newer Go and newer libraries than the official
# image has. Drop this stage, and the RUN and COPY lines marked below, once
# caddy:2-alpine is rebuilt with them. Without XCADDY_SETCAP=0 the binary gets a
# file capability, and the container can't start with all capabilities dropped.
FROM caddy:2-builder-alpine@sha256:9b3b78b3c3217d80a9c3b1ed0bef225f88a08b13b6ab49d2acb9c25236ce2d8b AS caddy
RUN XCADDY_SETCAP=0 xcaddy build v2.11.9 --output /usr/bin/caddy \
	--replace golang.org/x/net=golang.org/x/net@v0.64.0 \
	--replace golang.org/x/crypto=golang.org/x/crypto@v0.60.0 \
	--replace github.com/klauspost/compress=github.com/klauspost/compress@v1.20.2

FROM caddy:2-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0 AS assets
COPY public/ /srv/
COPY version.sh /version.sh
RUN sh /version.sh /srv

FROM caddy:2-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0
# Newer Caddy and Alpine packages, see above. If Alpine drops one of these
# versions, the build fails until the number is updated.
RUN apk add --no-cache busybox=1.37.0-r35 busybox-binsh=1.37.0-r35 ssl_client=1.37.0-r35 \
	libcrypto3=3.5.10-r0 libssl3=3.5.10-r0 zlib=1.4-r0
COPY --from=caddy /usr/bin/caddy /usr/bin/caddy
COPY Caddyfile /etc/caddy/Caddyfile
COPY --from=assets /srv/ /srv/
USER 65532:65532
EXPOSE 8080
