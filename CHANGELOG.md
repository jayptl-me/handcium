# Changelog

## Unreleased

Preparing Handcium's first downloadable release.

- Browser-neutral onboarding and accurate maintainer information.
- Source build instructions no longer collide with the Go package directory.
- Installation lookup recognizes unpacked bundles and avoids unrelated Go
  projects.
- Bridge clients reject redirects rather than forwarding a local token.
- External MCP subprocesses inherit platform essentials only; additional
  environment variables must be explicitly configured.
- Cross-platform CI, extension tests, checksummed distribution bundles,
  contribution guidance and issue templates.

Release readiness requires passing CI, an exact-commit review of outstanding
security findings, and clean live browser smoke tests. Existing legacy
`dia` names remain for compatibility. No claim of universal browser support.
