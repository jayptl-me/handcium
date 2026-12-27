# Contributing

Bug reports, fixes and reports from browsers we can't test automatically are welcome. For
anything larger than a small fix, open an issue first so we can agree on the approach.

## Build

You need Go 1.27.5 or newer. The extension tests also need [Bun](https://bun.sh).

```bash
go build -o bin/handcium ./cmd/handcium
```

## Test

These need no browser and no network:

```bash
go vet ./...
go test ./...
bun test tests/
HANDCIUM_BIN="$PWD/bin/handcium" bun test parity/
```

To test in a real browser, with an empty profile that is deleted afterwards:

```bash
node scripts/browser-check.mjs /path/to/browser
```

It uses Handcium's normal port, so close any browser that is already connected.

## Before you open a pull request

- Branch from `main` and keep to one topic.
- A bug fix comes with a test that failed before the fix. A new safety check comes with a test
  that proves it can refuse.
- Existing commands and settings keep working.
- Handcium never starts or restarts someone's browser.
- Leave out tokens, personal data and private page content, in screenshots too.

Pull requests are squashed when merged, so the title becomes the commit message. Say what
changes for the person using it, for example "Keep element IDs after a page search".

## Release

1. Set the version in `extension/manifest.json` and add it to `CHANGELOG.md`.
2. Tag that commit on `main`, for example `v0.2.0`, and push the tag.
3. GitHub runs every check, builds six downloads with checksums and prepares a draft.
4. Read the draft and publish it.
