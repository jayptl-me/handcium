# Contributing to Handcium

Handcium is one Go binary plus a Dia browser extension. Thank you for helping. This page is everything you need to build it, test it and open a good pull request.

## Build

You need Go 1.26 or newer and [bun](https://bun.sh) (tests for the extension only).

```bash
go build -o handcium ./cmd/handcium
```

Load `extension/` unpacked once in Dia at `chrome://extensions` (Developer mode). See the README for `handcium setup`, `register` and `selftest`.

## Run every test

All three suites are offline. Fakes stand in for the bridge, the extension and the web pages.

```bash
go vet ./...
go test ./...
bun test tests/     # extension logic

# outside-in MCP parity suite (fake extension) runs against the built binary
go build -o bin/handcium ./cmd/handcium
DIAMCP_BRIDGE_CMD="[\"$PWD/bin/handcium\",\"bridge\",\"serve\"]" \
DIAMCP_SERVER_CMD="[\"$PWD/bin/handcium\",\"serve\"]" \
bun test parity/
```

CI runs exactly these on every pull request. A change is ready when all of them pass on your branch.

## Rules that matter

- The bridge token lives in `.bridge-token` and the extension copy. Read it, never print it, never commit it. `.gitignore` already excludes it.
- Never launch or restart the user's browser from the product. Handcium drives the Dia that is already open.
- A bug fix starts with a failing test. A new guard comes with a test that proves it can fail.
- Keep changes small and say what you declined to do.
- Live browser behaviour is proved by driving real tabs sparingly and deleting probe chats afterwards. Say so in the pull request when you did it.
- No emojis in code, docs or commit messages.

## Pull requests

1. Open an issue first for anything larger than a small fix.
2. Branch from the default branch, one topic per branch.
3. Fill in the pull request template: what changed, why, and the exact commands you ran with their results.
4. For changes to the extension or any page the user sees, attach before and after captures.

## Reporting a security problem

Do not open a public issue. See [SECURITY.md](SECURITY.md).
