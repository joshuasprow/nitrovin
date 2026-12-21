// The Worker in front of https://nitrovin.app: every request goes to one
// warm container running the released image's `nitrovin serve`, and the
// GETs whose answer is a function of the URL and the release are served
// from the Cache API: decodes, /v1/info and the release's assets under
// /ui/r/. A request the container cannot answer, because it stopped under
// the request or is not running, is a 503 that says when to send it again.
// It never reads or logs a VIN.
import { Container, type StopParams } from "@cloudflare/containers";

/** The container: the released image, serving the API, the pages and /mcp. */
export class Nitrovin extends Container<Env> {
	defaultPort = 8080;
	// serve opens its listener only once the data has loaded, so any answer
	// from /healthz means ready. The host part is the Host header sent.
	pingEndpoint = "localhost/healthz";
	// Longer than the keep-warm cron's period, so the container never idles
	// out; every request renews it too.
	sleepAfter = "10m";
	// A decoder never calls out.
	enableInternet = false;
	// The command (serve with --cors) is the Dockerfile's CMD: an
	// entrypoint set here replaces the image's command, not its entrypoint.

	// Every stop is logged with its exit code: a stop for memory is a kill
	// (137) the container cannot log itself.
	override onStop({ exitCode, reason }: StopParams): void {
		console.log(`container stopped: exit code ${exitCode}, reason ${reason}`);
	}
}

// The service is stateless, so one name: one Durable Object, one container.
// The object stays where it is first created, and the container's every
// request goes through it, so its place is chosen: Eastern North America,
// beside the container and the callers (#126). A hint counts only when the
// object is created, so a new place needs a new name. The object before this
// one, "nitrovin", ran in Amsterdam; nothing calls it now, and its container
// sleeps after sleepAfter.
const INSTANCE = "nitrovin-enam";
const LOCATION: DurableObjectLocationHint = "enam";

// How long a cacheable answer is kept, and may be kept by clients, when the
// container says nothing: the key names the release that computed it, so a
// new one never meets it. The release's assets under /ui/r/ say themselves
// (immutable, a year: their URL names the release, ADR 0013).
const CACHE_CONTROL = "public, max-age=86400";

// The header `nitrovin serve` names the release answering in, on every
// response: decoder_version/data_month/artifact_hash, as RELEASE names one
// (pkg/ui's ReleaseHeader).
const RELEASE_HEADER = "Nitrovin-Release";

// How long a client waits before sending again a request the container
// could not answer: the container starts again on the next request, and
// serve answers about a second after it starts.
const RETRY_AFTER = 5;

// The type of the problem a request the container could not answer gets
// (../README.md, "A container that stops").
const RESTARTING = "https://github.com/joshuasprow/nitrovin/blob/main/deploy/cloudflare/README.md#restarting";

// The CORS the container's command turns on (Dockerfile: serve --cors '*',
// docs/api/README.md's "CORS"), which an answer the Worker gives in the
// container's place carries too: the origin, and the request headers a
// preflight allows.
const CORS_ORIGIN = "*";
const CORS_ALLOW_HEADERS = "Accept, Content-Type, Last-Event-ID, Mcp-Protocol-Version, Mcp-Session-Id";

export default {
	async fetch(request, env): Promise<Response> {
		const url = new URL(request.url);
		const container = nitrovin(env);
		if (request.method !== "GET" || !cacheable(url)) {
			const response = await send(container, request, url);
			if (request.method !== "GET" && request.method !== "HEAD") {
				return response;
			}
			// The pages answer a fragment or a whole page
			// as HX-Request asks: never stored. /sw.js keeps its own no-cache,
			// so the browser asks for it on each update check (ADR 0013).
			return withHeaders(response, { "Cache-Control": cacheControl(response, "no-store") });
		}

		// A hit never reaches the container: the key's release is the one
		// this deploy pinned (RELEASE), not one read from it.
		const key = env.RELEASE ? cacheKey(url, env.RELEASE) : undefined;
		if (key) {
			const hit = await caches.default.match(key);
			if (hit) {
				return withHeaders(hit, { "Cf-Cache-Status": "HIT" });
			}
		}
		const response = await send(container, request, url);
		// Store a 200 only when the answer names the release the key names:
		// during a rollout, or with more than one container, the answer can
		// be another release's. An answer naming none (a release before
		// #370) is never stored.
		if (response.status !== 200 || !key || response.headers.get(RELEASE_HEADER) !== env.RELEASE) {
			return withHeaders(response, { "Cache-Control": cacheControl(response, "no-store"), "Cf-Cache-Status": "BYPASS" });
		}
		const out = withHeaders(response, { "Cache-Control": cacheControl(response, CACHE_CONTROL), "Cf-Cache-Status": "MISS" });
		await caches.default.put(key, out.clone());
		return out;
	},

	// Keep warm: starts the container if it stopped, renews its sleepAfter.
	async scheduled(_controller, env): Promise<void> {
		const response = await nitrovin(env).fetch("http://localhost/healthz");
		if (!response.ok) {
			throw new Error(`keep-warm: GET /healthz answered ${response.status}`);
		}
	},
} satisfies ExportedHandler<Env>;

