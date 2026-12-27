# ADR-0007 — Go publishes menu photos: the public bucket and an image decoder

Status: accepted (menu Part 1). Builds on ADR-0005 and ADR-0006. Cite as "Go ADR-0007".

## Context

Menu & Catalogue is the first Go module whose files customers see. Until now the
Express backend alone wrote the public bucket, and Go's object store was private
by design. The rule both share (`DailyBread/docs/storage.md`): nothing a user
uploaded is served byte for byte.

## Decision

1. **A second, separate client.** `objectstore.Public` writes the public bucket
   with its own credentials (`R2_PUBLIC_*`, the Express backend's names). It has
   `Put`, `Delete` and `URL`, and no signed URL: a browser never writes there.
   `objectstore.Store` stays private. Neither type can be used for the other.
2. **A photo is staged, checked, re-encoded, then public.** The browser puts it
   under a private staging key signed for its exact size (ADR-0006). The server
   takes the type from the bytes, refuses more pixels than the limit before it
   decodes any, turns the photo upright, and writes a new JPEG. That drops the
   location a phone records and whatever is hidden behind the pixels. The
   original goes to the private bucket. Two photos are decoded at a time, which
   bounds memory.
3. **`golang.org/x/image` is a dependency.** The standard library decodes neither
   WebP nor scales an image well. x/image is the Go project's own, pure Go (no
   cgo, unlike libvips) and brings only `x/text`.
4. **Storage is outside the transaction.** A photo is published before the save
   and taken down if the save fails. A crash in between leaves a file nobody
   refers to, never an item with a missing photo.
5. **The two backends share the bucket, not keys.** Go writes `meals/<random>.jpg`,
   the prefix Express used for the same photos, so existing rows stay valid.
   Express keeps its own prefixes for what it still serves.

## Consequences

- Without `R2_PUBLIC_*` the module runs and only adding a photo answers 503
  `STORAGE_NOT_CONFIGURED`; the existing photos then have no address in Go's
  answers.
- The masters are JPEG at one size; the apps derive others with `next/image`.
- Files left behind by a crash are not swept yet.
