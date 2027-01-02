#!/usr/bin/env bash
# File: e2e/run.sh
#
# Click-through tests against a throwaway Drivestead, all inside containers.
#
#   ./e2e/run.sh              test the image the "drivestead" container is running
#   ./e2e/run.sh IMAGE        test another image
#   ./e2e/run.sh --purge      delete the test-runner image to free disk
#
#   E2E_BROWSER=webkit ./e2e/run.sh IMAGE    the same in WebKit, Safari's engine
#
# Safe next to a live instance:
#   - the throwaway Drivestead keeps /data and /backups in memory (tmpfs), mounts
#     nothing from the host, gets no secrets and no SMTP settings;
#   - it has no network but loopback, which only the test browser shares, so
#     neither can reach the internet or the live site, and no port is opened;
#   - both containers have memory, CPU, process and time limits, lower CPU
#     priority than normal containers, and are the first to go if memory runs
#     out;
#   - it only ever removes containers it created (label drivestead-e2e).
set -u -o pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
RUNNER_IMAGE="drivestead-e2e-runner:1.66.1"
LABEL="drivestead-e2e"
APP="drivestead-e2e-app"
RUNNER="drivestead-e2e-runner"

APP_MEM="${DRIVESTEAD_E2E_APP_MEM:-${VET_E2E_APP_MEM:-320m}}"
RUNNER_MEM="${DRIVESTEAD_E2E_RUNNER_MEM:-${VET_E2E_RUNNER_MEM:-768m}}"
MIN_AVAILABLE_MB="${DRIVESTEAD_E2E_MIN_AVAILABLE_MB:-${VET_E2E_MIN_AVAILABLE_MB:-800}}"
RUN_SECONDS="${DRIVESTEAD_E2E_TIMEOUT:-${VET_E2E_TIMEOUT:-720}}" # per screen size

die() { echo "e2e: $*" >&2; exit 2; }

command -v docker >/dev/null || die "docker is not installed"
docker info >/dev/null 2>&1 || die "cannot talk to Docker"

if [ "${1:-}" = "--purge" ]; then
  docker image rm "$RUNNER_IMAGE" && echo "Removed $RUNNER_IMAGE"
  exit
fi

# One run at a time: the box cannot afford two browsers.
exec 9>"${TMPDIR:-/tmp}/drivestead-e2e-$(id -u).lock"
flock -n 9 || die "another test run is already going"

# --- what to test ------------------------------------------------------------
IMAGE="${1:-${DRIVESTEAD_E2E_IMAGE:-${VET_E2E_IMAGE:-}}}"
if [ -z "$IMAGE" ]; then
  # Read-only look at the live container: only its image ID is used.
  # "vet" is the container name used before the rename.
  IMAGE="$(docker inspect -f '{{.Image}}' drivestead 2>/dev/null)" ||
    IMAGE="$(docker inspect -f '{{.Image}}' vet 2>/dev/null)" || true
fi
[ -n "$IMAGE" ] || die "no running 'drivestead' container; pass the image to test: ./e2e/run.sh IMAGE"
docker image inspect "$IMAGE" >/dev/null 2>&1 || die "image not found locally: $IMAGE"

# --- enough room? ------------------------------------------------------------
available_mb() { awk '/^MemAvailable:/ { print int($2 / 1024) }' /proc/meminfo; }
[ "$(available_mb)" -ge "$MIN_AVAILABLE_MB" ] ||
  die "only $(available_mb) MB of memory is free; need $MIN_AVAILABLE_MB MB so the live site isn't squeezed"
if ! docker image inspect "$RUNNER_IMAGE" >/dev/null 2>&1; then
  root="$(docker info -f '{{.DockerRootDir}}')"
  free_gb="$(df -Pk "$root" 2>/dev/null | awk 'NR == 2 { print int($4 / 1048576) }')"
  [ -z "$free_gb" ] || [ "$free_gb" -ge 6 ] ||
    die "only ${free_gb} GB free for Docker; the first run downloads the browser image and needs about 6 GB"
