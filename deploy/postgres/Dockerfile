# Postgres 17 with PostGIS (Go ADR-0004 §3). Published by
# .github/workflows/postgres-image.yml as a PUBLIC package: nothing secret may
# ever be added here (no ENV, ARG or file holding a credential).
#
# The server and PostGIS packages are pinned TOGETHER. PGDG drops superseded
# versions; a build that fails for that reason moves both pins, the base digest
# and the workflow's TAG in one reviewed change.
FROM postgres:17.12@sha256:97fb53376be3e4fb1a8a61421daa69dcc3bf2fa39bda3259f5245f9a455af1a9

LABEL org.opencontainers.image.source="https://github.com/ianemmanuel/dailybread-backend"

RUN apt-get update \
	&& apt-get install -y --no-install-recommends \
		postgresql-17=17.12-1.pgdg13+1 \
		postgresql-17-postgis-3=3.7.0+dfsg-2.pgdg13+1 \
	&& rm -rf /var/lib/apt/lists/*

# Runs once, when a data directory is first created, against POSTGRES_DB.
COPY init/01-postgis.sql /docker-entrypoint-initdb.d/
