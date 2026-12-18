# C3 — macOS compute we could actually use, with prices (research, 17 Dec 2026)

Ask (brief C3): the native path needs macOS-only frameworks (synthetic events, screen capture),
and this fleet has no macOS compute box. Turn "how do we measure on macOS" into priced options.
Research only. Every price below was read from the provider's own page on **2026-12-17**
(21:00–21:30 UTC) unless marked **secondary** (a blog, named). Nothing was purchased, no account
was created, nothing was provisioned. **NOT CONFIRMED** marks anything that can only be settled by
trying it on a real machine.

## 1. Rented macOS, priced honestly

| Provider | Price (read 2026-12-17) | Minimum period | Full GUI Mac? | Synthetic events possible? | Cheapest workable config | 1 hour of grade work costs | Verdict |
|---|---|---|---|---|---|---|---|
| **Scaleway** Apple silicon (Paris, FR) | Own pricing page: M1-M 8 GB/256 GB **€75/mo, €0.11/hr**; M2-M 16 GB €115/mo, €0.17/hr; M4-S 16 GB €149/mo, €0.22/hr; M4 Pro 64 GB €335/mo, €0.49/hr (before VAT) | Own docs FAQ (reviewed 2026-02-18): "The minimum lease period for Apple silicon is **24 hours** due to licensing restrictions"; auto-delete after 24 h optional; billed while assigned until deleted | **Yes** — bare-metal Mac mini, VNC access (own FAQ mentions fail2ban for VNC); own tutorials: "Using Mac mini with Jump Desktop", "install GitHub Actions runner on Mac mini"; macOS Sequoia 15 default on M4 | Possible in principle (logged-in GUI session over VNC); Screen Recording TCC consent must be granted once interactively — **NOT CONFIRMED** | M1-M, 8 GB, €0.11/hr | **€2.64** (24 h minimum × €0.11) | **Cheapest workable rented option.** EU, hourly, GUI, CI-drivable (own runner tutorial) |
| **MacDuty** (EU racks, GDPR) | Own page (prices of 7 Dec 2026): day rental M1 8 GB **€7.99/day, €65/mo**; M2 8 GB €8.99/day, €75/mo; M4 16 GB €8/day, €95/mo; M4 Pro 24 GB €19.99/day, €175/mo; week rates also listed (before VAT) | **1 day** — "renews every 24 hours until you cancel"; monthly prices on the home page are "paid yearly" | **Yes** — bare metal, "SSH and remote desktop [macOS screen sharing] in minutes… from the first minute" (own page) | Possible in principle (screen-sharing session); TCC consent **NOT CONFIRMED** | M1 8 GB by the day | **€7.99** (one-day minimum) | Best simple option for a single day or a month; no hourly billing |
| **AWS EC2 Mac** (mac1/mac2/mac2-m2/mac-m4…) | Own pricing page is JS-rendered — per-hour numbers **NOT READ** on the own page. Own FAQ (aws.amazon.com/ec2/instance-types/mac/faqs/): "Billing is per second, with a **24-hour minimum allocation period** for the Dedicated Host to comply with the Apple macOS Software License Agreement." Per-hour prices **secondary** (macyou.co, macrun.dev, read 2026-12-17): mac2.metal (M1, 16 GB) $0.65/hr; mac1.metal (Intel, 32 GB) $1.083/hr; mac-m4.metal $1.23/hr; mac-m4pro.metal $1.97/hr | **24 hours** per Dedicated Host (own FAQ, quoted above); per-second after that; Savings Plans up to 44% off | **Yes** — own docs: "You can connect to your Mac instance using SSH or Apple Remote Desktop (ARD)"; VNC over SSH tunnel per AWS re:Post | Possible in principle (ARD/VNC session); TCC consent **NOT CONFIRMED** | mac2.metal (M1, 16 GB) | **~$15.60** (24 h × $0.65, secondary price) | Workable, full GUI, CI-drivable — but the worst minimum charge of the workable options |
| **MacinCloud** (managed provider) | Own page: Pay-as-you-go from **$1/hr** (prepaid 25-hour or 7-day credit) and **$4/day**; managed plans from **$29/mo**; physical Mac servers, not VMs; 8/16 GB; macOS up to Golden Gate (27.x) | PAYG: prepaid 25 h minimum (~$25), no trial, no refund, credits expire after 60 days idle; managed plan: **24-hour trial** named on own page | **Yes** — the product is a managed Mac server user account over remote desktop (4K-resolution add-on on own page) | Possible in principle (logged-in GUI session); you do not get root on PAYG (managed); TCC consent **NOT CONFIRMED** | PAYG M1/M2/M4 8 GB | **$1** of credit, but **$25 minimum prepay** | Workable and the only provider naming a trial; managed = less control |
| **MacStadium** | Own pricing page lists **no public numbers** — requires a free portal account + pricing calculator quote. **Secondary** (macyou.co, macrun.dev, read 2026-12-17): $109–$449/mo for hosted Mac minis | **Secondary**: 1 month prepaid, no hourly billing, no free trial on individual hosted Macs (own FAQ lists the free-trial question; answer not machine-readable — **NOT CONFIRMED** on own page) | **Yes** — dedicated bare-metal Mac minis | Possible in principle; **NOT CONFIRMED** | n/a (quote only) | One month minimum (~$109, secondary) | Enterprise-oriented; quote-only; no short rental — skip for one-off grading |
| **Roundfleet** (Toulouse, FR) | Own pricing page: M4-S 16 GB/256 GB **$99/mo, hourly $0.14 shown**; M4 Pro 24 GB $199/mo, $0.28/hr; M6 $215/mo (soon) | Own FAQ lists "Is there a minimum allocation period for Mac Mini?" but the answer is not machine-readable; **secondary** says 1 month — **NOT CONFIRMED** on own page | **Yes** — own page: "Remote control with VNC + SSH offered" | Possible in principle; **NOT CONFIRMED** | M4-S 16 GB | **$99** if the 1-month minimum holds (unconfirmed) | Cheap monthly M4; minimum period unconfirmed — verify before relying on it |
| **GitHub-hosted macOS runners** | Own docs (docs.github.com/en/billing/reference/actions-runner-pricing): standard macOS (3–4 core M1/Intel) **$0.062/min**; larger runners macOS 12-core $0.077/min, macOS 5-core M2 Pro $0.102/min; **free for public repos** (standard runners) | Per minute, rounded up | **No** — runner runs as a background service, no logged-in GUI session; GitHub documents no GUI/window-server support on hosted runners | **No** — see §2: CGEvent needs an active GUI session; ScreenCaptureKit needs an interactive consent picker that cannot be satisfied headlessly. **NOT CONFIRMED** by running a job (no account action taken) | n/a | $3.72/hr ($0.062/min) — free on public repos, but unusable for this class | **NOT workable for the measurement class** (headless). Free minutes exist but cannot run CGEvent/ScreenCaptureKit |
| **Free tier anywhere** | **Declared absent** for workable GUI Macs: no provider above offers a free rented GUI Mac (own pages read 2026-12-17) | — | — | — | — | — | Near-misses named plainly: GitHub free public-repo macOS minutes (headless, unworkable here); MacinCloud 24-h trial on a managed plan (own page; whether a card is required **NOT CONFIRMED**); MacStadium no free trial (secondary) |

