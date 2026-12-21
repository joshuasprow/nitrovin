#!/usr/bin/env bash
# The Worker under wrangler dev, on a container built from this tree: its
# routing, its cache and the cache key's release. Needs Docker, Go and the
# worker's node_modules (npm ci); no Cloudflare account.
#
#   deploy/cloudflare/worker/dev-test.sh
#
# Two images of this tree's nitrovin, differing only in decoder_version
# (one VCS-stamped, one built with -buildvcs=false, "(devel)"), are served
# in turn under one persisted wrangler dev state, each with the Worker's
# RELEASE set as deploy.yml sets it, and ../smoke.sh runs against each with
# the same frozen clock. The second image's first decode is a MISS though
# the URL already sits in the cache, under the first release's key; the
# first image again finds it there (a HIT), so the state did persist. Then
# a rollout not yet done: RELEASE names the first image, the second still
# answers, and a new URL is never stored (BYPASS). Last, a container that
# stops under a request (#465): it is killed while a POST, a cacheable GET
# and a CORS preflight wait on it. The POST and the GET answer 503 with
# Retry-After and the restarting problem, never stored, the POST with
# CORS; the preflight answers 204 with CORS. The stop is logged with its
# exit code, and the next request starts the container again.
set -euo pipefail
# Job control: wrangler dev runs in a process group of its own, so stop()
# ends workerd and its container proxies with it, not npx alone.
set -m

worker=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$worker/../../.." && pwd)
port=${PORT:-8787}
tmp=$(mktemp -d)
cp "$worker/Dockerfile" "$tmp/Dockerfile"
cleanup() {
	[[ -n ${dev:-} ]] && stop
	cp "$tmp/Dockerfile" "$worker/Dockerfile"
	rm -rf "$tmp"
}
trap cleanup EXIT

# image <tag> <go build flags…>: this tree's nitrovin as the release image
# is built (the repository's Dockerfile, one platform), with the Service
# Worker's module embedded (scripts/sw.sh, run once below, as goreleaser's
# before hook does), so /sw.js and /ui/r/<release>/sw.wasm are served.
image() {
	local tag=$1
	shift
	mkdir -p "$tmp/ctx/linux/amd64"
	(cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath "$@" -o "$tmp/ctx/linux/amd64/nitrovin" ./cmd/nitrovin)
	cp "$root/LICENSE" "$root/NOTICE" "$tmp/ctx/"
	docker build -q --platform linux/amd64 -f "$root/Dockerfile" -t "$tag" "$tmp/ctx" >/dev/null
	echo "$tag: $(docker run --rm --platform linux/amd64 "$tag" info | jq -r .decoder_version)"
}

# release <image>: the release it is, as deploy.yml writes RELEASE.
release() {
	docker run --rm --platform linux/amd64 "$1" info | jq -r '[.decoder_version, .data_month, .artifact_hash] | join("/")'
}

# serve <image> <release> <state>: wrangler dev with the worker's Dockerfile
# on <image>, RELEASE <release>, its state (the cache) in $tmp/<state>.
serve() {
	sed "s|^FROM .*|FROM $1|" "$tmp/Dockerfile" >"$worker/Dockerfile"
	(cd "$worker" && exec npx wrangler dev --port "$port" --persist-to "$tmp/$3" --show-interactive-dev-session=false \
		--var "RELEASE:$2") >"$tmp/dev.log" 2>&1 &
	dev=$!
	for _ in $(seq 300); do
		grep -q 'Ready on' "$tmp/dev.log" && return
		kill -0 "$dev" 2>/dev/null || break
		sleep 1
	done
	cat "$tmp/dev.log" >&2
	echo "dev-test: wrangler dev did not start" >&2
	exit 1
}

# stop: wrangler dev's whole process group, then its port, free.
stop() {
	kill -TERM -- "-$dev" 2>/dev/null || true
	wait "$dev" 2>/dev/null || true
	dev=
	for _ in $(seq 30); do
		curl -s -o /dev/null "http://localhost:$port/" || return 0
		sleep 1
	done
	echo "dev-test: localhost:$port still answers after wrangler dev stopped" >&2
	exit 1
}

"$root/scripts/sw.sh"
image nitrovin-dev:vcs
image nitrovin-dev:devel -buildvcs=false
vcs=$(release nitrovin-dev:vcs)
devel=$(release nitrovin-dev:devel)
export NOW FIRST SECOND
NOW=$(date -u +%Y-%m-%dT%H:%M:%SZ)
# image, the RELEASE it is deployed with, the cache, the decode's first and
# second status. The rollout run starts from an empty cache: what the first
# image's runs stored under its release is right to serve, so only an empty
# cache shows the second image's answers are never stored.
runs=(
	"nitrovin-dev:vcs $vcs state MISS HIT"
	"nitrovin-dev:devel $devel state MISS HIT"
	"nitrovin-dev:vcs $vcs state HIT HIT"
	"nitrovin-dev:devel $vcs rollout BYPASS BYPASS"
)
for run in "${runs[@]}"; do
	read -r tag rel state FIRST SECOND <<<"$run"
	echo "--- wrangler dev on $tag, RELEASE $rel, cache $state"
	serve "$tag" "$rel" "$state"
	"$worker/../smoke.sh" "http://localhost:$port" "$tag"
	# The keep-warm cron's handler.
	status=$(curl -sS -o /dev/null -w '%{http_code}' "http://localhost:$port/cdn-cgi/local/scheduled")
	[[ $status == 200 ]] || { echo "FAIL  scheduled: $status" >&2; exit 1; }
	echo "ok    scheduled (keep-warm): 200"
	stop
