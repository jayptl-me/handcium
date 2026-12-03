"""One tool call, one command type — and the type always comes from the tool name.

The forwarder used to build `{"type": name, **args}`, so any argument named `type` won by
default: a `status` call carrying `{"type": "eval"}` reached the extension as arbitrary
page JavaScript. Nothing offered that tool, so nothing asked a person either.

Standard library only, so the rule is testable without the MCP SDK installed.
"""
from __future__ import annotations


def build_command(name: str, args: dict | None, allowed: set[str] | frozenset[str]) -> tuple[dict | None, str | None]:
    """The bridge command for this tool call, or (None, why not).

    A caller may not choose the command type. A `type` equal to the tool's own name is
    dropped as a harmless duplicate; any other value is refused outright, because that is
    a different command arriving through a tool that was never offered for it.
    """
    if name not in allowed:
        return None, f"unknown tool: {name}"
    arguments = dict(args or {})
    claimed = arguments.pop("type", None)
    # how long the caller waits is the forwarder's business, not the bridge's
    if name != "wait_for":  # wait_for's timeout is its own page wait, not the caller's
        arguments.pop("timeout", None)
    if claimed is not None and claimed != name:
        return None, (
            f"a tool call may not set its own command type: {name} asked the bridge to run "
            f"{claimed!r}. The type comes from the tool name, so nothing ran."
        )
    return {"type": name, **arguments}, None


def reload_refusal(kind: str, inflight: int, force: bool = False) -> str | None:
    """Why this request must not be queued, or None.

    A reload asked for while the browser is still running a command can land mid-command: the
    worker tears down, the caller's reply never comes, and the extension comes back silent (seen
    3 Dec 2026 after an `eval` on a frozen tab). The caller waits for `inflight: 0` on /health,
    or says `force: true` on purpose. This is a refusal, not a delay: the command would only sit
    in the queue behind the very work that is blocking it.
    """
    if kind != "reload_extension" or inflight <= 0 or force:
        return None
    return (
        f"the browser is still running {inflight} command(s), so a reload now can leave it silent. "
        "Wait until /health shows inflight 0 and retry, or pass force:true if you mean to interrupt it."
    )

def poll_diagnosis(health: dict | None) -> str | None:
    """One sentence when the extension is talking to us with a token we refuse.

    Every other angle shows this state as "Dia is closed": no pollers, nothing queued, no
    reply. Only the bridge can see the difference, because the refused polls arrive and are
    turned away (3 Dec 2026, a token rotated on one side). Fires only while the extension is
    NOT polling: a refusal a moment before a Reload is history, not the current state.
    """
    if not isinstance(health, dict):
        return None
    refused = int(health.get("refused_polls") or 0)
    if refused <= 0:
        return None
    ago = health.get("last_refused_seconds_ago")
    if not isinstance(ago, (int, float)) or ago > 120:
        return None
    # The refusal must be the LAST thing that happened. A good poll after it means the token is
    # right now (the Reload worked) and the refusals are history - the bridge compares the raw
    # timestamps and publishes the answer, because rounded ages tie at 0.0 right after a Reload.
    if not health.get("refused_since_poll"):
        return None
    last = health.get("last_poll_seconds_ago")
    if int(health.get("pollers") or 0) > 0 and (not isinstance(last, (int, float)) or last <= 30):
        return None
    return (
        "the extension is polling with a token the bridge refuses"
        f" ({refused} poll(s), last {ago:.0f}s ago), so its extension/bridge-token.txt is out of"
        " date. Run tools/rotate-token.py --apply (it writes both sides), then Reload the"
        " extension in chrome://extensions."
    )
