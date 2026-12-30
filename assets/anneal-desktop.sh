#!/bin/sh
# Desktop launcher for anneal.
#
# anneald requires a hello token (ANNEAL_AUTH_TOKEN). Interactive shells
# get it from ~/.bashrc, but a display-manager session does not carry it,
# so a desktop launch would fail the handshake. Read the token from the
# user's secrets file (mode 600) when it is not already set, then exec
# the real binary — the one installed next to this wrapper.
if [ -z "$ANNEAL_AUTH_TOKEN" ] && [ -f "$HOME/.anneal/secrets.txt" ]; then
	ANNEAL_AUTH_TOKEN="$(sed -n 's/^ANNEAL_AUTH_TOKEN=//p' "$HOME/.anneal/secrets.txt" | head -1)"
	export ANNEAL_AUTH_TOKEN
fi
exec "$(dirname "$(readlink -f "$0")")/anneal" "$@"