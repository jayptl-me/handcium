#!/usr/bin/env python3
"""Dia Live Bridge — local half.

One process, two roles:
  * serves the extension: GET /cmd (long-poll for work), POST /result, POST /report
  * serves callers/agents: POST /request (send a command, block for its result)

Run it in the background, then drive it:
    python bridge.py serve
    python bridge.py cmd list_tabs
    python bridge.py cmd eval '{"expression": "document.title"}'
    python bridge.py shot /tmp/shot.png

Commands understood by the extension: status, list_tabs, attach, detach, eval, cdp,
navigate, snapshot, click, click_text, fill, network, body, console, shot.

Hardened 2026-11-20: /cmd, /result, /report, /request (and /events) require the
x-bridge-token header matching .bridge-token at the repo root (chmod 600).
No CORS headers are sent; only the extension (MV3 host_permissions) and local
callers holding the token can talk to the bridge.
"""
from __future__ import annotations

import base64
import select
import hmac
import json
import os
import socket
import sys
import threading
import time
import urllib.error
import urllib.request
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))  # bridge_command.py is at the repo root
from bridge_command import reload_refusal, touch_lease, expired_leases, bridge_opener, token_refusal  # noqa: E402

HOST, PORT = "127.0.0.1", 9777
BASE = f"http://{HOST}:{PORT}"
QUEUE_WAIT_S = 25
# A poller that confirms (/cmd?ack=1) must POST /ack before running a command. No ack
# within this many seconds means the command never started, so it is re-queued.
ACK_WAIT_S = 3.0
CALL_WAIT_S = 90

cond = threading.Condition()
queue: list[dict] = []
results: dict[str, dict] = {}
events: list[dict] = []
# Liveness of the extension's long-poll, so /health can tell "asleep" from "broken".
LAST_POLL = {"at": 0.0, "count": 0, "open": 0}

# A poller refused for a bad token is the one failure that looks exactly like "Dia is closed":
# pollers 0, no poll since start. It is counted so /health can name it instead of leaving a
# person to guess (3 Dec 2026: a token rotated on one side only).
REFUSED = {"count": 0, "at": 0.0}

# Who is holding what. A half-open connection (browser end gone, no FIN) looks
# exactly like a live poller from here: it is open, it is silent, and anything
# written into it disappears. Seen live on 2026-11-26 — commands were handed over,
# `queue` emptied, and nothing ever came back, while /health still said
# "pollers: 1". The tell was `polls` frozen at 1179.
#
# So: remember the connection each command went to, and on a caller's timeout
# close the connections involved. The extension's fetch then fails at once, its
# poll loop catches, sleeps a second and re-polls — which is the whole recovery
# path it already has. Commands are NOT replayed: a retried click is worse than a
# reported failure.
POLLER_CONNS: set = set()
POLLERS_LOCK = threading.Lock()
# cid -> (time handed out, connection). /health publishes the oldest age, so a caller can tell
# a live command from a corpse that no one will ever answer.
INFLIGHT: dict = {}
# cid -> (time handed out, command): commands given to a confirming poller, not yet acked.
UNACKED: dict = {}
# cids the extension confirmed it started, so a caller knows a retry could repeat it.
ACKED: set = set()
# Each hand-out of a command gets a fresh lease; an ack counts only for the live lease,
# so a poller whose command was re-queued or withdrawn can never start it late.
LEASE = [0]
# When each result arrived, so results nobody waits for any more can be dropped.
RESULT_AT: dict = {}
RESULT_TTL_S = 120.0
# agent id -> when the bridge last heard from it. A server process that dies without a
# chance to release leaves its lease here until the sweeper takes it (pagehands P4): the
# extension then closes that agent's tabs and nobody else's.
LEASES: dict = {}
SWEEP_EVERY_S = 30.0


def _drop_pollers(conns) -> int:
    """Close poller connections so the extension is forced to poll again."""
    n = 0
    for c in list(conns):
        try:
            c.shutdown(socket.SHUT_RDWR)
        except Exception:
            pass
        try:
            c.close()
            n += 1
        except Exception:
            pass
    return n


