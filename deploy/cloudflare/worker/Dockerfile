# The released image, by tag and digest. Cloudflare Containers cannot pull
# from ghcr.io, so wrangler deploy builds this and pushes it to Cloudflare's
# registry: the same layers. deploy.yml rewrites the FROM line to the release
# it deploys, after checking the digest is the one release.yml signed.
FROM ghcr.io/joshuasprow/nitrovin:v0.1.5@sha256:ae840befe66aa1501b36d9c611a9ff4d4ee0ecc4284c9aa6d8164e1884deab3c
# The image's command, plus CORS for browsers on any origin, on /v1 and /mcp
# only (docs/api/README.md). The seed (#448) is turned on by its variable,
# not --seed: a release before it ignores the variable, where the flag
# would stop it, so deploying an older tag (a rollback) still starts.
ENV NITROVIN_SEED=true
# The container has 256 MiB (instance_type lite). A soft limit under it makes
# the Go runtime collect harder as the heap grows, instead of the container
# being killed for memory (#463). Measured on this image capped at 256 MiB:
# without it, six concurrent 1,000-VIN decodes killed the container; at
# 180MiB six and eight survive, hitting the cap once where 200MiB hit it
# three to six times. Twelve outgrow any soft limit, so serve also admits
# batches against a budget it derives from this limit (--batch-memory auto,
# #465): half of what 180MiB leaves over the loaded data, about 74 MiB: five
# plain 1,000-VIN decodes at a time, or a full one beside two plain; a batch
# that finds no room within 20 s is refused 503 with Retry-After.
ENV GOMEMLIMIT=180MiB
CMD ["serve", "--addr", ":8080", "--cors", "*"]
