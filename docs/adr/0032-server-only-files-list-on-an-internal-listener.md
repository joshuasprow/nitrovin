---
status: accepted
---

# Server-only files list on an internal listener, never by who asks

`serve --internal-addr <host:port>` (or `NITROVIN_INTERNAL_ADDR`) opens a
second listener beside the public one
([#519](https://github.com/joshuasprow/nitrovin/issues/519)). It answers
`/v1`, `/mcp` and `/healthz` with the same handler, except that `list` has
no server-only rule there (#440, #443): the catalog names server-only
files, and their entries and a server-only catalog's fitment lines page as
any other's. It serves no page, no Service Worker and no file route, and
sends no CORS headers. With no internal address, `serve` is as before.

## Why

A server-only mark keeps licensed data off browsers and guests: the file
route never serves it, the browser never gets it, and `list` neither names
nor pages it. That last rule held for every caller. A deployer's own
server-side callers need the bulk list too: a service behind an access
proxy with a service token, a scheduled job in the same network with no
token at all, and workers at the edge. The only way to serve them was to
unmark the file, which published it to browsers as well.

nitrovin knows nothing about who calls it. The boundary a deployer
already enforces is reachability: which network, and which proxy
application with which policy, reaches which port. A listener puts the
rule there, so nitrovin trusts nothing a request carries.

## The rule

**Per listener, never per request.** The handler is built once per
listener, its unrestricted listing fixed at construction. No header,
parameter or MCP argument asks for it, so a request on the public listener
can never list a server-only file.

**One unrestricted list.** The internal listener's `list` is
`ListAll`, the list the server's own pages already read for the names
their answers carry. `ListAll` now pages a loaded catalog's fitment lines
too, server-only or not, so there is one rule without the server-only
check, not two.

**/v1 and /mcp only.** The internal listener serves no page: a page would
need the file route and the Service Worker, which must never send a
server-only file to a browser, and a second page with other rules would be
a second thing to keep right. `/`, `/sw.js`, `/vocab` and `/ui/…` answer
`#not-found` there.

**The contract does not change.** The paths, parameters, shapes and
statuses are the public listener's; only what `list` includes differs.
`/v1/info`, translate, fit, stocked and acceptance answer the same on both.

## Considered options

- **A verified access-proxy identity** (the proxy's signed assertion,
  checked against its keys, and a list of service client ids). It names a
  caller, but a job inside the network never passes the proxy and has no
  assertion; it adds an outbound key fetch to a server that otherwise
  makes none; and it ties nitrovin to one proxy vendor.
- **A shared bearer token.** Small, but every trusted caller, the
  tokenless job included, must hold and send a second secret, and the same
  URL answering two ways by caller needs `Vary` and private caching.
- **Trust by source address.** A proxy's tunnel arrives from inside the
  network, so every proxied visitor would be trusted too.
- **A second deployment with a process-wide flag.** The same boundary as
  a listener, at twice the memory and a second rollout.
- **An internal listener (chosen).** No identity, no secret, no outbound
  call; the contract per listener stays static and caches by URL as
  before.

## Consequences

- The deployer owns the boundary. Routing a public hostname to the
  internal address, or admitting people through the proxy that fronts it,
  exposes every server-only file in bulk, and nitrovin cannot tell. The
  docs say the internal listener must never be reachable by a browser or a
  guest.
- A trusted caller that relays `list` answers to browsers re-publishes
  them, as under every option.
- stdio, the C library, the CLI and `nitrovin mcp` are unchanged: they
  keep the server-only rule.
- An identity check can still be layered on the internal listener later
  without touching the public contract.
