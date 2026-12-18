# Security policy

## Reporting a vulnerability

Use GitHub private vulnerability reporting for this repository (Security tab, "Report a vulnerability"). Please do not open a public issue for a security problem. You will get an acknowledgement as soon as the maintainer sees it, and a fix or a written reason if it is not one.

## Supported versions

Only the latest release and the default branch receive fixes.

## What Handcium protects, and what it trusts

Handcium drives a browser that is logged in as you. That makes two things sensitive:

- The bridge token (`.bridge-token` and the extension copy). It guards the local bridge on `127.0.0.1:9777`. Anyone holding it can drive your tabs. `handcium rotate-token` replaces it on both copies.
- The browser session itself. Handcium uses `chrome.debugger`, `tabs` and host permissions on all sites, so any process that can reach the bridge with the token acts as you in those tabs.

The bridge listens on loopback only. Tabs are leased to the session that claimed them, and pages such as WhatsApp Web are refused for debugger attach. Reports that bypass the token, the loopback bind, the tab leases or those guards are in scope. Anything that needs the attacker to already hold the token or run code as your user is out of scope.

## Handling secrets

Never paste the bridge token or page contents containing credentials into an issue. Redact before sharing logs.
