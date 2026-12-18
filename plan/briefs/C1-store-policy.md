# C1 — Will the stores even accept a `debugger` extension?

MODE: research only. Read-only. One output file, nothing else touched.

## Why this decides a plan
Our architecture says "12 Chromium browsers, full drive, via an extension carrying the `debugger` permission".
That sentence is worthless if the stores refuse to publish it, or publish it only for enterprise/sideload. Right
now nobody has checked. This is the difference between a shippable product and a developer-only tool.

## Answer, per store
For each of: **Chrome Web Store**, **Microsoft Edge Add-ons**, **Firefox AMO**, **Opera add-ons**,
**Safari App Store (Safari web extensions)**, and any other Chromium vendor store that actually matters
(Brave, Vivaldi, Yandex, Samsung):

1. Is the `debugger` permission allowed at all? Quote the policy line.
2. Does it require a justification, a review step, a warning to users, or a higher trust tier?
3. Is remote debugging / CDP use named as prohibited anywhere (for example "no remote code", "no automation of
   third-party sites", "no circumventing browser UI")?
4. What does the store do to an extension whose whole purpose is driving pages — any category restriction?
5. What is the review time and the rejection risk, honestly.
6. **Can it be distributed outside the store** on that browser, and what does the user see when they sideload?

## Also answer
- Chrome's MV2→MV3 timeline is already known; what is not: does the `debugger` permission change in MV3, and is
  there any announced restriction on it for 2026-2027?
- What do real products do today: which shipped extensions hold `debugger` in each store, name two examples per
  store with their listing URLs.
- For Safari: can a Safari web extension be distributed outside the App Store at all, and what does "Allow
  unsigned extensions" actually permit for a normal user.

## Output
`/Users/jay/Development/Projects/PersonalProjects/handcium/research/extension/08-store-policy-debugger.md`
One table: store | `debugger` allowed | conditions | sideload possible | risk. Then the detail.

## Rules
- Quote the store's own policy page. A blog is secondary and must be marked.
- UNVERIFIED beats a guess. Do not assume Chrome's policy applies to Edge.
- No code, no plan.

## Stop
Reply with the table and the single biggest rejection risk.
