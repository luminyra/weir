#!/bin/sh
# Writes config.json from WEIR_SERVER before nginx starts.
set -eu
printf '{"server":"%s"}\n' "${WEIR_SERVER:-}" > /usr/share/nginx/html/config.json
