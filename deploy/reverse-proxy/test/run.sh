#!/usr/bin/env bash
# File: deploy/reverse-proxy/test/run.sh
#
# End-to-end test of the example reverse-proxy configs in deploy/reverse-proxy.
# For each proxy it starts the app and the proxy in Docker, signs in through
# the proxy and checks that:
#   - the app resolves the real client IP even when the client sends spoofed
#     X-Forwarded-For, X-Real-IP and CF-Connecting-IP headers;
#   - security headers (CSP, HSTS) arrive exactly once;
#   - a 40 MB upload reaches the app instead of being refused by the proxy;
#   - plain HTTP redirects to HTTPS.
# It repeats the IP checks behind a simulated Cloudflare edge (orange cloud)
# and a simulated cloudflared hop, and directly against the origin to show
# that bypassing Cloudflare doesn't let a client choose its IP.
#
# The test network uses 198.18.0.0/24 (a benchmarking range, not RFC 1918), so
# the client looks like an internet address to the proxies. 198.18.0.48/29
# stands in for Cloudflare's ranges.
#
# Usage: deploy/reverse-proxy/test/run.sh [image] ["proxy ..."]
#   image: default drivestead:test (docker build -t drivestead:test .)
#   proxies: any of caddy nginx npm swag traefik tunnel (default: all)
# Needs: docker, openssl, python3, network access to pull images and to fetch
# SWAG's and NPM's default config files from GitHub.
set -euo pipefail

IMAGE="${1:-drivestead:test}"
# Proxies to test (default all): caddy nginx npm swag traefik tunnel
ONLY="${2:-}"
HERE="$(cd "$(dirname "$0")" && pwd)"
EX="$(cd "$HERE/.." && pwd)"
NET=drivestead-proxy-test
SUBNET=198.18.0.0/24
PROXY_IP=198.18.0.10
APP_IP=198.18.0.20
TUNNEL_IP=198.18.0.30
EDGE_IP=198.18.0.50
FAKE_CF=198.18.0.48/29
CLIENT_IP=198.18.0.102
HOST=drivestead.example.com
ADMIN_USER=admin
ADMIN_PASS=correct-horse-battery-staple-42
SPOOF=6.6.6.6

WORK="$(mktemp -d)"
chmod 777 "$WORK"
FAILS=0
PASSES=0

cleanup() {
  docker rm -f drivestead drivestead-proxy drivestead-edge drivestead-tunnel >/dev/null 2>&1 || true
  docker network rm "$NET" >/dev/null 2>&1 || true
  rm -rf "$WORK"
}
trap cleanup EXIT

pass() { PASSES=$((PASSES + 1)); printf '  \033[32mPASS\033[0m %s\n' "$*"; }
fail() { FAILS=$((FAILS + 1)); printf '  \033[31mFAIL\033[0m %s\n' "$*"; }

# ---------- fixtures ----------
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=$HOST" \
  -addext "subjectAltName=DNS:$HOST" -keyout "$WORK/key.pem" -out "$WORK/cert.pem" 2>/dev/null
