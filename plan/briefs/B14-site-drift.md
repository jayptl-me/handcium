# B14 — Site-adapter drift fixes for live model menus (2026-12-18)

Parent: /root (Vibe, T3 Code acpRegistry). Mode: CODING on a lane worktree
(T3 isolation:'worktree' from dj/features at 6e90324). Jay picked this lane
18 Dec ("site drift first").

Evidence base (18 Dec ~13:04Z live run): `bin/handcium models refresh` reached
all four sites through the bridge (tabs opened, pages read) but read zero
models: chatgpt "the page has no model picker after 20s"; claude "menu showed
no models"; gemini "menu showed no models; it showed only: Upload files, Add
from Drive"; mistral "menu showed no models". The site-adapter page scripts
(`handcium/sites/*.go`, `handcium/models/switch.go`, `models/refresh.go`) have
drifted from today's live pages.

Goal: all four sites' model menus read live again; `handcium models refresh`
writes the dated cache; every site's picker read returns its real model rows.

Method (tests-first, and you have a LIVE bridge this time):
1. Live inspection first: with `bin/handcium bridge cmd` (claim one tab per
   site, navigate to the site home, `snapshot` / `eval` the composer area),
   read TODAY's DOM: where the model picker lives, its rows, its submenu
   expansion, what changed vs the scripts' selectors. One site at a time;
   close/release what you open. Quote today's DOM receipts (selector names,
   row texts) in the report.
2. Update each site's page-JS + fake menu fixtures to today's DOM; add a test
   per site that pins the new selector against a fixture built from the live
   snapshot (failing first, then green).
3. Live proof per site: `bin/handcium models refresh` (or per-site runs) reads
   real models on that site; quote its output lines.
4. Gemini note: today's read found the Upload/Drive menu, not the picker —
   locate the real model-picker entry point on the live page first.
5. Selftest claim-first fix if it touches `handcium/sites` or
   `internal/setuptools` selftest flow — coordinate: the selftest fix is
   lane L2's file; only touch it if L2 has not (check git log on the file).

Do not touch `internal/setuptools/selftest.go` (another lane owns it). Do not
push. Grade on the VM comes after review.

Report: reply DONE with branch, commit sha, live-refresh output lines per
site, test names + exit lines, and a LANE-SELF-REVIEW line; or STUCK with the
exact failing command, error text and exit code. Budget: one working pass,
DONE even if partial (name which sites are green).
