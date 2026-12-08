#!/usr/bin/env bash
# Starts a throwaway database from the image and checks that PostGIS is
# installed in schema "extensions" and answers a spatial predicate.
set -euo pipefail

image=$1
name=postgis-check-$$
trap 'docker rm -f "$name" >/dev/null' EXIT

# Trust authentication: no password, no published port, removed on exit.
docker run -d --name "$name" -e POSTGRES_HOST_AUTH_METHOD=trust "$image" >/dev/null

# The server the entrypoint runs the init scripts on does not listen on TCP, so
# a TCP answer means initialisation has finished.
for _ in $(seq 60); do
	if docker exec "$name" pg_isready -q -h 127.0.0.1 -U postgres; then break; fi
	sleep 1
done

got=$(docker exec "$name" psql -h 127.0.0.1 -U postgres -tA -v ON_ERROR_STOP=1 -c "
	SELECT n.nspname || ' ' || extensions.ST_Covers(
	         extensions.ST_MakeEnvelope(0, 0, 1, 1, 4326),
	         extensions.ST_SetSRID(extensions.ST_MakePoint(1, 1), 4326))::text
	FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace
	WHERE e.extname = 'postgis'")
echo "postgis: $got"
[ "$got" = "extensions true" ]
