-- PostGIS lives in schema "extensions", created outside Atlas (Go ADR-0004 §2).
CREATE SCHEMA IF NOT EXISTS extensions;
CREATE EXTENSION IF NOT EXISTS postgis SCHEMA extensions;
