# C3 — macOS compute we could actually use, with prices

MODE: research only. Read-only. One output file, nothing else touched.

## Why this is a question and not a chore
The native path uses macOS-only frameworks, and this fleet has **no macOS compute box**: mini-arm is Linux
aarch64 (`sw_vers: command not found`), compute-mini is Linux x86_64, the five Devin VMs are Linux, and instabox
is locked until `2026-12-18T02:53:51Z`. The only macOS machine is Jay's own Mac, which agents do not compute on.

So "how do we measure on macOS" is currently a plea, not a plan. Turn it into priced options.

## Answer
### 1. Rented macOS, priced honestly
For each: monthly or hourly price, **minimum rental period**, whether it is a full GUI Mac (needed — synthetic
events need a logged-in window server), and whether CI tools can drive it. Cover at least:
- AWS EC2 Mac instances (mac2/mac1, Dedicated Host rules, the 24-hour minimum allocation)
- MacStadium, and one other managed Mac provider
- Scaleway Apple silicon, and one European option if cheaper
- GitHub-hosted macOS runners (do they allow GUI automation? screen capture? synthetic events?)
- Any free tier anywhere, named plainly or declared absent

Give a **cheapest-workable** column and a **gut-check** column: what one hour of grade work costs on each.

### 2. Can we avoid renting at all?
Answer these specifically:
- Can a macOS CI runner (GitHub Actions) run `CGEvent` synthetic input and ScreenCaptureKit capture? Or is it
  headless with no window server, which would make the whole class unmeasurable there?
- Can a macOS VM legally and practically run on Apple silicon hardware Jay already owns? (Apple's licensing rule
  for virtualising macOS, quoted.)
- Is there any existing machine on this network already running macOS that the earlier inventory missed?

### 3. What minimum spec works
For the native path's measurement only (4 fps capture at 1280 px, synthetic input, one browser): the smallest
Mac that does it, and whether 8 GB is enough.

## Output
`/Users/jay/Development/Projects/PersonalProjects/handcium/research/native/10-macos-compute-options.md`
One table: provider | price | minimum period | GUI? | synthetic events possible? | verdict. Then the answers to §2.

## Rules
- Prices from the provider's own pricing page, with the date read. A blog is secondary.
- No account is created, nothing is purchased, nothing is provisioned.
- If a requirement can only be confirmed by trying it, say so as NOT CONFIRMED rather than assuming.

## Stop
Reply with the cheapest workable option, its real minimum cost, and whether any free path exists.
