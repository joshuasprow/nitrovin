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
# three to six times. serve also admits batches against a budget it derives
# from this limit (--batch-memory auto, #465): half of what 180MiB leaves
# over the loaded data, about 75 MiB. A decode batch's answer is streamed,
# so a 1,000-VIN decode weighs 0.4 MiB (0.5 MiB full), about 150 at a
# time. On this 1/16 of a CPU, though, each then takes minutes and the
# pages wait behind them, so decode batches also share --batch-items'
# default, 8,000 VINs in flight: eight 1,000-VIN batches at a time. An
# acceptance of more than a page of rows weighs over 16 MiB. A batch that
# finds no room within 20 s is refused 503 with Retry-After.
ENV GOMEMLIMIT=180MiB
CMD ["serve", "--addr", ":8080", "--cors", "*"]