done

# container: the one container wrangler dev runs for the Worker, its id.
container() {
	local ids
	ids=$(docker ps --format '{{.ID}} {{.Image}}' | awk '$2 ~ /^cloudflare-dev\/nitrovin:/ {print $1}')
	[[ $ids =~ ^[0-9a-f]+$ ]] || { echo "FAIL  want one running container of the Worker, have: ${ids:-none}" >&2; exit 1; }
	echo "$ids"
}

# waiting <id>: whether a request sits unread on the paused container's
# port 8080 (1F90), on a connection established to it: what it sent has
# reached the container. The container's network is its proxy container's,
# whose /proc/net/tcp shows each socket's receive queue.
waiting() {
	local net
	net=$(docker inspect -f '{{.HostConfig.NetworkMode}}' "$1")
	docker exec "${net#container:}" cat /proc/net/tcp /proc/net/tcp6 |
		awk '$2 ~ /:1F90$/ && $4 == "01" { split($5, q, ":"); if (q[2] != "00000000") found = 1 } END { exit !found }'
}

# killed <name> <curl args…>: the request sent while the container is
# paused, the container killed once the request has reached it; its
# headers land in $tmp/<name>.lh (names in lower case) and its body in
# $tmp/<name>.b. Then the next request must start the container again.
killed() {
	local name=$1 id status
	shift
	id=$(container)
	docker pause "$id" >/dev/null
	curl -sS -D "$tmp/$name.h" -o "$tmp/$name.b" "$@" &
	local req=$!
	for _ in $(seq 30); do
		waiting "$id" && break
		sleep 0.5
	done
	waiting "$id" || { echo "FAIL  $name: the request did not reach the container in 15 s" >&2; exit 1; }
	docker kill "$id" >/dev/null
	wait "$req"
	tr -d '\r' <"$tmp/$name.h" | awk 'NR==1 {print; next} {n=index($0, ":"); if (n) print tolower(substr($0, 1, n-1)) substr($0, n)}' >"$tmp/$name.lh"
	for _ in $(seq 30); do
		status=$(curl -sS -o /dev/null -w '%{http_code}' "http://localhost:$port/healthz" || true)
		[[ $status == 200 ]] && return
		sleep 0.5
	done
	echo "FAIL  $name: GET /healthz after the kill: $status, for 15 s" >&2
	exit 1
}

# has <name> <header: value…>: each line is one of the answer's headers.
has() {
	local name=$1 want
	shift
	for want in "$@"; do
		grep -qxF "$want" "$tmp/$name.lh" || { echo "FAIL  $name: no $want" >&2; cat "$tmp/$name.lh" >&2; exit 1; }
	done
}

# restarting <name>: the killed request's answer is the restarting 503.
restarting() {
	head -1 "$tmp/$1.lh" | grep -q ' 503' || { echo "FAIL  $1: $(head -1 "$tmp/$1.lh"); want 503" >&2; exit 1; }
	has "$1" 'content-type: application/problem+json' 'retry-after: 5' 'cache-control: no-store'
	jq -e '.type == "https://github.com/joshuasprow/nitrovin/blob/main/deploy/cloudflare/README.md#restarting" and .status == 503 and .retry_after == 5' \
		"$tmp/$1.b" >/dev/null || { echo "FAIL  $1: body $(cat "$tmp/$1.b")" >&2; exit 1; }
}

echo "--- wrangler dev on nitrovin-dev:vcs, its container killed under requests"
serve nitrovin-dev:vcs "$vcs" restart
status=$(curl -sS -o /dev/null -w '%{http_code}' "http://localhost:$port/healthz")
[[ $status == 200 ]] || { echo "FAIL  GET /healthz: $status" >&2; exit 1; }
killed post -X POST -H 'Origin: https://example.com' -H 'Content-Type: application/json' --data '[{"vin":"1HGCM82633A004352"}]' "http://localhost:$port/v1/decode"
restarting post
has post 'access-control-allow-origin: *' 'access-control-expose-headers: Retry-After'
echo "ok    POST /v1/decode, container killed under it: 503, Retry-After 5, the restarting problem, CORS *; the next request starts it again"
killed get "http://localhost:$port/v1/decode/1HGCM82633A004352?now=$NOW"
restarting get
has get 'cf-cache-status: BYPASS'
echo "ok    GET /v1/decode/…, container killed under it: 503, Retry-After 5, the restarting problem, BYPASS; the next request starts it again"
killed preflight -X OPTIONS -H 'Origin: https://example.com' -H 'Access-Control-Request-Method: POST' "http://localhost:$port/v1/decode"
head -1 "$tmp/preflight.lh" | grep -q ' 204' || { echo "FAIL  preflight: $(head -1 "$tmp/preflight.lh"); want 204" >&2; exit 1; }
has preflight 'access-control-allow-origin: *' 'access-control-allow-methods: GET, POST' \
	'access-control-allow-headers: Accept, Content-Type, Last-Event-ID, Mcp-Protocol-Version, Mcp-Session-Id'
echo "ok    OPTIONS /v1/decode, container killed under it: 204, CORS *, GET and POST; the next request starts it again"
grep -q 'container stopped: exit code 137' "$tmp/dev.log" || { echo "FAIL  no 'container stopped: exit code 137' in the Worker's log" >&2; exit 1; }
echo "ok    the Worker logs the stop: exit code 137"
stop