**Cheapest-workable column, read across the table:** Scaleway M1-M (8 GB) at €0.11/hr with the
24-hour minimum = **€2.64 for one full day of grade work**, or €75/mo if kept. MacDuty M1 by the
day (€7.99) is the simplest single-day alternative; AWS mac2.metal (~$15.60 minimum, secondary
price) is the most expensive way to buy one day.

## 2. Can we avoid renting at all?

**Can a GitHub Actions macOS runner run CGEvent synthetic input and ScreenCaptureKit capture?**
No — plan on it being unworkable. GitHub-hosted macOS runners run the runner as a background
service with **no logged-in GUI session and no usable window server**; GitHub's own docs document
no GUI support on hosted runners. Community and vendor guidance for GUI automation on macOS
runners consistently requires a LaunchAgent inside a logged-in user session with automatic login
enabled — a self-hosted-runner pattern, not available on GitHub-hosted runners. On top of that,
ScreenCaptureKit's sanctioned capture flow requires an interactive system picker
(SCContentSharingPicker) and a Screen Recording TCC grant, neither of which can be satisfied
headlessly. Whether some partial capture works on a hosted runner is **NOT CONFIRMED** (no job was
run; that would need an account action). The workable CI shape is a **self-hosted runner on a
rented Mac with auto-login** — Scaleway publishes its own tutorial for exactly this ("install
GitHub Actions runner on Mac mini", scaleway.com/en/docs/tutorials/install-github-actions-runner-mac/).

**Can a macOS VM legally and practically run on Apple silicon hardware Jay already owns?**
Legally yes. Apple's macOS Software License Agreement (apple.com/legal/sla/docs/macOSSequoia.pdf,
macOSTahoe.pdf — read 2026-12-17) permits: "install, use and run up to two (2) additional copies
or instances of the Apple Software within virtual operating system environments on each
Apple-branded computer you own or control that is already running the Apple Software, for purposes
of: (a) software development; (b) testing during software development; (c) using macOS Server; or
(d) personal, non-commercial use." So up to two macOS VMs on Jay's own Mac for development/testing
is licensed. Practically, the blocker is not Apple but this fleet's own law: the no-Mac-compute
rule (OWNER rule 23, MACHINES.md) forbids agents to run compute on Jay's Mac, so a VM there cannot
be driven by agents unless Jay lifts that rule. Technically, Apple's Virtualization.framework on
Apple silicon runs macOS guests with their own window server, so CGEvent/ScreenCaptureKit inside
the VM should work — **NOT CONFIRMED** by trying.

