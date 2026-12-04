#!/bin/sh
set -eu

for service in identity menu booking order payment kitchen notification loyalty analytics; do
  psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB"     --set=service="$service" --set=password="$POSTGRES_PASSWORD" <<'SQL'
SELECT format('CREATE ROLE %I LOGIN PASSWORD %L', :'service', :'password') \gexec
SELECT format('CREATE DATABASE %I OWNER %I', 'tableorder_' || :'service', :'service') \gexec
SELECT format('REVOKE CONNECT ON DATABASE %I FROM PUBLIC', 'tableorder_' || :'service') \gexec
SQL
done
