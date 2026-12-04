"""One tool call, one command type — and the type always comes from the tool name.

The retired two-server forwarder (retired/2026-12-04/dia_forwarder.py) built `{"type": name, **args}`,
so any argument named `type` won by default: a `status` call carrying `{"type": "eval"}` reached
the extension as arbitrary page JavaScript. Nothing offered that tool, so nothing asked a person
either.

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
    # how long the caller waits is the server's business, not the bridge's
    if name != "wait_for":  # wait_for's timeout is its own page wait, not the caller's
        arguments.pop("timeout", None)
    if claimed is not None and claimed != name:
        return None, (
            f"a tool call may not set its own command type: {name} asked the bridge to run "
            f"{claimed!r}. The type comes from the tool name, so nothing ran."
        )
    return {"type": name, **arguments}, None


# The type that reloads the extension. A set, so a future alias has one place to be added,
# and a comparison never depends on one exact string literal at the call site.
RELOAD_TYPES = frozenset({"reload_extension"})


def carries_reload(cmd, depth: int = 0) -> bool:
    """True when this command is a reload, or a batch carrying one at any depth.

    `batch` runs whatever steps it is given, so a reload hidden in `cmds` reaches the worker
    exactly like a bare one. Depth is bounded because a caller can nest batches.
    """
    if not isinstance(cmd, dict) or depth > 4:
        return False
    kind = str(cmd.get("type") or "")
    if kind in RELOAD_TYPES:
        return True
    if kind == "batch" and isinstance(cmd.get("cmds"), list):
        return any(carries_reload(step, depth + 1) for step in cmd["cmds"])
    return False


def reload_refusal(cmd, inflight: int, force: bool = False) -> str | None:
    """Why this request must not be queued, or None.

    A reload asked for while the browser is still running a command can land mid-command: the
    worker tears down, the caller's reply never comes, and the extension comes back silent (seen
    3 Dec 2026 after an `eval` on a frozen tab). The caller waits for `inflight: 0` on /health,
    or says `force: true` on purpose. This is a refusal, not a delay: the command would only sit
    in the queue behind the very work that is blocking it. A `batch` carrying a reload step is
    treated as a reload for the same reason (3 Dec 2026 review).
    """
    if not carries_reload(cmd) or inflight <= 0 or force:
        return None
    return (
        f"the browser is still running {inflight} command(s), so a reload now can leave it silent. "
        "Wait until /health shows inflight 0 and retry, or pass force:true if you mean to interrupt it. "
        "If /health also shows inflight_oldest_seconds above 0 for a minute, that command is dead: "
        "pass force:true."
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
        f" ({refused} poll(s), last {ago:.0f}s ago), so either its extension/bridge-token.txt is"
        " out of date, or Dia is not running. If Dia is open, run tools/rotate-token.py --apply"
        " (it writes both sides), then Reload the extension in chrome://extensions."
    )


# --- leases: which server processes are still alive (pagehands P4, 4 Dec 2026) ----------------
# A lease is one server process. The bridge remembers when it last heard from each one; a lease
# nobody has touched for this long is swept, and the extension then releases only that agent's
# tabs. Measured reason (4 Dec): 14 live servers shared one global tab set, so the process that
# died left its pages behind and the process that survived could not take them.
LEASE_TTL_S = 600.0


def touch_lease(leases: dict, agent: str, now: float) -> dict:
    """Record that `agent` was alive at `now`, and hand the same dict back for one-line callers.

    An empty or missing agent is not a lease: a command with no owner on it (an older client, a
    probe) must not become a thing the sweeper can release.
    """
    if agent:
        leases[agent] = now
    return leases


def expired_leases(leases: dict, now: float, ttl: float = LEASE_TTL_S) -> list[str]:
    """The agents to sweep, oldest first.

    Strictly older than the TTL, so 9m59s survives and 10m01s is swept - and a lease touched at
    exactly the boundary is not a coin toss. Sorted oldest first so a sweep of two is
    reproducible in a test and in a log.
    """
    return sorted((a for a, t in leases.items() if now - t > ttl), key=lambda a: leases[a])