**Is there any existing machine on this network already running macOS that the earlier inventory
missed?** None found in the books. The inventories read for this pass (handcium plan/PLAN.md:95–110
and ~/.agents/MACHINES.md:125) list every compute box: five Devin VMs (Linux), compute-mini (Linux
x86_64), mini-arm (Linux aarch64, `sw_vers: command not found`), InstaBox (locked until
2026-12-18T02:53:51Z; OS recorded as "no answer" — worth a check when it unlocks, but nothing in
the books says macOS), and per-job Freestyle VMs. The only macOS machine is Jay's own Mac, which
agents do not compute on. A live network scan for unlisted Macs was **NOT RUN** (read-only
inventory files only); if a scan is ever wanted it needs Jay's word.

## 3. What minimum spec works

For the native path's measurement only — 4 fps capture at 1280 px, synthetic input, one browser —
the smallest Mac that does it is **any Apple silicon Mac mini, including an 8 GB M1**: the
cheapest rented instances on the table (Scaleway M1-M 8 GB €0.11/hr; MacDuty M1 8 GB €7.99/day)
are exactly that class. **Is 8 GB enough?** Reasoned yes for this workload alone: one browser plus
a 4 fps 1280 px capture pipeline plus input synthesis is light, and macOS Sequoia with one browser
open sits well under 8 GB — but this is **NOT MEASURED** (no run was made). Caveats: if the app
under test is memory-heavy (large Electron app, local model), 8 GB gets tight and 16 GB is the safe
pick (Scaleway M2-M €115/mo, MacDuty M4 16 GB €8/day); and no 8 GB M4 exists — Apple's M4 Mac mini
line starts at 16 GB, so "cheapest M4" already means 16 GB.

## Sources (own pages read 2026-12-17 unless marked secondary)

- Scaleway pricing: https://www.scaleway.com/en/pricing/apple-silicon/ · M4 product: https://www.scaleway.com/en/mac-mini-m4/ · docs FAQ (24-h minimum, VNC): https://www.scaleway.com/en/docs/apple-silicon/faq/ · runner tutorial: https://www.scaleway.com/en/docs/tutorials/install-github-actions-runner-mac/
- MacDuty: https://macduty.com/ · day rates: https://macduty.com/rent-a-mac-by-the-day (prices of 7 Dec 2026, page updated 2026-11-08)
- AWS: instance types https://aws.amazon.com/ec2/instance-types/mac/ · FAQs (24-h minimum quote, ARD) https://aws.amazon.com/ec2/instance-types/mac/faqs/ · User Guide https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/ec2-mac-instances.html · GUI connect https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/connect-to-mac-instance.html · per-hour prices SECONDARY: https://macyou.co/blog/aws-ec2-mac-pricing-explained, https://macrun.dev/ec2-mac-alternative (own pricing page JS-rendered, numbers not readable by the scraper)
- MacinCloud PAYG: https://www.macincloud.com/pages/payg.html · plans: https://www.macincloud.com/pages/pricing.html
- MacStadium: https://www.macstadium.com/pricing (no public numbers; portal quote) · prices SECONDARY: https://macyou.co/reviews/macstadium, https://macrun.dev/macstadium-alternative
- Roundfleet: https://www.roundfleet.com/pricing
- GitHub runner pricing: https://docs.github.com/en/billing/reference/actions-runner-pricing
- Apple macOS SLA (virtualization quote): https://www.apple.com/legal/sla/docs/macOSSequoia.pdf, https://www.apple.com/legal/sla/docs/macOSTahoe.pdf
- Fleet inventory: /Users/jay/Development/Projects/PersonalProjects/handcium/plan/PLAN.md:95–110 · ~/.agents/MACHINES.md:125

Not verified (do not quote as fact): all AWS per-hour prices (secondary only); Roundfleet and
MacStadium minimum periods (own-page answers not machine-readable); whether CGEvent/ScreenCaptureKit
actually work on any specific rented GUI session or GitHub-hosted runner (NOT CONFIRMED — needs a
real machine); 8 GB sufficiency for the measurement workload (reasoned, not measured); MacinCloud
trial card requirements; any live network scan for missed macOS machines (NOT RUN).
