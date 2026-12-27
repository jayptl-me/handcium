# Security policy

## Report a problem

Use **Report a vulnerability** on the repository's Security tab. Please don't open a public
issue, and leave out live tokens and private page content.

Only the latest release and `main` receive fixes.

## What is protected

- **The bridge token.** Anyone who has it can use your tabs. It is created on your computer
  and kept in `.bridge-token` and `extension/bridge-token.txt`. `handcium rotate-token --apply`
  replaces both copies.
- **The bridge.** By default it accepts connections from your own computer only, and refuses requests
  without the token.
- **Your tabs.** Each agent can use only the tabs it opened or was given.
- **Sensitive fields.** `fill` and `fill_form` refuse passwords, codes and card details.

Ways around any of these are in scope.

## What is not protected

The extension can reach every site you are signed in to, so an agent you connect acts as you
there. A page could also contain text that tries to trick the agent. Programs already running
under your account are out of scope, because they can read the token themselves.
