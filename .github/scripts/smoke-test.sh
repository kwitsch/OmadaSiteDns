#!/usr/bin/env bash
# Runs an image as it is shipped against a fake controller and checks what it answers: smoke-test.sh <image>
set -euo pipefail

image=$1
work=$(mktemp -d)
controller=

cleanup() {
  local rc=$?
  if [ "$rc" -ne 0 ]; then
    docker logs service || true
    cat "$work/controller.log" || true
  fi
  docker rm -f service > /dev/null 2>&1 || true
  if [ -n "$controller" ]; then kill "$controller" || true; fi
  rm -rf "$work"
  exit "$rc"
}
trap cleanup EXIT

fail() {
  echo "::error::$*"
  exit 1
}

# start [docker run options]: starts the service; the API key comes from a Docker secret
start() {
  docker rm -f service > /dev/null 2>&1 || true
  docker run -d --name service --add-host controller:host-gateway \
    -p 127.0.0.1:15353:53/udp -p 127.0.0.1:15353:53/tcp -p 127.0.0.1:14000:4000/tcp \
    -v "$work/apikey:/run/secrets/OSD_SITE_APIKEY:ro" \
    -e OSD_SITE_URL=https://controller:18043 -e OSD_SITE_SITE=Home \
    "$@" "$image" > /dev/null
}

query() {
  dig @127.0.0.1 -p 15353 +tries=1 +time=2 "$@"
}

metrics() {
  curl -fsS --max-time 2 http://127.0.0.1:14000/metrics
}

wait_for_hosts() {
  for _ in $(seq 30); do
    if [ "$(query +short router.home || true)" = 192.0.2.1 ]; then return; fi
    sleep 1
  done
  fail "no hosts"
}

wait_for_health() {
  for _ in $(seq 90); do
    if [ "$(docker inspect --format '{{.State.Health.Status}}' service)" = healthy ]; then return; fi
    sleep 1
  done
  fail "service is not healthy"
}

echo AK-test > "$work/apikey"
chmod 644 "$work/apikey"

go build -o "$work/controller" ./internal/fakeomada/serve
"$work/controller" 0.0.0.0:18043 > "$work/controller.log" 2>&1 &
controller=$!

echo "A self-signed certificate is rejected by default"
start
code=$(timeout 30 docker wait service) || fail "service did not stop"
[ "$code" = 2 ] || fail "exit code $code instead of 2"

echo "Answers over UDP and TCP"
start -e OSD_SITE_SKIPVERIFY=True
wait_for_hosts
for protocol in +notcp +tcp; do
  [ "$(query "$protocol" +noall +answer +nottlid laptop.home | tr -s '\t ' ' ')" = "laptop.home. IN A 192.0.2.10" ] ||
    fail "wrong address ($protocol)"
  [ "$(query "$protocol" +short -x 192.0.2.10)" = laptop.home. ] || fail "wrong name ($protocol)"
done
grep -Eq '^laptop\.home\.\s+300\s' <<< "$(query +noall +answer laptop.home)" || fail "wrong TTL"
grep -q 'status: NOERROR' <<< "$(query laptop.home AAAA)" || fail "AAAA of a known name is not empty"
grep -q 'status: NXDOMAIN' <<< "$(query other.home)" || fail "unknown name exists"
wait_for_health

echo "Metrics only when enabled"
if metrics 2> /dev/null; then fail "metrics are served by default"; fi
start -e OSD_SITE_SKIPVERIFY=True -e OSD_PROMETHEUS_ENABLE=true
wait_for_hosts
query other.home > /dev/null
output=$(metrics) || fail "no metrics"
for series in 'cache_entries{type="A"}' 'cache_entries{type="PTR"}' \
  'queries_total{result="hit"}' 'queries_total{result="miss"}' \
  'queries_last_hour{result="hit"}' 'queries_last_hour{result="miss"}' \
  'queries_last_24_hours{result="hit"}' 'queries_last_24_hours{result="miss"}'; do
  value=$(awk -v series="omadasitedns_$series" '$1 == series { print $2 }' <<< "$output")
  [ "${value:-0}" -gt 0 ] || fail "$series is missing or 0"
done

echo "Stop on SIGTERM"
docker stop -t 10 service > /dev/null
code=$(docker inspect --format '{{.State.ExitCode}}' service)
[ "$code" = 0 ] || fail "exit code $code after SIGTERM"
