# B3 — Native shell: Rust, Rune, and the mobile truth

MODE: research only. Read-only on this machine. You write exactly one file and touch nothing else.

## Why
Jay's order: Handcium stops being "one extension for browsers". A native app, "Rune and Rust native", must run
on desktop and mobile and reach the same capabilities. He also said models come later, not now. We need to know
what a Rust app can actually reach on each platform before any plan promises it.

## Answer
### 1. Rune
What `rune-rs` is today: embedding a Rune VM in a Rust binary, hot reload, sandboxing, its real performance
class, and how it compares for this job with `wasmtime`, `mlua` (Lua), `rquickjs`, `deno_core`. Give a table:
option, embed cost, startup, safety, ecosystem, maintenance status. Cite the crate docs and version numbers.

### 2. Desktop shell
Compare Tauri v2, `wry` + `tao`, `egui`, `slint`, Dioxus/Freya, GPUI, `iced`. For each: which webview it uses on
macOS/Windows/Linux (system webview or bundled), the inconsistency that creates, cold-start, binary size, and
whether it can host a native UI *without* a webview at all.

### 3. Mobile reality — the important part
What a Rust app can and cannot do to a browser on iOS and Android, precisely:
- iOS: is there any way for a third-party app to attach to Safari or another app's browser view? (WebDriver for
  Safari, `safaridriver`, Appium, WebKit's remote inspector — say which exist, which are sandboxed out, which
  need a Mac, which need a jailbreak.)
- Android: adb `forward` plus Chrome DevTools Protocol, `WebView` debugging, `UiAutomator`, Appium, and what
  needs a desktop host versus what works on-device.
- What a shipped Android/iOS app can do on-device with no desktop: name the real ceiling.
- Rust on each: `cbindgen` + staticlib for iOS, `cargo-ndk` + `jni` for Android, and Tauri v2's mobile support
  status with its version.

### 4. Transport
Does a native app reach browsers best (a) itself over CDP, (b) through an extension via native messaging,
(c) both? Name the trade-offs in one table, and say what breaks on iOS under each.

## Output
`/Users/jay/Development/Projects/PersonalProjects/handcium/research/native/03-native-shell.md`
End with a decision table: option | what it can reach | platforms | cold start | binary size | risk.

## Rules
- Cite crates.io, official docs, or an Apple/Google developer page for every capability claim. UNVERIFIED beats a guess.
- No code, no scaffolding, no plan. Research brief: do not edit any product file.
- Do not claim a platform feature exists because a blog says so; prefer the vendor page, and say which you used.

## Stop
Reply with a table: verdict per platform, what you verified and where, and the one constraint that most limits us.
