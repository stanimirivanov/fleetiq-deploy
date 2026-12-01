#!/bin/sh
# The released image has no shell. The qualification mounts its pinned launcher.
set -eu

IFS= read -r password < /run/secrets/database_password
case "$password" in *[!0-9a-f]*|'') exit 1 ;; esac
[ "${#password}" -eq 64 ]
export DATABASE_URL="postgres://fleetiq:$password@postgres:5432/fleetiq"
unset password

if [ "$1" = serve ]; then
  IFS= read -r secret < /run/secrets/oidc_client_secret
  case "$secret" in *[!0-9a-f]*|'') exit 1 ;; esac
  [ "${#secret}" -eq 64 ]
  export FLEETIQ_OIDC_CLIENT_SECRET="$secret"
  unset secret
fi
exec /usr/local/bin/fleetiq-server "$@"
