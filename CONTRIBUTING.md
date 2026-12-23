# Contributing to Handcium

Start with a reproducible issue or a focused pull request. For larger changes,
discuss the expected behavior first. Use a dedicated test profile, fake server,
or local fixture; do not run tests against another person's live tabs.

## Verification

```sh
go mod verify
go vet ./...
go test ./...
bun test tests/
```

Build the CLI into `bin/`, not the `handcium/` source directory. Add a
regression test when changing behavior. Describe the tested OS, browser and
commit; distinguish fake-bridge tests from live browser checks. Never paste
tokens, real chat histories, or browser session data.

Changes must preserve existing MCP command/config compatibility or document
a migration. Keep unrelated refactors separate and retain third-party notices.
The maintainer reviews changes before merging. No release is promised by a
passing unit test alone.
