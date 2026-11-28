# Brief: isolating lanes on one browser without losing the logins

Read-only research child. Do not edit the dia-mcp repo, do not run the bridge, do not touch any browser.

## The problem
Two lanes must use the owner's real logged-in browser at the same time: one on ChatGPT, one on WhatsApp.
Both need to stay logged in. We need to know what can be isolated and what cannot.

## What to find
1. Chrome/Chromium isolation primitives and what each isolates (cookies, storage, cache, extensions,
   logged-in sessions): separate OS user-data-dir profiles, separate browser windows in one profile,
   `chrome.tabs` sharing one profile, Playwright `browserContext` (persistent vs ephemeral),
   `storageState` export/import. Which of these keeps a login and which loses it?
2. Can two tabs in ONE profile be logged into two different accounts of the same site? (What actually
   separates them: cookies are per-profile, so answer concretely.)
3. WhatsApp Web: how many linked devices does one phone allow, what is the current limit, and what happens
   when you exceed it? Cite WhatsApp's own help page. Can two browsers be linked to the same phone at once?
4. ChatGPT: is there a documented concurrent-session limit or single-session behaviour? If not documented,
   say UNVERIFIED rather than guessing.
5. Playwright persistent context vs launching the user's real Chrome profile: what breaks (the profile lock,
   extensions loading, `--user-data-dir` conflict when Chrome is already running)?
6. Real repositories that run several agents against one logged-in browser and how they avoid kicking each
   other out.

## Output
`/Users/jay/Development/Projects/PersonalProjects/dia-mcp/research/multi-lane-2026-11-28/3-session-isolation.md`
- A table: primitive | isolates | keeps login | cost | source
- Then "the three ways to give two lanes two sites", each with its true cost and the risk to the account.
- Mark UNVERIFIED where it is a guess.

## Stop rule
Turn budget: 12 tool calls. Report DONE with the path, three lines, and the recommendation you would defend.
