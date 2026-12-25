#!/bin/sh
# Writes config.json from WEIR_SERVER, LOOK_DOMAIN and CONSOLES before nginx starts.
set -eu
printf '{"server":"%s","look_domain":"%s","consoles":%s}\n' "${WEIR_SERVER:-}" "${LOOK_DOMAIN:-}" "${CONSOLES:-null}" > /usr/share/nginx/html/config.json
