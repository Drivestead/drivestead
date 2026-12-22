# The drivestead.app website: static files served by Caddy.
FROM caddy:2-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0 AS assets
COPY public/ /srv/
COPY version.sh /version.sh
RUN sh /version.sh /srv

FROM caddy:2-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0
COPY Caddyfile /etc/caddy/Caddyfile
COPY --from=assets /srv/ /srv/
USER 65532:65532
EXPOSE 8080
