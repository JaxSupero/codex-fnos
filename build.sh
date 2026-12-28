#!/bin/sh
set -eu
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
GO=${GO:-go}
FNPACK=${FNPACK:-fnpack}
case $GO in */*) GO=$(realpath "$GO");; esac
case $FNPACK in */*) FNPACK=$(realpath "$FNPACK");; esac
mkdir -p "$ROOT/app/bin"
(cd "$ROOT/backend"; CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v1 "$GO" build -mod=vendor -trimpath -ldflags='-s -w' -o "$ROOT/app/bin/codex-console" .)
"$FNPACK" build -d "$ROOT" "$@"
