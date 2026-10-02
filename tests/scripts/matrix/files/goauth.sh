#!/bin/sh
# GOAUTH command for gomod.sh: prints the URL prefix it authenticates and the
# header taken from $KURRA_AUTH_HEADER (go help goauth).
printf 'https://localhost:8080\n\n%s\n\n' "$KURRA_AUTH_HEADER"
