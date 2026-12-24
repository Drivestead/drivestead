#!/usr/bin/env bash
# Runs Semgrep's security rules over the repository and fails on any finding.
# CI checks out the rules at a pinned commit (see ci.yml). To run it locally,
# clone https://github.com/semgrep/semgrep-rules into .semgrep-rules first.
set -euo pipefail
cd "$(dirname "$0")/.."

image=semgrep/semgrep:1.190.0@sha256:7addb2e70ff1a67e571b3b5ace219c6148b3cb0ba533008a6e1cf5d6ef164402
rules=.semgrep-rules

args=()
for lang in go javascript typescript html dockerfile bash \
  yaml/github-actions yaml/docker-compose generic/nginx generic/unicode; do
  while read -r dir; do
    args+=(--config "$dir")
  done < <(find "$rules/$lang" -type d -name security -prune | sort)
done
# An empty list would scan nothing and pass.
[ "${#args[@]}" -gt 0 ] || { echo "no rules found in $rules" >&2; exit 1; }

skip() { args+=(--exclude-rule "semgrep-rules.$1"); }

# gosec checks the same things (G124, G705, G110, G710) and is more precise here.
skip go.lang.security.audit.net.cookie-missing-secure
skip go.lang.security.audit.xss.no-direct-write-to-responsewriter
skip go.lang.security.potential-dos-via-decompression-bomb
skip go.lang.security.injection.open-redirect
# Flags canonical links, which load nothing. The website has no outside scripts or styles in its HTML.
skip html.security.audit.missing-integrity
# The nginx and SWAG examples serve one host name, and their upstream variables are constants.
skip generic.nginx.security.request-host-used
skip generic.nginx.security.dynamic-proxy-host
skip generic.nginx.security.dynamic-proxy-scheme
skip generic.nginx.security.missing-internal

# No network: nothing is sent anywhere, and the image and rules are pinned.
docker run --rm --network none -v "$PWD:/src:ro" -w /src \
  -e GIT_CONFIG_COUNT=1 -e GIT_CONFIG_KEY_0=safe.directory -e GIT_CONFIG_VALUE_0=/src \
  "$image" semgrep scan --error --metrics off --disable-version-check \
  --severity ERROR --severity WARNING --exclude "$rules" "${args[@]}" .