chmod 644 "$WORK"/*.pem
dd if=/dev/zero of="$WORK/big.bin" bs=1M count=40 status=none

docker network rm "$NET" >/dev/null 2>&1 || true
docker network create --subnet "$SUBNET" "$NET" >/dev/null

start_app() { # trusted [client-ip-header]
  docker rm -f drivestead >/dev/null 2>&1 || true
  docker run -d --name drivestead --network "$NET" --ip "$APP_IP" \
    -e DRIVESTEAD_BASE_URL="https://$HOST" -e DRIVESTEAD_TRUSTED_PROXIES="$1" \
    -e DRIVESTEAD_CLIENT_IP_HEADER="${2:-X-Forwarded-For}" \
    -e DRIVESTEAD_ADMIN_USERNAME="$ADMIN_USER" -e DRIVESTEAD_ADMIN_PASSWORD="$ADMIN_PASS" \
    -e DRIVESTEAD_LOG_LEVEL=warn --tmpfs /data:uid=65532,gid=65532 "$IMAGE" >/dev/null
  for _ in $(seq 1 50); do
    docker run --rm --network "$NET" curlimages/curl -fs --max-time 5 "http://$APP_IP:8080/readyz" >/dev/null 2>&1 && return 0
    sleep 0.2
  done
  echo "app did not become ready"; docker logs drivestead; exit 1
}

# curl from the client address. $1 = IP to connect to, rest = curl args.
ccurl() {
  local ip=$1; shift
  docker run --rm --network "$NET" --ip "$CLIENT_IP" -v "$WORK:/w" curlimages/curl \
    -sk --max-time 30 --resolve "$HOST:443:$ip" --resolve "$HOST:80:$ip" "$@"
}

login() { # ip
  rm -f "$WORK/jar"
  ccurl "$1" -c /w/jar -o /dev/null -w '%{http_code}' -H "Origin: https://$HOST" \
    -H 'Content-Type: application/json' \
    -d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\"}" "https://$HOST/api/auth/login"
}

json() { python3 -c "import json,sys; d=json.load(sys.stdin); print($1)"; }

# check_ip <label> <connect-ip> <expected client ip>
check_ip() {
  local label=$1 ip=$2 want=$3 st out got src
  st=$(login "$ip")
  if [[ $st != 200 ]]; then fail "$label: login through proxy returned $st"; return; fi
  out=$(ccurl "$ip" -b /w/jar -H "X-Forwarded-For: $SPOOF" -H "X-Real-IP: $SPOOF" \
    -H "CF-Connecting-IP: $SPOOF" "https://$HOST/api/admin/proxy-check")
  got=$(json 'd["client_ip"]' <<<"$out" 2>/dev/null || echo "?")
  src=$(json 'd["client_ip_source"]' <<<"$out" 2>/dev/null || echo "?")
  if [[ $got == "$want" ]]; then pass "$label: client IP $got (from $src), spoofed headers ignored"
  else fail "$label: client IP $got (from $src), want $want; response: $out"; fi
}

check_headers() { # label ip
  local hdrs csp hsts
  hdrs=$(ccurl "$2" -D - -o /dev/null "https://$HOST/")
  csp=$(grep -ci '^content-security-policy:' <<<"$hdrs" || true)
  hsts=$(grep -ci '^strict-transport-security:' <<<"$hdrs" || true)
  if [[ $csp == 1 && $hsts == 1 ]]; then pass "$1: CSP and HSTS sent once"
  else fail "$1: CSP x$csp, HSTS x$hsts"; fi
}

check_upload() { # label ip
  local out code ctype
  out=$(ccurl "$2" -b /w/jar -o /dev/null -w '%{http_code} %{content_type}' -H "Origin: https://$HOST" \
    -H 'Content-Type: application/gzip' --data-binary @/w/big.bin "https://$HOST/api/admin/restore")
  code=${out%% *}; ctype=${out#* }
  if [[ $ctype == application/json* ]]; then pass "$1: 40 MB upload reached the app (app answered $code)"
  else fail "$1: 40 MB upload stopped at the proxy ($out)"; fi
}

check_redirect() { # label ip
  local out
  out=$(ccurl "$2" -o /dev/null -w '%{http_code} %{redirect_url}' "http://$HOST/garage")
  if [[ $out =~ ^30[178]\ https://$HOST/garage ]]; then pass "$1: HTTP redirects to HTTPS"
  else fail "$1: HTTP gave '$out'"; fi
}

run_proxy() { # label, then docker run args for the proxy container
  local label=$1; shift
  docker rm -f drivestead-proxy >/dev/null 2>&1 || true
  docker run -d --name drivestead-proxy --network "$NET" --ip "$PROXY_IP" "$@" >/dev/null
  local deadline=$((SECONDS + 40))
  while ((SECONDS < deadline)); do
    [[ $(ccurl "$PROXY_IP" --max-time 5 -o /dev/null -w '%{http_code}' "https://$HOST/healthz" 2>/dev/null) == 200 ]] && return 0
    sleep 0.3
  done
  fail "$label: proxy did not come up"; docker logs drivestead-proxy 2>&1 | tail -20; return 1
}

# Simulated Cloudflare edge: TLS in front of the origin proxy, appends the
# visitor to X-Forwarded-For and overwrites CF-Connecting-IP, passes other
# headers (including a visitor's X-Real-IP) through, 100 MB body limit.
start_edge() {
  cat >"$WORK/edge.conf" <<EOF
server {
  listen 443 ssl;
  ssl_certificate /w/cert.pem; ssl_certificate_key /w/key.pem;
  client_max_body_size 100m;
  location / {
    proxy_pass https://$PROXY_IP;
    proxy_ssl_server_name on; proxy_ssl_name $HOST;
    proxy_set_header Host $HOST;
    proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
    proxy_set_header CF-Connecting-IP \$remote_addr;
    proxy_set_header X-Forwarded-Proto https;
  }
}
EOF
  docker rm -f drivestead-edge >/dev/null 2>&1 || true
  docker run -d --name drivestead-edge --network "$NET" --ip "$EDGE_IP" -v "$WORK:/w:ro" \
    -v "$WORK/edge.conf:/etc/nginx/conf.d/default.conf:ro" nginx:stable-alpine >/dev/null
  sleep 1
}

# Each proxy: direct test, then behind the simulated Cloudflare edge.
scenario() { # label, start-function
  local label=$1 starter=$2
  echo "== $label"
  start_app "$PROXY_IP"
  if $starter direct; then
    check_ip "$label" "$PROXY_IP" "$CLIENT_IP"
    check_headers "$label" "$PROXY_IP"
    check_upload "$label" "$PROXY_IP"
    check_redirect "$label" "$PROXY_IP"
  fi
  echo "== $label behind Cloudflare (orange cloud, simulated)"
  start_app "$PROXY_IP,$FAKE_CF"
  if $starter cloudflare; then
    start_edge
    check_ip "$label via Cloudflare" "$EDGE_IP" "$CLIENT_IP"
    check_ip "$label bypassing Cloudflare" "$PROXY_IP" "$CLIENT_IP"
  fi
}

# ---------- Caddy ----------
caddy_start() {
  sed -e "s#^drivestead.example.com {#$HOST {\n\ttls /w/cert.pem /w/key.pem#" "$EX/caddy/Caddyfile" >"$WORK/Caddyfile"
  if [[ $1 == cloudflare ]]; then
    python3 - "$WORK/Caddyfile" "$FAKE_CF" <<'PY'
import sys
p, cf = sys.argv[1], sys.argv[2]
s = open(p).read()
s = s.replace("\t# servers {\n\t#\ttrusted_proxies static 192.0.2.0/24 2001:db8::/32\n\t#\ttrusted_proxies_strict\n\t# }",
              "\tservers {\n\t\ttrusted_proxies static " + cf + "\n\t\ttrusted_proxies_strict\n\t}")
assert "trusted_proxies static " + cf in s, "Caddyfile placeholder not found"
open(p, "w").write(s)
PY
  fi
  run_proxy Caddy -v "$WORK:/w:ro" -v "$WORK/Caddyfile:/etc/caddy/Caddyfile:ro" caddy:2-alpine
}

# ---------- nginx ----------
nginx_start() {
  sed -e "s#/etc/letsencrypt/live/drivestead.example.com/fullchain.pem#/w/cert.pem#" \
      -e "s#/etc/letsencrypt/live/drivestead.example.com/privkey.pem#/w/key.pem#" \
      -e "s#http://127.0.0.1:8080#http://drivestead:8080#" -e '/listen \[::\]/d' \
      "$EX/nginx/drivestead.conf" >"$WORK/nginx.conf"
  run_proxy nginx -v "$WORK:/w:ro" -v "$WORK/nginx.conf:/etc/nginx/conf.d/default.conf:ro" nginx:stable-alpine
}

# ---------- Nginx Proxy Manager (emulated) ----------
# NPM generates nginx config from its UI. This reproduces the parts that
# matter, taken from NPM's own files: real-IP handling from nginx.conf
# (X-Real-IP trusted from private ranges and, here, the Cloudflare stand-in,
# since NPM adds Cloudflare's ranges automatically), the proxy timeouts and
# body limit, proxy.conf's headers, and the Advanced tab inside server {}.
NPM_RAW=https://raw.githubusercontent.com/NginxProxyManager/nginx-proxy-manager/develop
npm_start() {
  curl -fsSL "$NPM_RAW/docker/rootfs/etc/nginx/conf.d/include/proxy.conf" -o "$WORK/npm-proxy.conf"
  cp "$EX/nginx-proxy-manager/advanced.conf" "$WORK/npm-advanced.conf"
  # "lan" is the direct test: the client counts as one of the private ranges
  # NPM trusts by default, so the Advanced tab has to stop its X-Real-IP.
  local lan=""
  [[ $1 == direct ]] && lan="set_real_ip_from $CLIENT_IP;"
  if [[ $1 == cloudflare ]]; then
    sed -i -e "s#^set_real_ip_from 127.0.0.1;#set_real_ip_from $FAKE_CF;#" \
      -e 's/^# real_ip_header CF-Connecting-IP;/real_ip_header CF-Connecting-IP;/' "$WORK/npm-advanced.conf"
  fi
  cat >"$WORK/npm-http.conf" <<EOF
proxy_send_timeout 90s; proxy_read_timeout 90s; client_max_body_size 2000m;
proxy_http_version 1.1;
resolver 127.0.0.11 valid=30s;
set_real_ip_from 10.0.0.0/8; set_real_ip_from 172.16.0.0/12; set_real_ip_from 192.168.0.0/16;
set_real_ip_from $FAKE_CF; $lan
real_ip_header X-Real-IP; real_ip_recursive on;
map "\$host|\$http_host" \$forward_host {
  "~*^(?<fwd_name>[^|]+)\\|\\k<fwd_name>(?<fwd_port>:[0-9]+)\$" "\$host\$fwd_port";
  default \$host;
}
map \$http_x_forwarded_proto \$x_forwarded_proto { "http" "http"; "https" "https"; default \$scheme; }
map \$http_x_forwarded_scheme \$x_forwarded_scheme { "http" "http"; "https" "https"; default \$scheme; }
server { listen 80; server_name $HOST; return 301 https://\$host\$request_uri; }
server {
  listen 443 ssl; server_name $HOST;
  ssl_certificate /w/cert.pem; ssl_certificate_key /w/key.pem;
  set \$forward_scheme http; set \$server "drivestead"; set \$port 8080;
  include /w/npm-advanced.conf;
  location / {
    include /w/npm-proxy.conf;
  }
}
EOF
  run_proxy "Nginx Proxy Manager" -v "$WORK:/w:ro" -v "$WORK/npm-http.conf:/etc/nginx/conf.d/default.conf:ro" nginx:stable-alpine
}

# ---------- SWAG (emulated) ----------
# Runs the example site conf in stock nginx with SWAG's current proxy.conf,
# ssl.conf and resolver settings, rather than the full SWAG image (which
# needs a real domain to obtain certificates before nginx starts).
SWAG_RAW=https://raw.githubusercontent.com/linuxserver/docker-swag/master/root/defaults/nginx
BASE_RAW=https://raw.githubusercontent.com/linuxserver/docker-baseimage-alpine-nginx/master/root/defaults/nginx
swag_start() {
  mkdir -p "$WORK/swag/nginx/proxy-confs" "$WORK/swag/keys"
  curl -fsSL "$SWAG_RAW/proxy.conf.sample" -o "$WORK/swag/nginx/proxy.conf"
  curl -fsSL "$BASE_RAW/ssl.conf.sample" -o "$WORK/swag/nginx/ssl.conf"
  echo "resolver 127.0.0.11 valid=30s;" >"$WORK/swag/nginx/resolver.conf"
  cp "$WORK/cert.pem" "$WORK/swag/keys/cert.crt"; cp "$WORK/key.pem" "$WORK/swag/keys/cert.key"
  openssl dhparam -dsaparam -out "$WORK/swag/nginx/dhparams.pem" 2048 2>/dev/null
  sed '/listen \[::\]/d' "$EX/swag/drivestead.subdomain.conf" >"$WORK/swag/nginx/proxy-confs/drivestead.subdomain.conf"
  cat >"$WORK/swag-http.conf" <<'EOF'
map $http_upgrade $connection_upgrade { default upgrade; '' close; }
server { listen 80 default_server; return 301 https://$host$request_uri; }
include /config/nginx/proxy-confs/*.subdomain.conf;
EOF
  chmod -R a+rX "$WORK/swag"
  run_proxy SWAG -v "$WORK/swag:/config:ro" -v "$WORK/swag-http.conf:/etc/nginx/conf.d/default.conf:ro" nginx:stable-alpine
}

# ---------- Traefik ----------
# Uses the flags and labels from traefik/compose.yaml, with Traefik's
# default self-signed certificate instead of Let's Encrypt.
traefik_start() {
  local flags
  flags=$(python3 - "$EX/traefik/compose.yaml" "$1" "$FAKE_CF" <<'PY'
import re, sys
path, mode, cf = sys.argv[1:]
out = []
for line in open(path):
    m = re.match(r"\s+- (--\S+)$", line)
    if m and "certificatesresolvers" not in m.group(1) and "providers.docker.network" not in m.group(1):
        out.append(m.group(1))
    m = re.match(r"\s+# - (--entrypoints\.websecure\.forwardedHeaders\.trustedIPs)=", line)
    if m and mode == "cloudflare":
        out.append(m.group(1) + "=" + cf)
out.append("--providers.docker.network=drivestead-proxy-test")
print("\n".join(out))
PY
)
  # Re-create the app with the example's labels (minus the cert resolver).
  local trusted=$PROXY_IP
  [[ $1 == cloudflare ]] && trusted="$PROXY_IP,$FAKE_CF"
  docker rm -f drivestead >/dev/null 2>&1
  local labels=()
  while IFS= read -r l; do labels+=(--label "$l"); done < <(
    sed -n 's/^      - \(traefik\.[^#]*\)$/\1/p' "$EX/traefik/compose.yaml" | grep -v certresolver | sed 's/[[:space:]]*$//')
  docker run -d --name drivestead --network "$NET" --ip "$APP_IP" "${labels[@]}" \
    --label "traefik.http.routers.drivestead.tls=true" \
    -e DRIVESTEAD_BASE_URL="https://$HOST" -e DRIVESTEAD_TRUSTED_PROXIES="$trusted" \
    -e DRIVESTEAD_ADMIN_USERNAME="$ADMIN_USER" -e DRIVESTEAD_ADMIN_PASSWORD="$ADMIN_PASS" \
    -e DRIVESTEAD_LOG_LEVEL=warn --tmpfs /data:uid=65532,gid=65532 "$IMAGE" >/dev/null
  sleep 2
  # shellcheck disable=SC2046
  run_proxy Traefik -v /var/run/docker.sock:/var/run/docker.sock:ro traefik:v3 $(echo "$flags")
}

wanted() { [[ -z $ONLY || " $ONLY " == *" $1 "* ]]; }
if wanted caddy; then scenario "Caddy" caddy_start; fi
if wanted nginx; then scenario "nginx" nginx_start; fi
if wanted npm; then scenario "Nginx Proxy Manager" npm_start; fi
if wanted swag; then scenario "SWAG" swag_start; fi
if wanted traefik; then scenario "Traefik" traefik_start; fi

# ---------- Cloudflare Tunnel (simulated cloudflared hop) ----------
# cloudflared appends the visitor to X-Forwarded-For and sets
# CF-Connecting-IP (see cloudflare/cloudflared#1426). The app trusts only
# the cloudflared address.
if wanted tunnel; then
echo "== Cloudflare Tunnel (simulated cloudflared -> app)"
cat >"$WORK/tunnel.conf" <<EOF
server {
  listen 443 ssl;
  ssl_certificate /w/cert.pem; ssl_certificate_key /w/key.pem;
  location / {
    proxy_pass http://$APP_IP:8080;
    proxy_set_header Host $HOST;
    proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
    proxy_set_header CF-Connecting-IP \$remote_addr;
    proxy_set_header X-Forwarded-Proto https;
  }
}
EOF
for mode in X-Forwarded-For CF-Connecting-IP; do
  start_app "$TUNNEL_IP" "$mode"
  docker rm -f drivestead-tunnel >/dev/null 2>&1 || true
  docker run -d --name drivestead-tunnel --network "$NET" --ip "$TUNNEL_IP" -v "$WORK:/w:ro" \
    -v "$WORK/tunnel.conf:/etc/nginx/conf.d/default.conf:ro" nginx:stable-alpine >/dev/null
  sleep 1
  check_ip "Tunnel, DRIVESTEAD_CLIENT_IP_HEADER=$mode" "$TUNNEL_IP" "$CLIENT_IP"
done

# ---------- Cloudflare Tunnel example: config validation ----------
echo "== Cloudflare Tunnel example compose file"
if docker compose -f "$EX/cloudflare-tunnel/compose.yaml" config -q 2>"$WORK/cerr"; then
  pass "cloudflare-tunnel/compose.yaml is valid"
else
  # The secrets file doesn't exist here; anything else is a real error.
  if grep -q "tunnel-token" "$WORK/cerr"; then pass "cloudflare-tunnel/compose.yaml is valid (token file absent)"
  else fail "cloudflare-tunnel/compose.yaml: $(cat "$WORK/cerr")"; fi
fi
fi # tunnel

echo
echo "$PASSES passed, $FAILS failed"
[[ $FAILS == 0 ]]