fi

# --- cleanup, however the script ends ----------------------------------------
SAMPLER=""
FOLLOWER=""
MEMLOG=""
remove_containers() {
  local ids
  ids="$(docker ps -aq --filter "label=$LABEL")"
  # -v drops only the anonymous volumes of these containers.
  # shellcheck disable=SC2086 # one argument per container ID
  [ -z "$ids" ] || docker rm -f -v $ids >/dev/null 2>&1
}
cleanup() {
  [ -z "$SAMPLER" ] || kill "$SAMPLER" 2>/dev/null
  [ -z "$FOLLOWER" ] || kill "$FOLLOWER" 2>/dev/null
  [ -z "$MEMLOG" ] || rm -f "$MEMLOG"
  remove_containers
}
trap cleanup EXIT
trap 'exit 130' INT TERM HUP
remove_containers # leftovers from a run that was killed outright

if [ -z "${DRIVESTEAD_E2E_SKIP_BUILD:-${VET_E2E_SKIP_BUILD:-}}" ]; then
  echo "== Preparing the test runner (the first time downloads about 1 GB)"
  docker build -q -t "$RUNNER_IMAGE" "$HERE" >/dev/null || die "could not build the test runner"
fi

# --- memory readings ---------------------------------------------------------
MEMLOG="$(mktemp)"
available_mb >"$MEMLOG"
START_AVAILABLE="$(cat "$MEMLOG")"
( while sleep 1; do available_mb >>"$MEMLOG"; done ) 9>&- &
SAMPLER=$!

# Peak memory of a running container, in MB, from its cgroup (v2 or v1).
container_peak_mb() {
  local id f
  id="$(docker inspect -f '{{.Id}}' "$1" 2>/dev/null)" || return 0
  for f in \
    "/sys/fs/cgroup/system.slice/docker-$id.scope/memory.peak" \
    "/sys/fs/cgroup/docker/$id/memory.peak" \
    "/sys/fs/cgroup/memory/system.slice/docker-$id.scope/memory.max_usage_in_bytes" \
    "/sys/fs/cgroup/memory/docker/$id/memory.max_usage_in_bytes"; do
    if [ -r "$f" ]; then
      echo $(($(cat "$f") / 1048576))
      return 0
    fi
  done
}

LIMITS=(--cap-drop ALL --security-opt no-new-privileges --cpu-shares 256 --oom-score-adj 500)
RESULTS="$HERE/results"
rm -rf "$RESULTS"
STATUS=0
SUMMARY=()

# WebKit drops Secure cookies on plain http://localhost; Chromium keeps them.
BROWSER_ENV=()
[ "${E2E_BROWSER:-}" != webkit ] || BROWSER_ENV=(-e DRIVESTEAD_COOKIE_SECURE=false)

