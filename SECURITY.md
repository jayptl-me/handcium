# Security

Handcium is a local developer tool that attaches to an existing browser. It is
not a sandbox for untrusted agents, a remote browser service, or a substitute
for reviewing consequential actions.

- Keep the bridge on loopback. Never publish its port or token.
- Use a dedicated browser profile and test accounts. The extension requests
  debugger, tab and host permissions to perform its work.
- Treat page content, prompts, network responses and third-party MCP tools as
  untrusted. A local agent may have access to your files and logged-in sessions.
- External MCP servers receive a narrow platform environment; configure required
  variables explicitly per server rather than inheriting host secrets.
- Review commands, uploads, writes and external communications before execution.
  Do not grant access to an agent you do not trust.
- Keep token files, configuration secrets, cookies, screenshots and private
  debugging logs out of issues, commits and distributed archives.

Report vulnerabilities privately via GitHub's **Security → Report a vulnerability**
if enabled, or contact the maintainer through a private channel listed on their
[GitHub profile](https://github.com/jayptl-me). Do not post a working exploit or
private session data in a public issue. Include the affected version/commit,
operating system, a minimal reproduction with dummy data, and impact.

Security issues will be investigated; there is no promised response SLA.