def drop_stalled(cid: str | None = None) -> int:
    """Close the connection that swallowed `cid`, plus every waiting poller."""
    conns = []
    if cid:
        with POLLERS_LOCK:
            dead = INFLIGHT.pop(cid, None)
        if dead is not None:
            conns.append(dead[0])
    with POLLERS_LOCK:
        conns.extend(POLLER_CONNS)
        POLLER_CONNS.clear()
    return _drop_pollers(conns)

# Local shared secret (hardening 2026-11-20): every command/result path requires
# the x-bridge-token header. Fail closed at startup when the file is missing.
# DIA_BRIDGE_TOKEN_PATH lets a test (and a caller who keeps the secret elsewhere) point at
# a token without writing one into the repo root; unset, it is the documented location.
TOKEN_PATH = os.environ.get("DIA_BRIDGE_TOKEN_PATH") or os.path.join(
    os.path.dirname(os.path.abspath(__file__)), os.pardir, ".bridge-token"
)


def _load_token() -> str:
    try:
        with open(TOKEN_PATH, encoding="utf-8") as fh:
            tok = fh.read().strip()
    except OSError:
        tok = ""
    if not tok:
        raise SystemExit(
            f"bridge token missing or empty: {TOKEN_PATH} "
            "(create both copies with: python3 tools/rotate-token.py --apply)")
    return tok


TOKEN = _load_token()


def enqueue(cmd: dict) -> str:
    # Always a fresh id: a caller-chosen one could match an old result or a live command.
    cid = uuid.uuid4().hex[:12]
    cmd["id"] = cid
    with cond:
        queue.append(cmd)
        cond.notify_all()
    return cid


def _alive(conn) -> bool:
    """False when the client has closed its end: a parked handler must not take work."""
    try:
        readable, _, _ = select.select([conn], [], [], 0)
        if not readable:
            return True
        return conn.recv(1, socket.MSG_PEEK) != b""
    except BlockingIOError:
        return True
    except (OSError, ValueError):  # closed socket, or a fd select cannot take
        return False


def _requeue_unacked(cid: str) -> bool:
    """Put back a command its confirming poller never acked (it never started). Caller holds cond."""
    with POLLERS_LOCK:
        entry = UNACKED.get(cid)
        if not entry or time.time() - entry[0] < ACK_WAIT_S:
            return False
        UNACKED.pop(cid, None)
        dead = INFLIGHT.pop(cid, None)
    if dead is not None:
        _drop_pollers([dead[0]])
    queue.insert(0, entry[1])
    cond.notify_all()
    return True