run_size() {
  local viewport="$1" token="" rc out app_peak runner_peak
  out="$RESULTS/$viewport"
  mkdir -p "$out"
  remove_containers
  echo
  echo "== $viewport: starting a fresh, empty Drivestead"
  # tmpfs sizes are only ceilings (the app wants 500 MB "free" before it will
  # back up); what is really used counts against the container's memory limit.
  docker run -d --name "$APP" --label "$LABEL" \
    --network none \
    --read-only "${LIMITS[@]}" \
    --memory "$APP_MEM" --memory-swap "$APP_MEM" --cpus 0.5 --pids-limit 256 \
    --tmpfs /data:rw,noexec,nosuid,size=1g,uid=65532,gid=65532,mode=0700 \
    --tmpfs /backups:rw,noexec,nosuid,size=1g,uid=65532,gid=65532,mode=0700 \
    --no-healthcheck \
    -e DRIVESTEAD_BASE_URL=http://localhost:8080 \
    -e DRIVESTEAD_BACKUP_DIR=/backups \
    -e GOMEMLIMIT=200MiB \
    "${BROWSER_ENV[@]}" \
    "$IMAGE" >/dev/null || return 1

  for _ in $(seq 1 60); do
    if docker exec "$APP" /vet healthcheck >/dev/null 2>&1; then
      token="$(docker logs "$APP" 2>&1 | sed -n 's/.*"setup_token":"\([^"]*\)".*/\1/p' | head -1)"
      [ -n "$token" ] && break
    fi
    sleep 1
  done
  if [ -z "$token" ]; then
    echo "e2e: the app did not come up:" >&2
    docker logs --tail 30 "$APP" >&2
    return 1
  fi

  # The browser joins the app's network namespace: loopback only.
  # It runs detached so that Ctrl-C (or a dropped SSH session) is handled at
  # once. The timeout inside still applies if this script is killed outright.
  docker run -d --name "$RUNNER" --label "$LABEL" \
    --network "container:$APP" --init "${LIMITS[@]}" \
    --memory "$RUNNER_MEM" --memory-swap "$RUNNER_MEM" --cpus 0.8 --pids-limit 512 \
    -e E2E_VIEWPORT="$viewport" \
    -e E2E_BROWSER="${E2E_BROWSER:-chromium}" \
    -e E2E_SETUP_TOKEN="$token" \
    "$RUNNER_IMAGE" sh -c '
      timeout '"$RUN_SECONDS"' npx --no-install playwright test
      rc=$?
      for f in /sys/fs/cgroup/memory.peak /sys/fs/cgroup/memory/memory.max_usage_in_bytes; do
        if [ -r "$f" ]; then echo "$(($(cat "$f") / 1048576))" >results/peak-mb; break; fi
      done
      exit $rc' >/dev/null || return 1
  timeout $((RUN_SECONDS + 60)) docker logs -f "$RUNNER" 9>&- &
  FOLLOWER=$!
  wait "$FOLLOWER"
  FOLLOWER=""
  if [ "$(docker inspect -f '{{.State.Running}}' "$RUNNER")" = "true" ]; then
    echo "e2e: time limit reached" >&2
    rc=124
  else
    rc="$(docker inspect -f '{{.State.ExitCode}}' "$RUNNER")"
  fi

  app_peak="$(container_peak_mb "$APP")"
  docker cp "$RUNNER:/work/results/." "$out/" >/dev/null 2>&1
  runner_peak="$(cat "$out/peak-mb" 2>/dev/null)"
  rm -f "$out/peak-mb"
  if [ "$(docker inspect -f '{{.State.OOMKilled}}' "$RUNNER" 2>/dev/null)" = "true" ]; then
    echo "e2e: the browser hit its $RUNNER_MEM memory limit" >&2
  fi
  if [ "$(docker inspect -f '{{.State.OOMKilled}}' "$APP" 2>/dev/null)" = "true" ]; then
    echo "e2e: Drivestead hit its $APP_MEM memory limit" >&2
    rc=1
  fi
  [ "$rc" -eq 0 ] || docker logs "$APP" >"$out/app.log" 2>&1
  SUMMARY+=("$viewport: $([ "$rc" -eq 0 ] && echo PASSED || echo "FAILED (exit $rc)"); peak memory: browser ${runner_peak:-?} MB, app ${app_peak:-?} MB")
  return "$rc"
}

for viewport in desktop phone; do
  run_size "$viewport" || STATUS=1
done

LOWEST="$(sort -n "$MEMLOG" | head -1)"
echo
echo "== Result"
printf '%s\n' "${SUMMARY[@]:-nothing ran}"
echo "Machine: ${START_AVAILABLE} MB available before, ${LOWEST} MB at the lowest point ($((START_AVAILABLE - LOWEST)) MB used by the run)"
[ "$STATUS" -eq 0 ] || echo "Screenshots and app logs: $RESULTS"
exit "$STATUS"
