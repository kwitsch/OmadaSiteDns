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

# start [docker run options]: starts the service; the password comes from a Docker secret
start() {
  docker rm -f service > /dev/null 2>&1 || true
  docker run -d --name service --add-host controller:host-gateway \
    -p 127.0.0.1:15353:53/udp -p 127.0.0.1:15353:53/tcp \
    -v "$work/password:/run/secrets/OSD_SITE_PASSWORD:ro" \
    -e OSD_SITE_URL=https://controller:18043 -e OSD_SITE_SITE=Home -e OSD_SITE_USERNAME=api \
    "$@" "$image" > /dev/null
}

query() {
  dig @127.0.0.1 -p 15353 +tries=1 +time=2 "$@"
}

echo test-password > "$work/password"
chmod 644 "$work/password"

go build -o "$work/controller" ./internal/fakeomada/serve
"$work/controller" 0.0.0.0:18043 > "$work/controller.log" 2>&1 &
controller=$!

echo "A self-signed certificate is rejected by default"
start
code=$(timeout 30 docker wait service) || fail "service did not stop"
[ "$code" = 2 ] || fail "exit code $code instead of 2"

echo "Answers over UDP and TCP"
start -e OSD_SITE_SKIPVERIFY=True
for _ in $(seq 30); do
  if [ "$(query +short router.home || true)" = 192.0.2.1 ]; then break; fi
  sleep 1
done
for protocol in +notcp +tcp; do
  [ "$(query "$protocol" +noall +answer +nottlid laptop.home | tr -s '\t ' ' ')" = "laptop.home. IN A 192.0.2.10" ] ||
    fail "wrong address ($protocol)"
  [ "$(query "$protocol" +short -x 192.0.2.10)" = laptop.home. ] || fail "wrong name ($protocol)"
done
grep -Eq '^laptop\.home\.\s+300\s' <<< "$(query +noall +answer laptop.home)" || fail "wrong TTL"
grep -q 'status: NOERROR' <<< "$(query laptop.home AAAA)" || fail "AAAA of a known name is not empty"
grep -q 'status: NXDOMAIN' <<< "$(query other.home)" || fail "unknown name exists"

echo "Stop on SIGTERM"
docker stop -t 10 service > /dev/null
code=$(docker inspect --format '{{.State.ExitCode}}' service)
[ "$code" = 0 ] || fail "exit code $code after SIGTERM"