def wait_result(cid: str, timeout: float) -> dict:
    deadline = time.time() + timeout
    with cond:
        while cid not in results:
            _requeue_unacked(cid)
            left = deadline - time.time()
            if left <= 0:
                # Nothing came back. Do not sit here believing in this poller.
                # Still queued means no poller ever took it: withdraw it so it cannot
                # run late, and tell the caller it never started.
                withdrawn = False
                for i, c in enumerate(queue):
                    if c.get("id") == cid:
                        queue.pop(i)
                        withdrawn = True
                        break
                with POLLERS_LOCK:
                    started = cid in ACKED
                    ACKED.discard(cid)
                    if cid in UNACKED:
                        UNACKED.pop(cid, None)
                        withdrawn = True
                dropped = drop_stalled(cid)
                return {
                    "ok": False,
                    "error": "timeout waiting for extension",
                    "dropped_pollers": dropped,
                    "started": started,
                    "withdrawn": withdrawn,
                }
            cond.wait(min(left, 0.5))
        RESULT_AT.pop(cid, None)
        return results.pop(cid)


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def _json(self, code: int, payload: dict) -> None:
        body = json.dumps(payload).encode()
        self.send_response(code)
        self.send_header("content-type", "application/json")
        self.send_header("content-length", str(len(body)))
        self.end_headers()
        try:
            self.wfile.write(body)
        except (BrokenPipeError, ConnectionResetError):
            pass

    def _read_json(self) -> dict:
        n = int(self.headers.get("content-length") or 0)
        raw = self.rfile.read(n) if n else b"{}"
        try:
            return json.loads(raw or b"{}")
        except Exception:
            return {}

    def _authed(self) -> bool:
        return hmac.compare_digest(self.headers.get("x-bridge-token") or "", TOKEN)

    def _forbidden(self) -> None:
        self._json(403, {"ok": False, "error": token_refusal("forbidden: missing or bad x-bridge-token")})

    # No do_OPTIONS: cross-origin preflights fail, so malicious webpages cannot
    # reach the bridge. The extension is CORS-exempt via MV3 host_permissions.

    def do_GET(self):
        if self.path.startswith("/health"):
            age = (time.time() - LAST_POLL["at"]) if LAST_POLL["at"] else None
            r_age = (time.time() - REFUSED["at"]) if REFUSED["at"] else None
            with POLLERS_LOCK:
                inflight = len(INFLIGHT)
                oldest = min((t for _c, t in INFLIGHT.values()), default=None)
            return self._json(200, {
                "ok": True,
                "queued": len(queue),
                "pollers": LAST_POLL["open"],
                "polls": LAST_POLL["count"],
                "last_poll_seconds_ago": round(age, 1) if age is not None else None,
                "inflight": inflight,
                "inflight_oldest_seconds": round(time.time() - oldest, 1) if oldest is not None else None,
                "leases": len(LEASES),
                "leased_oldest_seconds": (round(time.time() - min(LEASES.values()), 1)
                                           if LEASES else None),
                "refused_polls": REFUSED["count"],
                "last_refused_seconds_ago": round(r_age, 1) if r_age is not None else None,
                # Compared on raw timestamps here: the rounded ages above are equal to the
                # tenth right after a Reload, and "which came last" must not be a guess.
                "refused_since_poll": bool(REFUSED["at"] and REFUSED["at"] > (LAST_POLL["at"] or 0.0)),
            })
        if self.path.startswith("/events"):
            if not self._authed():
                return self._forbidden()
            return self._json(200, {"events": events[-50:]})
        if self.path.startswith("/cmd"):
            if not self._authed():
                # The extension reaching us with a token we refuse is not silence we should
                # hide: it is the stale-token state, and /health says so. Only a request that
                # carried a header counts: a bare GET /cmd is not the extension, and any local
                # process (or a page fetching loopback) must not be able to fake the state.
                if self.headers.get("x-bridge-token"):
                    REFUSED["count"] += 1
                    REFUSED["at"] = time.time()
                return self._forbidden()
            # Long-poll: hand the extension one command, or 204 after QUEUE_WAIT_S.
            LAST_POLL["at"] = time.time()
            LAST_POLL["count"] += 1
            LAST_POLL["open"] += 1
            with POLLERS_LOCK:
                POLLER_CONNS.add(self.connection)
            try:
                deadline = time.time() + QUEUE_WAIT_S
                acks = "ack=1" in self.path
                with cond:
                    while True:
                        # The client that sent this poll may be gone (worker slept or
                        # reloaded). A dead handler never takes a command.
                        if not _alive(self.connection):
                            self.close_connection = True
                            return
                        if queue:
                            break
                        left = deadline - time.time()
                        if left <= 0:
                            self.send_response(204)
                            self.send_header("content-length", "0")
                            self.end_headers()
                            return
                        cond.wait(min(left, 0.5))
                    cmd = queue.pop(0)
                    # Still under cond: a deadline withdrawal must never find the command
                    # in neither the queue nor UNACKED.
                    with POLLERS_LOCK:
                        INFLIGHT[cmd.get("id")] = (self.connection, time.time())
                        if acks:
                            LEASE[0] += 1
                            cmd = {**cmd, "lease": LEASE[0]}
                            UNACKED[cmd.get("id")] = (time.time(), {k: v for k, v in cmd.items() if k != "lease"}, LEASE[0])
                return self._json(200, cmd)
            finally:
                LAST_POLL["open"] -= 1
                with POLLERS_LOCK:
                    POLLER_CONNS.discard(self.connection)
        self._json(404, {"error": "not found"})

    def do_POST(self):
        if self.path.startswith(("/result", "/report", "/request", "/ack")) and not self._authed():
            return self._forbidden()
        payload = self._read_json()
        if self.path.startswith("/ack"):
            cid, lease = payload.get("id"), payload.get("lease")
            if not cid:
                return self._json(400, {"ok": False, "error": "ack needs an id"})
            with POLLERS_LOCK:
                entry = UNACKED.get(cid)
                if entry is None or entry[2] != lease:
                    # Re-queued to another poller, or withdrawn at the caller's deadline:
                    # this poller must not run it.
                    return self._json(409, {"ok": False, "error": "lease is no longer live"})
                UNACKED.pop(cid, None)
                ACKED.add(cid)
            return self._json(200, {"ok": True})
        if self.path.startswith("/result"):
            cid = payload.get("id")
            with POLLERS_LOCK:
                INFLIGHT.pop(cid, None)
                UNACKED.pop(cid, None)
                ACKED.discard(cid)
            with cond:
                now = time.time()
                for old in [k for k, t in RESULT_AT.items() if now - t > RESULT_TTL_S]:
                    RESULT_AT.pop(old, None)
                    results.pop(old, None)
                    ACKED.discard(old)
                results[cid] = payload
                RESULT_AT[cid] = now
                cond.notify_all()
            return self._json(200, {"ok": True})
        if self.path.startswith("/report"):
            events.append(payload)
            print(f"[event] {json.dumps(payload)[:200]}", flush=True)
            return self._json(200, {"ok": True})
        if self.path.startswith("/request"):
            cmd = payload.get("cmd") if isinstance(payload.get("cmd"), dict) else {}
            with POLLERS_LOCK:
                inflight = len(INFLIGHT)
                # The heartbeat is the command itself: a process that is still asking for
                # anything is alive, and one that has stopped asking has died. No extra
                # endpoint, no timer in the server.
                touch_lease(LEASES, str(cmd.get("agent") or ""), time.time())
            refusal = reload_refusal(cmd, inflight, cmd.get("force") is True)
            if refusal:
                return self._json(409, {"ok": False, "error": refusal})
            timeout = float(payload.get("timeout") or CALL_WAIT_S)
            cid = enqueue(cmd)
            res = wait_result(cid, timeout)
            res.setdefault("id", cid)
            return self._json(200, res)
        self._json(404, {"error": "not found"})

    def log_message(self, *a):
        pass


