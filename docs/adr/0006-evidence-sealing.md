# ADR-0006 — Evidence is sealed: a submitted file is copied to a key nobody can write

Status: accepted (merchant Part 3). Builds on ADR-0005. Cite as "Go ADR-0006";
the product-wide ADR-0006 is about schema ownership.

## Context

Documents and inspection photos are what a decision rests on. In the Express
backend the browser uploaded straight to the key the document row then named.
The signed upload URL stayed valid after the upload, so the bytes under an
approved document could be replaced and nothing would show it. The size and the
type were the client's word, and no hash was kept.

## Decision

1. **Two keys.** The browser is given a URL to one *staging* key only:
   `staging/<owner>/<upload id>`. The owner part comes from the server and the
   upload id is random. The client gets the upload id, never a key. The client
   states the file's size first (at most 10 MB, or no URL), and the URL is signed
   for exactly that length, so storage itself refuses a larger file.
2. **Registering seals the file.** The server rebuilds the staging key from the
   owner and the id, and then:
   - reads the object's ETag and size (at most 10 MB, not empty);
   - reads the bytes on the condition that the ETag is unchanged;
   - takes the type from the bytes, not from the client;
   - computes the SHA-256;
   - copies the object to a new permanent key under `evidence/`, again on the
     condition that the ETag is unchanged.

   No upload URL is ever signed for a key under `evidence/`. What was hashed is
   what was copied is what a reviewer opens. A file swapped in between is
   409 `UPLOAD_CHANGED`.
3. **Then one transaction** writes the row (key, SHA-256, ETag, size, type,
   upload id, submitter), its `AuditLog` row and its outbox message. The upload
   id is unique, so one upload is registered once.
4. **After the commit** the staging object is deleted. If the transaction was
   refused, the permanent copy is deleted instead. If the outcome is unknown
   (the connection broke at the commit), both stay: an orphan file is harmless,
   a record without its file is not.
5. **Evidence outlives its owner.** Foreign keys from evidence to merchants,
   outlets, applications and document types are `ON DELETE RESTRICT`. Only a
   draft application's own files, never reviewed, are deleted.
6. **Opening a file is audited first.** The `AuditLog` row commits before the
   signed URL (5 minutes) is made; if it cannot be written there is no URL.
   Storage keys and ETags never reach a client; the SHA-256 is shown in the ERP
   only, to who may view or review documents.
7. **Files stored before this** are hashed by `cmd/compliancebackfill`. The hash
   is recorded with its own date (`hashedAt`): it says what the file is from
   then on, not what was uploaded. They keep their old keys.

## Rejected

- **Bucket versioning or object lock.** Not the same guarantee: the row would
  have to name a version, and R2's support would become a requirement.
- **The browser sends a hash.** It proves what the browser says, not what is
  stored.
- **Uploading through the API.** It removes the staging key, but every file
  would cross the backend twice, and the presigned flow is the one every client
  uses.

## Consequences

- Registering reads the file into memory once (at most 10 MB).
- **Bucket rule to set at deployment:** expire objects under `staging/` after
  one day. It removes abandoned uploads; correctness does not depend on it.
- Merchant logos and covers (`profile-media/`, ADR-0005) and Finance's payout
  proofs (Express) are not evidence of this kind and are unchanged.
