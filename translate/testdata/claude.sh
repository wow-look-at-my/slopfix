#!/bin/sh
# Stands in for the claude CLI: records its input and prints a prepared answer.
{
	printf 'switch=%s\n' "$SLOPFIX_TRANSLATE"
	printf 'arg=%s\n' "$@"
	cat
} >"$STUB_SEEN"
sleep "${STUB_SLEEP:-0}"
printf '%s' "$STUB_JSON"
exit "${STUB_EXIT:-0}"