def _already_serving() -> bool:
    """True when a healthy bridge already owns the port (28 Nov: two starts raced and one crashed)."""
    try:
        with bridge_opener().open(BASE + "/health", timeout=2) as r:
            return bool(json.loads(r.read() or b"{}").get("ok"))
    except Exception:
        return False


def sweep() -> list:
    """Release the leases nobody has touched. Returns the agents swept, for the log and a probe.

    A sweep is the same command an agent sends on its way out: `{"type": "release", "agent": id}`,
    so the extension needs no second code path and the security property (`background.js:867-870`,
    a tab we did not open is refused) is untouched - a release can only ever give back what that
    agent claimed.
    """
    now = time.time()
    with POLLERS_LOCK:
        gone = expired_leases(LEASES, now)
        for agent in gone:
            LEASES.pop(agent, None)
    for agent in gone:
        enqueue({"type": "release", "agent": agent, "why": "lease expired: no command from this "
                                                          "server for 10 minutes"})
        print(f"[sweep] released the lease of {agent} (silent for over 10 minutes)", flush=True)
    return gone


def _sweeper() -> None:
    while True:
        time.sleep(SWEEP_EVERY_S)
        try:
            sweep()
        except Exception as e:  # a sweeper that dies is a leak with nothing to say
            print(f"[sweep] failed: {type(e).__name__}: {e}", flush=True)


