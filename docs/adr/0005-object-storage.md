# ADR-0005 — Object storage: AWS SDK for Go v2 against R2

Status: accepted (merchant Part 1, item 1.7).

## Context

Merchant logos and covers are files in the private Cloudflare R2 bucket the
Express backend already uses. The browser uploads to a signed URL and reads
through a signed URL; the database holds only the key. The Go backend needs the
same three operations (sign an upload, sign a download, delete) and the same key
ownership rule, so Merchant can own the profile.

## Decision

- `internal/platform/objectstore` is the shared capability; modules use its
  `Store` and key helpers, never the SDK.
- The client is **AWS SDK for Go v2** (`aws-sdk-go-v2`, `service/s3`,
  `credentials`), pointed at R2's S3-compatible endpoint with region `auto` and
  path-style addressing. This is the new dependency this ADR records: SigV4
  presigning is security-sensitive and the SDK is the maintained, S3-compatible
  implementation; writing our own signer was rejected.
- Request checksum calculation is `WhenRequired`: the SDK's default would sign
  checksum parameters into a presigned PUT that the browser does not send.
  `TestPresignedUploadSignsTheContentTypeAndNothingExtra` holds this.
- Configuration is the Express variables (`R2_ENDPOINT`, `R2_ACCESS_KEY_ID`,
  `R2_SECRET_ACCESS_KEY`, `R2_BUCKET_NAME`, `R2_UPLOAD_EXPIRY_SECONDS`,
  `R2_VIEW_EXPIRY_SECONDS`): all or none. Without them the routes that need
  storage answer 503 `STORAGE_NOT_CONFIGURED`; nothing else changes.
- Key rules are the Express rules, unchanged:
  `profile-media/<logo|cover>/<merchantId>/<uuid>[.ext]`, and a submitted key
  must match that prefix exactly with one segment after the merchant id and no
  `..` or `//` (`OwnedProfileMediaKey`).
- The bucket stays private. Replacing an image deletes the old object
  best-effort after the save commits; a failed delete never fails a save that
  the merchant was told succeeded.

## Consequences

- Go's `go.mod` gains the AWS SDK modules (and their `smithy-go` base).
- Documents (Compliance, Part 3) keep using Express's `R2Service` until they
  move; both use the same bucket and key families, which do not overlap.
