-- name: PayoutProofsOfTypes :many
-- TEMPORARY with the readiness copy: Express writes the proofs. Compliance asks
-- before it changes what a document type is for.
SELECT "documentTypeId", count(*)::int AS "proofs" FROM "PayoutAccountProof"
WHERE "documentTypeId" = ANY(@document_type_ids::text[])
GROUP BY "documentTypeId";