def serve() -> None:
    # One bridge only. The extension long-polls a single port, so a second
    # instance would split the queue and hand commands to the wrong one — it is
    # not a capacity problem that more ports could solve. If the port is taken
    # by a healthy bridge, this start is redundant: say so and leave quietly
    # instead of dying on EADDRINUSE with a traceback.
    if _already_serving():
        print(f"bridge already running on {BASE} — nothing to do", flush=True)
        return
    try:
        httpd = ThreadingHTTPServer((HOST, PORT), Handler)
    except OSError as e:
        print(f"bridge could not bind {BASE}: {e} "
              f"(is another copy running? check {BASE}/health)", flush=True)
        raise SystemExit(1)
    print(f"bridge on {BASE}  (extension must be loaded in Dia)", flush=True)
    threading.Thread(target=_sweeper, name="lease-sweeper", daemon=True).start()
    httpd.serve_forever()


# ---------- CLI ----------
def _post(path: str, payload: dict, timeout: float = CALL_WAIT_S + 10) -> dict:
    req = urllib.request.Request(
        BASE + path,
        data=json.dumps(payload).encode(),
        headers={"content-type": "application/json", "x-bridge-token": TOKEN},
    )
    try:
        with bridge_opener().open(req, timeout=timeout) as r:
            return json.loads(r.read() or b"{}")
    except urllib.error.HTTPError as exc:
        # A refusal (409/403) carries the bridge's own sentence in its body. Throwing the
        # body away turns "wait until inflight 0" into a traceback, so read it and return
        # the refusal as the answer the CLI prints.
        try:
            body = json.loads(exc.read() or b"{}")
        except Exception:
            body = {}
        if not isinstance(body, dict):
            body = {}
        body.setdefault("ok", False)
        body.setdefault("error", f"bridge refused the request (HTTP {exc.code})")
        return body


def _call(cmd: dict, timeout: float = CALL_WAIT_S) -> dict:
    """One command, with the one safe re-send: a command the bridge proves never started.

    Dia suspends the extension's worker whenever the app is not in front, and the one-minute
    `keepalive` alarm brings it back. Measured 5 Dec 2026: `/health` read `pollers: 0` with
    `last_poll_seconds_ago: 265.9`, and a command sent in that window came back as nothing but
    `timeout waiting for extension`. A short recycle (a few seconds, which is normal) is worth
    waiting out; four minutes is not, and is left to the caller.

    The bridge publishes `started` and `withdrawn` with that timeout (`wait_result`), and
    `started: False` with `withdrawn: True` is its proof that no poller ever took the command.
    `enqueue` gives every request a fresh id, so the second send is a new command, not a replay
    of a half-run one — a command that MAY have run is never sent again.
    """
    payload = {"cmd": cmd, "timeout": timeout}
    res = _post("/request", payload, timeout + 10)
    if (
        not res.get("ok")
        and "timeout waiting for extension" in str(res.get("error") or "")
        and res.get("started") is False
        and res.get("withdrawn")
    ):
        res = _post("/request", payload, timeout + 10)
    return res


def main(argv: list[str]) -> int:
    if len(argv) < 2 or argv[1] in ("-h", "--help", "help"):
        print(__doc__)
        return 0
    mode = argv[1]

    if mode == "serve":
        serve()
        return 0

    if mode == "cmd":
        ctype = argv[2]
        args = json.loads(argv[3]) if len(argv) > 3 else {}
        res = _call({"type": ctype, **args})
        print(json.dumps(res, indent=1)[:6000])
        return 0 if res.get("ok") else 1

    if mode == "shot":
        out = argv[2] if len(argv) > 2 else "shot.png"
        res = _call({"type": "shot", "format": os.path.splitext(out)[1].lstrip(".") or "png"})
        if not res.get("ok"):
            print(json.dumps(res))
            return 1
        raw = base64.b64decode(res["result"].get("base64") or "")
        with open(out, "wb") as fh:
            fh.write(raw)
        print(f"saved {out} ({len(raw)} bytes)")
        return 0

    if mode == "eval":
        res = _call({"type": "eval", "expression": argv[2]})
        print(json.dumps(res.get("result", res), indent=1)[:6000])
        return 0 if res.get("ok") else 1

    print(f"unknown mode: {mode}")
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv))
