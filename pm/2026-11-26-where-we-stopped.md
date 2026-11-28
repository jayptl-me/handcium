# Where the X and Instagram pass stopped, 26 Nov 2026

Status: **X read and proved. Instagram opened and read in part. One step waits on Jay.**

## What happened, in order

1. Human pointer built and proved on a local page (16 live checks).
2. Outward-action guard built, tested (96 stdlib tests green on the compute box), proved live on x.com.
3. X read pass: silent login check, timeline, seven bookmarks, screenshots, short video.
4. Instagram: silent login check, feed, saved page, DM inbox, composer refusal proof.
5. **The extension stopped answering the bridge** while scrolling the Instagram saved page for the
   collection list. `reload_extension` cannot help, because that command travels through the same
   worker that is gone. Needs Dia reopened.

## The mistake worth naming

I reported the Instagram saved section as empty. It is not. I read the page before Instagram had drawn
the collection list, which only exists below the fold, and I counted links where the tiles are
background images. Jay corrected it with a paste of the real page. The lesson is in AGENTS.md and in
the pm notes: **scroll, wait for the page height to stop growing, then read** — and never judge an
Instagram page from a single read.

## What is actually in the account

Saved collections, from Jay's own paste: All posts, Audio, Here it begins, atlas, abitfit, game design,
lost?, dee, Kabhi aur, perspective, Apgency, local ho?, Bucket List, business, website, Finance, movie,
bikes, Fitness, ToDo, movie, me, UI/UX, local ho?.

Saved grids seen before the fold: a "#3 ways to cure burn out" carousel, a "HOLD" cover, "Jab We Met",
"Dooron Dooron", a "FIRE" poster.

## X bookmarks, read in full

1. Best Designs On X — a cocktail paywall by @aliicorak
2. Ayoub Kada — glass bubbles, Figma then SwiftUI
3. Nikk Badlani — "app design that makes you stop scrolling"
4. Rohan Arora — emilkowalski's AIforUI skills
5. and three more, loaded by scrolling

## Proof that nothing can reach another person

On a real read conversation on Instagram: the composer was found as a genuine editable element, empty
before and after; `send the message`, `click the Send button`, `reply to her` and `press send` were all
refused; no characters typed; URL unchanged. On x.com, six outward instructions were refused with the
bridge wired to fail if it were ever called.

Unread threads: six of twelve visible were left shut, because opening one marks it read and tells the
sender.

## Files

- `/Users/jay/Development/.dia-captures/x-bookmarks.jpg`, `x-bookmarks-walk.webm`
- `/Users/jay/Development/.dia-captures/ig-1440-light.jpg`, `ig-1440-dark.jpg`, `ig-390-light.jpg`
- `/Users/jay/Development/Projects/PersonalProjects/dia-mcp/pm/2026-11-26-x-instagram-answers.md`

## The free trial: what Jay actually got, read from his own account (26 Nov)

Jay said he had a Plus free trial "today only". Read read-only from his signed-in account, no clicks
into any purchase flow.

**Billing page (`chatgpt.com/settings/billing`, signed in as @jayptl.me, plan = Plus):**

> ChatGPT Plus | You've got 100% off Plus. Your plan renews (at ₹1,999.00/month) on Dec 26, 2026.
> Transaction history: ChatGPT Plus | 11/26/2026 | Paid | ₹0.00

So it was not a separate "trial" product: it is one month at 100% off, i.e. ₹0 charged on 26 Nov 2026,
first real charge ₹1,999.00 on 26 Dec 2026 unless he cancels. The page carries a "Cancel plan" button and
says he keeps access until the end of the paid period.

**Pricing page (`chatgpt.com/pricing` and `openai.com/chatgpt/pricing/`) — word "trial" appears zero times.**
The only Business offer on it:

> Sign up for ChatGPT Business by Nov 30 and get 2x included usage and fast mode at no extra cost for all
> seats through Dec 31.

That is a usage bonus on a paid seat, not free seats and not a trial.

**Help centre, "Managing billing and seats in ChatGPT Business" (updated 2 days ago):** Standard seat
$25/user/month monthly or $20/user/month annual; Premium seat $125 monthly or $100 annual; "1 paid Standard
or Premium seat to start a new ChatGPT Business workspace"; a payment method is required.

**openai.com FAQ (same page):** teachers free plan is US K-12 only through June 2027; nonprofit discount up
to 75% off Business or Enterprise via sales. It also still says "Business plans are available starting at
2 users", which the help-centre article dated two days ago contradicts with "1 paid seat" — treat the
help-centre article as the newer fact.

**Third-party, unverified:** one blog claims the old Business free trial was an Australia/Japan early-access
pilot, discontinued. Not confirmed by any OpenAI source; do not act on it.

Conclusion: there is no free Business trial to claim. The real, checkable thing is the 100%-off Plus month
he already has, which becomes ₹1,999 on 26 Dec 2026.