/** The one Durable Object, created in LOCATION if this call creates it. */
function nitrovin(env: Env): DurableObjectStub<Nitrovin> {
	return env.NITROVIN.get(env.NITROVIN.idFromName(INSTANCE), { locationHint: LOCATION });
}

/**
 * The container's answer to request, or restarting() when the container
 * could not answer it. nitrovin serve's handler names its release on every
 * answer (RELEASE_HEADER), so a 429 or 5xx naming none is the platform's: the
 * container stopped under the request ("Container suddenly disconnected"),
 * or could not be started. A call to the Durable Object that throws is
 * the same. Nothing is sent again: a POST may have done its work.
 */
async function send(container: DurableObjectStub<Nitrovin>, request: Request, url: URL): Promise<Response> {
	let response: Response;
	try {
		response = await container.fetch(forward(request, url));
	} catch (error) {
		console.error(`container unavailable: ${error instanceof Error ? error.message : String(error)}`);
		return restarting(request, url);
	}
	if (response.headers.has(RELEASE_HEADER) || (response.status !== 429 && response.status < 500)) {
		return response;
	}
	// Its text is the platform's, but an answer from a release before
	// #370 names no release either, and its text may hold a VIN.
	console.error(`container unavailable: ${response.status}`);
	await response.body?.cancel();
	return restarting(request, url);
}

/**
 * The answer to a request the container could not answer: a 503 whose
 * body is an RFC 9457 problem, never stored. Under /v1/ and on /mcp it
 * carries the container's Access-Control-Allow-Origin, and exposes
 * Retry-After to the page that asked. A preflight (OPTIONS) there is a 204
 * instead, as the container's: with its allowed request headers, and GET
 * and POST, every method of a route there; without Max-Age, so the
 * browser soon asks the container for the route's own. The request the
 * preflight was for then starts the container, or is this 503.
 */
function restarting(request: Request, url: URL): Response {
	const cors = url.pathname === "/mcp" || url.pathname.startsWith("/v1/");
	if (cors && request.method === "OPTIONS") {
		return new Response(null, {
			status: 204,
			headers: {
				"Access-Control-Allow-Origin": CORS_ORIGIN,
				"Access-Control-Allow-Methods": "GET, POST",
				"Access-Control-Allow-Headers": CORS_ALLOW_HEADERS,
				"Cache-Control": "no-store",
			},
		});
	}
	const headers: Record<string, string> = {
		"Content-Type": "application/problem+json",
		"Retry-After": String(RETRY_AFTER),
		"Cache-Control": "no-store",
	};
	if (cors) {
		headers["Access-Control-Allow-Origin"] = CORS_ORIGIN;
		headers["Access-Control-Expose-Headers"] = "Retry-After";
	}
	const problem = {
		type: RESTARTING,
		title: "Server restarting",
		status: 503,
		detail: `The server stopped or was not running, and starts again on its own. Send the request again in ${RETRY_AFTER} s.`,
		retry_after: RETRY_AFTER,
	};
	return new Response(JSON.stringify(problem) + "\n", { status: 503, headers });
}

/**
 * The request as the container gets it: plain HTTP, X-Forwarded-Proto
 * naming the client's scheme (the form shows the URLs the client used), the
 * client's Host, except on /mcp. The MCP SDK refuses a request that reaches
 * a loopback address under another Host (DNS-rebinding protection), and
 * which address the container sees is the platform's choice.
 */
function forward(request: Request, url: URL): Request {
	const host = url.pathname === "/mcp" ? "localhost" : url.host;
	const headers = new Headers(request.headers);
	headers.set("X-Forwarded-Proto", url.protocol.replace(/:$/, ""));
	return new Request(`http://${host}${url.pathname}${url.search}`, {
		method: request.method,
		headers,
		body: request.body,
		redirect: "manual",
	});
}

/**
 * The GETs whose 200 is a function of the URL and the release alone: a
 * decode, /v1/info, and the release's assets (/ui/r/<release>/…: the
 * pages' scripts and stylesheet, the Service Worker's module, the spine
 * bundle, the server's files). The pages (/, /ui/…) are not: each
 * answers a fragment or a whole page as HX-Request asks. Nor is /sw.js,
 * which the browser must be able to ask for anew.
 */
function cacheable(url: URL): boolean {
	const path = url.pathname;
	return path.startsWith("/v1/decode/") || path === "/v1/info" || path.startsWith("/ui/r/");
}

/**
 * The Cache-Control an answer goes out with: the container's when it sets
 * one (immutable on /ui/r/…, no-cache on /sw.js), else fallback.
 */
function cacheControl(response: Response, fallback: string): string {
	return response.headers.get("Cache-Control") ?? fallback;
}

/** The cache key: the release, then the path and query as sent. */
function cacheKey(url: URL, release: string): string {
	return `${url.origin}/.cache/${encodeURIComponent(release)}${url.pathname}${url.search}`;
}

/**
 * The response with headers set over its own, every one of which passes
 * through: Nitrovin-Release among them, which the browser's Service Worker
 * reads to step aside once the container runs another release (ADR 0013).
 */
function withHeaders(response: Response, headers: Record<string, string>): Response {
	const out = new Response(response.body, response);
	for (const [name, value] of Object.entries(headers)) {
		out.headers.set(name, value);
	}
	return out;
}
