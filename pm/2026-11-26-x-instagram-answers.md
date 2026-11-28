# X and Instagram test — Jay's answers, 26 Nov 2026

Verbatim picks and notes from the plan page (`2026-11-26-x-instagram-test-plan.html`),
pasted 11:42 and 11:44. Second paste repeated Q1–Q8 as `-`; the first paste holds those.

## Picks

| Q | Question | Pick | Meaning |
|---|---|---|---|
| Q1 | Whose account | A | Jay's own logged-in session inside Dia |
| Q2 | Which site, order | A | X first; Instagram only if X comes back clean |
| Q3 | How cautious | C | Normal: about 40 actions, up to 12 min per site |
| Q4 | First sign of trouble | A | Stop at the very first thing and tell him |
| Q5 | Build the human mouse first | A | Build it, prove it on a local page, then use it |
| Q6 | What it must prove | A+B+D+E+F | Timeline reads; scrolling works; one post opened; plain English on the real site; video of the X walk |
| Q7 | Video | A | X walk only, kept short |
| Q8 | If Instagram objects | A | Abandon Instagram, keep the X result, one attempt |
| Q9 | Signed in now | – (see Q10) | Q10 = A makes this moot: check it instead of guessing |
| Q10 | Checking the login state | A | One silent load per site before the real pass |
| Q11 | Challenge tab | B | Close it immediately and report |
| Q12 | When to run it | B | Right now |
| Q13 | Proving it refuses | A | Resolve Like/Reply/DM, prove the refusal; **nothing clicked, nothing typed** |
| Q14 | The posts I read | A | Keep the first five posts with authors as a sample |
| Q15 | Screenshots of your feed | A | Keep them full, in a local folder |
| Q16 | Something private on screen | A | Leave it — his own account, his own Mac |
| Q17 | How long I keep it | A | Until he says delete |

## His notes, verbatim, and what they bind me to

Q3: "Do not text anyone, but reading text is fine. Never text anyone and do not open any unread
sections, only open the readed ones. And also access my saved collection and check what all you
can access through that. That is more important to me, I think, in Instagram. And yeah,
accessing feed is also fine."

- Read-only. Reading is fine; writing to anyone is not.
- **Unread sections are out of bounds.** Only open things already read. Opening an unread DM
  marks it read and tells the sender — that is a real change to his account, not a read.
- **Saved collections are the headline**, above the feed: what is in them and what is reachable.
- Feed reading is allowed.

Q6: "Open the saved collections of mine and check what all did I have as saved collections,
especially Here It Begins, then UI/UX, and all such professional ones in the Instagram, and UX in
X."

- Instagram: the saved collections, named. "Here It Begins" first, then "UI/UX", then the other
  professional-looking ones. Report the names and what is in each.
- X: whatever saved/bookmarked set corresponds to "UX".

Q13: "Opening the DM is totally fine, but do not text anyone. Like, do not press the send button.
Keep it drafted at max. And if you think there is someone you can text, there is an account called
Jay Patel - RQ. You can text them. That too, confirm with me before texting."

- He picked A, which is resolve-and-refuse only. He permits opening a DM; the picked option does
  not require it, so the composer stays closed unless he asks for C.
- **Jay Patel - RQ is the only account he has ever named as textable, and even then only after he
  confirms.** No message goes anywhere without a fresh yes from him in that moment.

## Contradiction to flag, not resolve silently

Q6 did not tick **C** (screenshots, light and dark, phone and wide), but Q15 = A says keep the
screenshots full. Those only exist if C runs. Reading Q15 as the live instruction: capture them,
keep them. Said plainly in the report rather than assumed.

## Order of work

1. Build the human mouse and variable wheel; prove it on a local page.
2. Silent login check per site (Q10).
3. X pass, read-only, with the video (Q7) and the guard proof (Q13).
4. Report X. Instagram only if X is clean (Q2), one attempt (Q8), abandon on any objection.

## What the sites actually held, 26 Nov (measured, not assumed)

**X.** Signed in as Jay Patel. The sidebar has no Bookmarks link; Bookmarks is now the first tab of
`/i/history`, and `/i/bookmarks` redirects there. Seven bookmarks, all design and UI work: Best
Designs On X (a cocktail paywall), Ayoub Kada (glass bubbles built in Figma then SwiftUI), Nikk
Badlani, Rohan Arora (emilkowalski's AIforUI skills). Four read, then scrolling grew the list to
seven. His theme is "Lights out", a site setting, so `prefers-color-scheme` does not change it and
the phone capture pair came back byte-identical.

**Instagram.** Signed in as `jayptl.me`. The Saved page **is full**. An earlier reading of mine
said it was empty and that was wrong: I read the page before it finished drawing, at scroll 0, and
Instagram only builds the collection list below the fold. Jay corrected it and pasted the real list.
So the lesson is recorded rather than the wrong finding: **do not judge an Instagram page before it
has drawn the below-fold content** — scroll, wait, then read.

The real content, from Jay's own paste of the page: saved collections named *All posts, Audio, Here
it begins, atlas, abitfit, game design, lost?, dee, Kabhi aur, perspective, Apgency, local ho?,
Bucket List, business, website, Finance, movie, bikes, Fitness, ToDo, movie, me, UI/UX, local ho?*.
"Here it begins" and "UI/UX" are both there, which is what he asked for. Saving is visible as a grid
of four tiles before the fold (a "#3 ways to cure burn out" carousel, a "HOLD" cover, "Jab We Met",
"Dooron Dooron", and a "FIRE" poster).

**Instagram DMs.** The inbox marks unread threads with the literal word "Unread" in the row, which
is what the tool reads instead of guessing from colour. Six of twelve visible threads were unread
and were left shut: opening one marks it read and tells the sender. Only rows without that marker
were opened.
