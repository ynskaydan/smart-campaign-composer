#!/usr/bin/env bash
# PostToolUse hook. Runs gofmt and go vet on a changed Go file.
# Skips non-Go files and sqlc generated code.
# Exit 2 sends errors back to Claude.

f=$(jq -r '.tool_input.file_path // .tool_response.filePath // empty')

case "$f" in
  *.go) ;;
  *) exit 0 ;;
esac
[ -f "$f" ] || exit 0
head -n 5 "$f" | grep -q '^// Code generated .* DO NOT EDIT\.$' && exit 0

gofmt -w "$f" || exit 2

dir=$(dirname "$f")
# go vet needs a go.mod. Skip until the module exists.
(cd "$dir" && go env GOMOD | grep -q 'go.mod$') || exit 0

out=$(cd "$dir" && go vet . 2>&1) || { echo "go vet failed in $dir:" >&2; echo "$out" >&2; exit 2; }
exit 0
