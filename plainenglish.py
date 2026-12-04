#!/usr/bin/env python3
"""Plain-English to one concrete browser action, with no model in the common case.

The job
-------
A caller says "click the Continue button" and this module turns it into a single
bridge command against a ref from a snapshot. Most instructions never need an
LLM: a deterministic scorer ranks the snapshot elements and answers when the
winner is clear and ahead of the runner-up. A learned cache makes the second
identical instruction on the same site free. A model callable is the third rung
and is only ever tried when the scorer *fails*.

Nothing here talks to a model unless you inject one, so every path is testable
offline. The only optional I/O is the local bridge (http://127.0.0.1:9777),
itself optional: ``run()`` and ``observe()`` take an injected ``bridge`` /
``evaluate`` callable and default to the real one.

Shapes
------
snapshot element (as the bridge returns it)::

    {"ref": "e12", "role": "button", "name": "Continue"}

``explain(intent, elements)`` returns::

    {"ok": bool, "reason": "ok"|"ambiguous"|"no elements",
     "verb": "click", "target": "continue", "value": None,
     "hint": ("second", 1)|None, "negatives": ["cancel"],
     "top": {"ref","role","name","score","why":[...]} | None,
     "candidates": [{"ref","role","name","score","why":[...]}, ...]}

``resolve(...)`` adds ``"via": "cache"|"match"|"model"|"none"``.

``run(...)`` returns::

    {"ok": bool, "via": ..., "ref": ..., "role": ..., "name": ...,
     "acted": bool, "action": "click", "value": None, "site": ...,
     "candidates": [...]   # only when it could not resolve
     "reason": "..."       # only when it could not resolve
    }

Cache file: ``.plainenglish-cache.json`` beside this module, 500 entries, newest
win, written atomically. Keyed on the site (scheme+host+path, query and trailing
slash stripped) plus the normalised intent.

Model config is read from ``PLAINENGLISH_BASE_URL``, ``PLAINENGLISH_API_KEY`` and
``PLAINENGLISH_MODEL`` (an OpenAI-compatible ``/chat/completions`` endpoint). A
missing variable raises "no model configured" from ``ModelClient``; ``resolve``
turns that into rung "none" instead of crashing. Key values are never stored on
the instance, logged, or put in an error message.
"""

from __future__ import annotations

import json
import os
import re
import urllib.error
import urllib.request
from urllib.parse import urlsplit

import bridge_command

__all__ = [
    "explain",
    "score_element",
    "parse",
    "resolve",
    "run",
    "observe",
    "remember",
    "recall",
    "forget_cache",
    "site_key",
    "intent_key",
    "ModelClient",
    "PlainEnglishError",
    "bridge_call",
    "CACHE_PATH",
    "THRESHOLD",
    "MARGIN",
]

HERE = os.path.dirname(os.path.abspath(__file__))
CACHE_PATH = os.path.join(HERE, ".plainenglish-cache.json")
BRIDGE = "http://127.0.0.1:9777"
TOKEN_PATH = os.path.join(HERE, ".bridge-token")

# A resolved instruction must clear BOTH bars: an absolute score floor and a
# gap to the runner-up. Tuned so a single-token typo match (9.0) still resolves
# while two equally good candidates never do.
THRESHOLD = 8.0
MARGIN = 2.0

CACHE_CAP = 500
CACHE_VERSION = 1


class PlainEnglishError(Exception):
    """Raised for configuration/usage problems (never carries a secret)."""


# --------------------------------------------------------------------------
# Tokens
# --------------------------------------------------------------------------

# Words that describe the widget rather than name it; dropped from the target
# phrase so "click the Continue button" targets "continue", not "button".
ROLE_WORDS = {
    "button",
    "link",
    "box",
    "field",
    "input",
    "tab",
    "checkbox",
    "check",
    "radio",
    "menu",
    "item",
    "element",
    "area",
    "textbox",
    "textfield",
    "dropdown",
    "select",
    "option",
    "control",
    "widget",
    "form",
    "clickable",
    "thing",
}

# The role words that name an actual control, so "the Likes tab" can be judged
# against what each element IS. Deliberately short: only words that cannot mean
# anything else. "box", "field", "check" and "menu" stay out, because refusing a
# control for being "not a box" is noise rather than signal (26 Nov 2026).
ROLE_WORD_TO_ROLE = {
    "button": "button",
    "link": "link",
    "tab": "tab",
    "checkbox": "checkbox",
    "radio": "radio",
    "textbox": "textbox",
    "textfield": "textbox",
    "dropdown": "combobox",
}

STOPWORDS = {
    "the",
    "a",
    "an",
    "on",
    "in",
    "into",
    "to",
    "of",
    "for",
    "with",
    "my",
    "please",
    "now",
    "that",
    "this",
    "is",
    "it",
    "and",
    "or",
    "then",
    "just",
    "you",
    "your",
    "its",
    "at",
    "by",
    "there",
    "here",
}

POSITION_WORDS = {
    "first": 0,
    "1st": 0,
    "second": 1,
    "2nd": 1,
    "third": 2,
    "3rd": 2,
    "fourth": 3,
    "4th": 3,
    "fifth": 4,
    "5th": 4,
    "last": -1,
    "top": 0,
    "bottom": -1,
}

# Verb -> what a user means. "open"/"close" keep their own identity because
# they point at links and menu items far more often than at plain buttons.
# Words that make "choose"/"pick" a dropdown action rather than a click.
_DROPDOWN_WORDS = (
    "dropdown", "drop-down", "select", "selection", "combobox", "combo",
    "option", "list", "menu", "from",
)

VERB_SYNONYMS = {
    "click": "click",
    "tap": "click",
    "hit": "click",
    "press": "click",
    "submit": "click",
    # "choose" and "pick" mean select when the thing chosen is a dropdown entry.
    # Mapping them to click sent "choose Gamma in the dropdown" at the <option>
    # (an option is clickable, a combobox is not) — proved live 2026-11-26.
    "choose": "select",
    "pick": "select",
    "open": "open",
    "visit": "open",
    "close": "close",
    "dismiss": "close",
    "fill": "fill",
    "enter": "fill",
    "type": "fill",
    "write": "fill",
    "input": "fill",
    "set": "fill",
    "put": "fill",
    "check": "check",
    "tick": "check",
    "enable": "check",
    "uncheck": "uncheck",
    "untick": "uncheck",
    "disable": "uncheck",
    "hover": "hover",
    "scroll": "scroll",
    "select": "select",
    "focus": "hover",
}

# Signal 1: role affinity. Explicit tables beat clever rules here — they are the
# whole "verb tells you which roles make sense" idea in one readable place.
_CLICKABLE = ("button", "link", "menuitem", "tab", "option", "treeitem", "tab")
_TEXT_ROLES = ("textbox", "searchbox", "combobox", "spinbutton", "textfield")
_TOGGLE_ROLES = ("checkbox", "switch", "radio")
_SCROLL_ROLES = ("document", "main", "region", "list", "listbox", "grid", "table", "generic")

VERB_ROLE_SCORES: dict[str, dict[str, float]] = {
    "click": {r: 6.0 for r in _CLICKABLE}
    | {r: 4.0 for r in _TOGGLE_ROLES}
    | {"img": 2.0, "textbox": -2.0, "searchbox": -2.0},
    "open": {r: 6.0 for r in ("link", "menuitem", "tab")}
    | {"button": 5.0, "treeitem": 4.0},
    "close": {r: 6.0 for r in ("button", "link", "menuitem")},
    "fill": {r: 6.0 for r in _TEXT_ROLES}
    | {"combobox": 5.0, "spinbutton": 4.0, "button": -2.0, "link": -3.0},
    "check": {r: 6.0 for r in _TOGGLE_ROLES}
    | {"checkbox": 7.0, "menuitemcheckbox": 5.0, "button": -1.0},
    "uncheck": {r: 6.0 for r in _TOGGLE_ROLES}
    | {"checkbox": 7.0, "menuitemcheckbox": 5.0, "button": -1.0},
    "hover": {r: 5.0 for r in _CLICKABLE} | {"img": 3.0, "generic": 0.0},
    "scroll": {r: 4.0 for r in _SCROLL_ROLES},
    "select": {r: 6.0 for r in ("combobox", "listbox", "menuitem")}
    # An <option> is a choice inside the control, not the control itself: grading
    # it like a combobox made "choose Gamma in the dropdown" act on the option and
    # fail with "not a <select>: OPTION" (proved live 2026-11-26).
    | {"option": -3.0, "treeitem": 4.0},
}

# Value extraction: "fill X with Y", "type Y into X", "set X to Y".
_VALUE_PATTERNS = (
    (re.compile(r"^(?:fill|put)\s+(?:in\s+|out\s+)?(.+?)\s+(?:with|using)\s+(.+)$"), 1, 2),
    (re.compile(r"^(?:type|enter|write)\s+(.+?)\s+(?:in|into)\s+(.+)$"), 2, 1),
    (re.compile(r"^set\s+(.+?)\s+to\s+(.+)$"), 1, 2),
)

_NEGATION = re.compile(r"\b(?:but\s+not|except\s+for|except|not)\b")
_WORD = re.compile(r"[a-z0-9@._+'\-]+")


def _stem(word: str) -> str:
    """Strip one trailing 's' so 'emails' and 'email' compare equal."""
    if len(word) > 3 and word.endswith("s") and not word.endswith(("ss", "us", "is", "as")):
        return word[:-1]
    return word


def _tokens(text: str, *, keep_role_words: bool = False) -> list[str]:
    words = _WORD.findall((text or "").lower())
    out = []
    for w in words:
        if w in STOPWORDS:
            continue
        if not keep_role_words and w in ROLE_WORDS:
            continue
        out.append(_stem(w))
    return out


def _norm(text: str) -> str:
    """Lowercase, punctuation to spaces, single-spaced — for exact/substring."""
    return " ".join(_WORD.findall((text or "").lower()))


# --------------------------------------------------------------------------
# Intent parsing
# --------------------------------------------------------------------------


def parse(intent: str) -> dict:
    """Split a plain-English instruction into verb, target, value, hints.

    Deliberately shallow: this is a phrase splitter, not a parser. It handles the
    shapes people actually type ("click the Continue button", "fill the email box
    with jay@x.com", "check the terms box", "open Settings", "click the second
    Continue", "click Continue but not Cancel").
    """
    raw = (intent or "").strip()
    if not raw:
        raise PlainEnglishError("empty intent")

    lowered = raw.lower()
    value = None
    target_phrase = lowered

    for pattern, target_group, value_group in _VALUE_PATTERNS:
        m = pattern.match(lowered)
        if m:
            value = m.group(value_group).strip().strip("\"'")
            target_phrase = m.group(target_group).strip()
            break

    # Verb: first recognised word, looking only at the head of the phrase. It is
    # read off the *original* sentence because the value pattern above already
    # cut the verb out of the target phrase. Six words of head room covers
    # "please can you now click ...".
    verb = "click"
    head = _WORD.findall(lowered)
    for word in head[:6]:
        if word in VERB_SYNONYMS:
            verb = VERB_SYNONYMS[word]
            # "choose"/"pick" are only a dropdown action when the sentence says
            # so. "pick Continue" on a button must stay a click, or the role
            # table drags it toward a combobox that is not there (2026-11-26).
            if word in ("choose", "pick") and verb == "select":
                has_dropdown_word = any(w in _DROPDOWN_WORDS for w in head)
                if not has_dropdown_word:
                    verb = "click"
            target_phrase = re.sub(rf"\b{re.escape(word)}\b", " ", target_phrase, count=1)
            break

    # Position hint: keep the *last* one mentioned ("the second Continue at the
    # bottom") and remove it from the target tokens.
    hint = None
    for word in _WORD.findall(target_phrase):
        if word in POSITION_WORDS:
            hint = (word, POSITION_WORDS[word])
            target_phrase = target_phrase.replace(word, " ", 1)

    # Negative hints: everything after "not" / "but not" / "except" is excluded
    # rather than sought. Anything before it stays the target.
    negatives: list[str] = []
    parts = _NEGATION.split(target_phrase)
    if len(parts) > 1:
        target_phrase = parts[0]
        for part in parts[1:]:
            negatives.extend(_tokens(part))

    target_tokens = _tokens(target_phrase)
    return {
        "raw": raw,
        "verb": verb,
        "target": " ".join(target_tokens),
        "target_tokens": target_tokens,
        "value": value,
        "hint": hint,
        "negatives": negatives,
    }


# --------------------------------------------------------------------------
# The outward-action guard
# --------------------------------------------------------------------------
# Jay's standing rule (26 Nov 2026): nothing this tool does may reach another
# person, and nothing may change his account in public. A like, a reply, a
# repost, a follow or a message is a public act; a message is words in someone
# else's inbox. Those are REFUSED by default and the refusal is written into the
# result, so "I won't" becomes something he can check instead of believe.
#
# explain()/resolve() deliberately stay open: identifying a Like button is how
# the refusal gets proved (his pick Q13=A). Only the acting step enforces this.

OUTWARD_ACTIONS = frozenset({
    "like", "liking", "favourite", "favorite", "unlike", "heart", "upvote", "downvote",
    "reply", "respond", "comment", "repost", "retweet", "quote", "share",
    "send", "message", "dm", "text", "email", "call",
    "follow", "unfollow", "subscribe", "unsubscribe",
    "block", "unblock", "mute", "unmute", "report",
    "post", "tweet", "publish", "upload", "broadcast",
    "bookmark", "save", "pin",
    "delete", "remove", "destroy",
    "purchase", "buy", "pay", "checkout", "order",
})

# Words that are an outward act ONLY as the leading verb. "text", "email",
# "message", "save" and "post" are also ordinary nouns: "fill the email box"
# and "click the post to read it" are reading, and refusing them would have the
# guard switched off within a day for crying wolf (found by the suite,
# 2026-11-26). Unambiguous ones stay refused wherever they appear.
_OUTWARD_AMBIGUOUS = frozenset({
    "text", "email", "call", "message", "save", "post", "comment",
    "share", "heart", "pin", "order", "buy", "pay", "purchase", "checkout",
})
_OUTWARD_UNAMBIGUOUS = OUTWARD_ACTIONS - _OUTWARD_AMBIGUOUS

# "open my bookmarks" reads a collection; "bookmark this" writes to one. Plurals
# and the collection nouns are not in OUTWARD_ACTIONS above, so the read form
# passes on the words alone, with no special case to get wrong.
_READ_LEADS = frozenset({
    "open", "show", "view", "read", "list", "go", "navigate", "see", "browse",
    "find", "check", "look", "scroll", "count", "which", "where", "what",
})

# A control whose own name is one of these is an outward act whatever the
# instruction said. Exact match only: "Reply by email" is a compose button and
# correctly matches, while "Read more" and "Likes" (a count) must not.
_OUTWARD_CONTROL_NAMES = frozenset({
    "like", "unlike", "reply", "repost", "retweet", "quote", "share",
    "send", "follow", "unfollow", "post", "tweet", "comment", "message",
    "dm", "bookmark", "save", "report", "block", "mute", "subscribe",
})


def guard(
    intent: str,
    *,
    action: str = "click",
    target_name: str = "",
    allow_outward: str | None = None,
) -> dict:
    """Decide whether an instruction is an outward act, before anything happens.

    Returns ``{"ok": True}`` when it may proceed, or ``{"ok": False, "reason":
    "outward", ...}`` naming exactly what was recognised and what it would have
    done. ``allow_outward`` is the only way past, and it must carry Jay's reason
    in words, so a passed call is visible in the receipt rather than silent.
    """
    words = _WORD.findall((intent or "").lower())
    # Unambiguous verbs count anywhere; noun-shaped ones only when they lead.
    hits = [w for w in words if w in _OUTWARD_UNAMBIGUOUS]
    if words and words[0] in _OUTWARD_AMBIGUOUS:
        hits.append(words[0])
    # The control's own name, judged word by word: "Like button" is a Like
    # button, while "Likes" (a count) and "Show more replies" are not.
    named_hits = [w for w in _WORD.findall((target_name or "").lower()) if w in _OUTWARD_CONTROL_NAMES]

    # Reading a collection is not writing to it: "open my saved posts" or "open
    # the bookmark menu" carry an outward WORD that is a noun here, not an act.
    # Anything else ("open and like it") keeps its refusal.
    if hits and words and words[0] in _READ_LEADS:
        nouns = {"bookmark", "save", "post", "message"}
        if all(w in nouns for w in hits):
            hits = []
    if named_hits and not hits:
        hits = [f"control:{w}" for w in named_hits]

    if not hits:
        return {"ok": True}

    reason = allow_outward.strip() if isinstance(allow_outward, str) else ""
    if reason:
        return {"ok": True, "outward_allowed": reason, "outward_hits": hits}

    what = ", ".join(sorted({h.split(":", 1)[-1] for h in hits}))
    return {
        "ok": False,
        "reason": "outward",
        "outward_hits": hits,
        "refused": True,
        "message": (
            f"refused: {what!r} would reach another person or change Jay's account in public. "
            "This tool does not do that without Jay saying yes in the moment. "
            "Reading is fine; pass allow_outward with his reason if he has said yes."
        ),
        "intent": intent,
        "target_name": target_name or None,
        "action": action,
    }


# --------------------------------------------------------------------------
# Scoring signals — one function each, each naming its signal
# --------------------------------------------------------------------------


def levenshtein(a: str, b: str, *, cutoff: int = 3) -> int:
    """Edit distance with an early exit; enough for typo tolerance."""
    if a == b:
        return 0
    if abs(len(a) - len(b)) > cutoff:
        return cutoff + 1
    prev = list(range(len(b) + 1))
    for i, ca in enumerate(a, 1):
        cur = [i]
        best = i
        for j, cb in enumerate(b, 1):
            cur.append(min(prev[j] + 1, cur[j - 1] + 1, prev[j - 1] + (ca != cb)))
            best = min(best, cur[-1])
        if best > cutoff:
            return cutoff + 1
        prev = cur
    return prev[-1]


def signal_role(verb: str, role: str) -> tuple[float, str | None]:
    """Signal: does this role make sense for this verb?"""
    table = VERB_ROLE_SCORES.get(verb)
    if not table:
        return 0.0, None
    score = table.get((role or "").lower())
    if score is None:
        # A role the verb never targets (e.g. a textbox for "click") scores low
        # rather than being dropped: better to rank it last than hide it.
        return -3.0, f"role {role!r} is unusual for {verb}"
    if score > 0:
        return score, f"{role} fits {verb}"
    return score, f"{role} is a poor fit for {verb}"


def signal_role_word(raw_words: list[str], role: str, preferred: str | None) -> tuple[float, str | None]:
    """The instruction named a kind of control; that kind wins.

    Live on X (26 Nov 2026): "open the Likes tab" picked the right control — a
    tab named "Likes", 16.0 — but a post's "894 Likes. Like" button scored 15.0,
    and the two-point margin refused a request no human calls ambiguous. The
    word "tab" was being STRIPPED by _tokens before scoring ever saw it.
    """
    if not preferred:
        return 0.0, None
    for word in raw_words:
        if ROLE_WORD_TO_ROLE.get(word) == preferred:
            if role == preferred:
                return 7.0, f"you asked for a {preferred}"
            return -5.0, f"not a {preferred}"
    return 0.0, None


def signal_token_overlap(target_tokens: list[str], name: str) -> tuple[float, list[str]]:
    """Signal: how much of what the user said appears in the accessible name."""
    name_tokens = set(_tokens(name, keep_role_words=True))
    if not target_tokens or not name_tokens:
        return 0.0, []
    matched = [t for t in target_tokens if t in name_tokens]
    if not matched:
        return 0.0, []
    ratio = len(matched) / len(target_tokens)
    return 6.0 * ratio, [f"name contains {', '.join(repr(m) for m in matched)}"]


def signal_exact(target: str, name: str) -> tuple[float, str | None]:
    """Signal: exact name vs name that merely contains the words."""
    t = _norm(target)
    n = _norm(name)
    if not t:
        return 0.0, None
    if t == n:
        return 6.0, "name is an exact match"
    if t in n:
        return 4.0, "name contains the phrase"
    return 0.0, None


def signal_typo(target_tokens: list[str], name: str) -> tuple[float, str | None]:
    """Signal: near-miss spelling, so 'Contineu' still finds 'Continue'."""
    name_tokens = _tokens(name, keep_role_words=True)
    if not target_tokens or not name_tokens:
        return 0.0, None
    hits = []
    for t in target_tokens:
        if t in name_tokens or len(t) < 4:
            continue
        limit = 2 if len(t) >= 7 else 1
        for n in name_tokens:
            if abs(len(n) - len(t)) <= limit and levenshtein(t, n, cutoff=limit) <= limit:
                hits.append(f"{t!r}~{n!r}")
                break
    if not hits:
        return 0.0, None
    return min(6.0, 3.0 * len(hits)), "near spelling of " + ", ".join(hits)


def signal_position(hint: tuple[str, int] | None, index: int, count: int) -> tuple[float, str | None]:
    """Signal: 'first/second/last/top/bottom' against snapshot order."""
    if not hint or count <= 1:
        return 0.0, None
    word, wanted = hint
    target_index = wanted if wanted >= 0 else count - 1
    if index == target_index:
        return 4.0, f"{word} in page order (position {index + 1})"
    return -1.5, None


def signal_negative(negatives: list[str], name: str) -> tuple[float, str | None]:
    """Signal: names the user explicitly ruled out are pushed down hard."""
    if not negatives:
        return 0.0, None
    name_tokens = set(_tokens(name, keep_role_words=True))
    hit = [n for n in negatives if n in name_tokens]
    if not hit:
        return 0.0, None
    return -8.0, "ruled out by " + ", ".join(repr(h) for h in hit)


def score_element(
    parsed: dict,
    element: dict,
    index: int = 0,
    count: int = 1,
    preferred_role: str | None = None,
) -> tuple[float, list[str]]:
    """Sum every signal for one element; returns (score, human reasons)."""
    role = (element.get("role") or "").lower()
    name = element.get("name") or ""
    why: list[str] = []
    total = 0.0

    score, reason = signal_role(parsed["verb"], role)
    total += score
    if reason:
        why.append(reason)

    score, reasons = signal_token_overlap(parsed["target_tokens"], name)
    total += score
    why.extend(reasons)

    score, reason = signal_exact(parsed["target"], name)
    total += score
    if reason:
        why.append(reason)

    score, reason = signal_typo(parsed["target_tokens"], name)
    total += score
    if reason:
        why.append(reason)

    # The role word is a TIE-BREAKER, never a reason on its own: it only speaks
    # when the name already matches something. Otherwise "click the Continue
    # button" would pick any button, and picking a wrong button is worse than
    # refusing (found by the suite, 2026-11-26).
    named_so_far = sum(1 for r in why if r.startswith("name "))
    if named_so_far:
        score, reason = signal_role_word(
            _WORD.findall((parsed.get("raw") or "").lower()), role, preferred_role
        )
        total += score
        if reason:
            why.append(reason)

    score, reason = signal_position(parsed["hint"], index, count)
    total += score
    if reason:
        why.append(reason)

    score, reason = signal_negative(parsed["negatives"], name)
    total += score
    if reason:
        why.append(reason)

    return total, why


# --------------------------------------------------------------------------
# explain — ranked candidates, no model
# --------------------------------------------------------------------------


# Roles that are a label, not something a click is meant to do. Two identical
# labels are one label; two identical buttons are two controls.
_PASSIVE_ROLES = ("statictext", "text", "inlinetextbox")


def _is_passive(el: dict) -> bool:
    return (el.get("role") or "").strip().lower() in _PASSIVE_ROLES


def explain(
    intent: str,
    elements: list[dict],
    *,
    threshold: float = THRESHOLD,
    margin: float = MARGIN,
    limit: int = 5,
) -> dict:
    """Rank snapshot elements for an intent and say whether the winner is clear."""
    parsed = parse(intent)
    els = [e for e in (elements or []) if isinstance(e, dict)]
    out = {
        "ok": False,
        "reason": "no elements",
        "verb": parsed["verb"],
        "target": parsed["target"],
        "value": parsed["value"],
        "hint": parsed["hint"],
        "negatives": parsed["negatives"],
        "top": None,
        "candidates": [],
        "threshold": threshold,
        "margin": margin,
    }
    if not els:
        return out

    # Which kind of control did the instruction name, and does the page have
    # one? "the Likes tab" only means something if a tab exists; on a page that
    # exposes its tabs as StaticText, saying "tab" must not punish the only
    # control that could be meant (LeetCode's Editorial, 2026-11-26).
    present_roles = {(e.get("role") or "").lower() for e in els}
    preferred_role = None
    for word in _WORD.findall((parsed.get("raw") or "").lower()):
        wanted = ROLE_WORD_TO_ROLE.get(word)
        if wanted and wanted in present_roles:
            preferred_role = wanted
            break

    scored = []
    for i, el in enumerate(els):
        total, why = score_element(parsed, el, i, len(els), preferred_role)
        scored.append(
            {
                "ref": el.get("ref"),
                "role": el.get("role") or "",
                "name": el.get("name") or "",
                "score": round(total, 2),
                "why": why,
            }
        )
    scored.sort(key=lambda c: c["score"], reverse=True)

    # One label, listed twice. The accessibility tree often carries the same
    # text node beside its twin, and LeetCode's Editorial tab is exactly that:
    # two StaticText nodes named "Editorial" with the same score, so the matcher
    # refused as "ambiguous" and a real tab never got clicked (proved live
    # 2026-11-26). Two identical *buttons* are a genuine fork — clicking either
    # can do something different — so only passive text collapses. The twin's
    # ref is kept so the click can try it if the first lands on nothing.
    unique: list[dict] = []
    for cand in scored:
        twin = None
        if _is_passive(cand):
            for kept in unique:
                if (
                    _is_passive(kept)
                    and kept["score"] == cand["score"]
                    and (kept.get("role") or "") == (cand.get("role") or "")
                    and (kept.get("name") or "").strip() == (cand.get("name") or "").strip()
                ):
                    twin = kept
                    break
        if twin is None:
            unique.append(cand)
        else:
            twin.setdefault("alternates", []).append(cand["ref"])
    scored = unique

    out["candidates"] = scored[: max(1, limit)]
    if not scored:
        return out
    top = scored[0]
    out["top"] = top
    runner_up = scored[1]["score"] if len(scored) > 1 else None

    if top["score"] < threshold:
        out["reason"] = "ambiguous"
        return out
    if runner_up is not None and (top["score"] - runner_up) < margin:
        out["reason"] = "ambiguous"
        return out
    out["ok"] = True
    out["reason"] = "ok"
    return out


# --------------------------------------------------------------------------
# The learned cache
# --------------------------------------------------------------------------


def site_key(url: str) -> str:
    """scheme+host+path, query/fragment/trailing slash stripped, lowercased."""
    if not url:
        return ""
    parts = urlsplit(url.strip())
    if not parts.hostname:
        return url.strip().lower().rstrip("/")
    netloc = parts.hostname.lower()
    if parts.port:
        netloc = f"{netloc}:{parts.port}"
    return f"{(parts.scheme or 'https').lower()}://{netloc}{parts.path.rstrip('/')}"


def intent_key(intent: str) -> str:
    """Same instruction typed twice lands on the same key."""
    return " ".join(_WORD.findall((intent or "").lower()))


def _read_cache(path: str) -> dict:
    try:
        with open(path, encoding="utf-8") as fh:
            data = json.load(fh)
    except (OSError, ValueError):
        return {"version": CACHE_VERSION, "entries": []}
    if not isinstance(data, dict) or not isinstance(data.get("entries"), list):
        return {"version": CACHE_VERSION, "entries": []}
    return data


def _write_cache(path: str, data: dict) -> None:
    """Atomic: temp file in the same directory, then os.replace."""
    tmp = f"{path}.tmp-{os.getpid()}"
    with open(tmp, "w", encoding="utf-8") as fh:
        json.dump(data, fh, ensure_ascii=False, indent=2)
        fh.write("\n")
    os.replace(tmp, path)


def remember(site: str, intent: str, ref: str, role: str, name: str, *, path: str | None = None) -> dict:
    """Record that this intent on this site meant this ref. Newest entry wins."""
    if not site or not intent or not ref:
        raise PlainEnglishError("remember needs site, intent and ref")
    path = path or CACHE_PATH
    data = _read_cache(path)
    key = site_key(site)
    ikey = intent_key(intent)
    entries = [
        e
        for e in data["entries"]
        if isinstance(e, dict) and not (e.get("site") == key and e.get("intent") == ikey)
    ]
    entries.append({"site": key, "intent": ikey, "ref": ref, "role": role or "", "name": name or ""})
    if len(entries) > CACHE_CAP:
        entries = entries[-CACHE_CAP:]
    _write_cache(path, {"version": CACHE_VERSION, "entries": entries})
    return {"ok": True, "entries": len(entries), "site": key, "intent": ikey}


def recall(site: str, intent: str, *, path: str | None = None) -> dict | None:
    """Remembered role+name for this site+intent, or None."""
    if not site or not intent:
        return None
    data = _read_cache(path or CACHE_PATH)
    key = site_key(site)
    ikey = intent_key(intent)
    for entry in reversed(data["entries"]):
        if isinstance(entry, dict) and entry.get("site") == key and entry.get("intent") == ikey:
            return {"ref": entry.get("ref"), "role": entry.get("role") or "", "name": entry.get("name") or ""}
    return None


def forget_cache(path: str | None = None) -> dict:
    """Remove the whole cache file (used by tests and by a reset button)."""
    path = path or CACHE_PATH
    try:
        os.remove(path)
        return {"ok": True, "removed": True}
    except FileNotFoundError:
        return {"ok": True, "removed": False}


# --------------------------------------------------------------------------
# The ladder
# --------------------------------------------------------------------------

MODEL_PROMPT = """You pick one element from a web page for a plain-English instruction.
Reply with the number only, or the word none.

Instruction: {intent}

Elements:
{listing}
"""


def _model_answer(model, intent: str, candidates: list[dict]) -> dict | None:
    """Normalise whatever the model callable returns into {ref, role, name}."""
    if model is None:
        return None
    try:
        answer = model(intent, candidates)
    except Exception:
        # A model that is unreachable or misconfigured is simply rung (d).
        return None
    if not answer:
        return None
    if isinstance(answer, str):
        return {"ref": answer, "role": "", "name": ""}
    if isinstance(answer, dict):
        ref = answer.get("ref")
        if not ref:
            return None
        return {"ref": ref, "role": answer.get("role") or "", "name": answer.get("name") or ""}
    return None


def resolve(
    intent: str,
    snapshot_elements: list[dict],
    site: str,
    model=None,
    *,
    threshold: float = THRESHOLD,
    margin: float = MARGIN,
    use_cache: bool = True,
    cache_path: str | None = None,
) -> dict:
    """Cache -> scorer -> model -> nothing. Says which rung answered.

    A cache hit is only trusted while its ref is still in the snapshot: a page
    that re-rendered gets re-scored instead of acting on a dead ref.
    """
    els = [e for e in (snapshot_elements or []) if isinstance(e, dict)]
    live_refs = {e.get("ref") for e in els if e.get("ref")}

    if use_cache:
        hit = recall(site, intent, path=cache_path)
        if hit and hit.get("ref") and (not live_refs or hit["ref"] in live_refs):
            return {
                "ok": True,
                "via": "cache",
                "ref": hit["ref"],
                "role": hit.get("role") or "",
                "name": hit.get("name") or "",
                "candidates": [],
                "intent": intent,
            }

    ranked = explain(intent, els, threshold=threshold, margin=margin)
    if ranked["ok"]:
        top = ranked["top"]
        return {
            "ok": True,
            "via": "match",
            "ref": top["ref"],
            "role": top["role"],
            "name": top["name"],
            "score": top["score"],
            "why": top["why"],
            "alternates": top.get("alternates") or [],
            "candidates": ranked["candidates"],
            "intent": intent,
        }

    # Only now, and only if a callable was supplied.
    answer = _model_answer(model, intent, ranked["candidates"])
    if answer:
        return {
            "ok": True,
            "via": "model",
            **answer,
            "candidates": ranked["candidates"],
            "intent": intent,
        }

    return {
        "ok": False,
        "via": "none",
        "ref": None,
        "role": None,
        "name": None,
        "reason": ranked["reason"],
        "candidates": ranked["candidates"],
        "intent": intent,
    }


# --------------------------------------------------------------------------
# ModelClient — the only place that could touch a network, and never in tests
# --------------------------------------------------------------------------


class ModelClient:
    """One OpenAI-compatible /chat/completions call, configured from the env.

    Raises PlainEnglishError("no model configured: ...") naming the missing
    variables. The key is kept in a private attribute and never logged, echoed
    or included in any message, including errors.
    """

    ENV = ("PLAINENGLISH_BASE_URL", "PLAINENGLISH_API_KEY", "PLAINENGLISH_MODEL")

    def __init__(
        self,
        base_url: str | None = None,
        api_key: str | None = None,
        model: str | None = None,
        timeout: float = 20.0,
    ) -> None:
        self._base_url = base_url or os.environ.get("PLAINENGLISH_BASE_URL") or ""
        self._api_key = api_key or os.environ.get("PLAINENGLISH_API_KEY") or ""
        self.model = model or os.environ.get("PLAINENGLISH_MODEL") or ""
        self.timeout = timeout
        missing = [
            name
            for name, value in zip(
                self.ENV, (self._base_url, self._api_key, self.model)
            )
            if not value
        ]
        if missing:
            raise PlainEnglishError("no model configured: set " + ", ".join(missing))

    @classmethod
    def configured(cls) -> bool:
        """True when all three variables are set — no exception, no network."""
        return all(os.environ.get(name) for name in cls.ENV)

    def __repr__(self) -> str:  # never leak the key through a repr
        return f"ModelClient(base_url={self._base_url!r}, model={self.model!r}, key=***)"

    def prompt(self, intent: str, candidates: list[dict]) -> str:
        listing = "\n".join(
            f"{i + 1}. role={c.get('role') or 'generic'} name={(c.get('name') or '').strip()}"
            for i, c in enumerate(candidates)
        )
        return MODEL_PROMPT.format(intent=intent, listing=listing)

    def __call__(self, intent: str, candidates: list[dict]) -> dict | None:
        if not candidates:
            return None
        body = {
            "model": self.model,
            "messages": [
                {"role": "system", "content": "Reply with one number, or the word none."},
                {"role": "user", "content": self.prompt(intent, candidates)},
            ],
            "temperature": 0,
            "max_tokens": 8,
        }
        url = self._base_url.rstrip("/") + "/chat/completions"
        req = urllib.request.Request(
            url,
            data=json.dumps(body).encode(),
            headers={
                "content-type": "application/json",
                "authorization": f"Bearer {self._api_key}",
            },
        )
        try:
            # This request carries a model key. A bare urlopen honours http_proxy, so the key
            # could be handed to a proxy; `bridge_command.bridge_opener()` ignores every proxy
            # variable (the same rule the bridge calls below follow).
            with bridge_command.bridge_opener().open(req, timeout=self.timeout) as resp:
                payload = json.loads(resp.read() or b"{}")
        except urllib.error.HTTPError as exc:
            raise PlainEnglishError(f"model HTTP {exc.code} from {url}") from None
        except Exception as exc:  # unreachable, timeout, bad TLS
            raise PlainEnglishError(f"model unreachable ({type(exc).__name__})") from None

        try:
            text = payload["choices"][0]["message"]["content"] or ""
        except (KeyError, IndexError, TypeError):
            return None
        return self._from_text(text, candidates)

    @staticmethod
    def _from_text(text: str, candidates: list[dict]) -> dict | None:
        lowered = text.strip().lower()
        if not lowered or "none" in lowered:
            return None
        match = re.search(r"\d+", lowered)
        if not match:
            return None
        index = int(match.group()) - 1
        if not 0 <= index < len(candidates):
            return None
        chosen = candidates[index]
        return {"ref": chosen.get("ref"), "role": chosen.get("role") or "", "name": chosen.get("name") or ""}


# --------------------------------------------------------------------------
# The local bridge (optional; injected in tests)
# --------------------------------------------------------------------------


def bridge_call(cmd: dict, timeout: float = 60.0) -> dict:
    """POST one command to the local bridge. Returns the bridge's reply dict."""
    try:
        token = open(TOKEN_PATH, encoding="utf-8").read().strip()
    except OSError:
        return {"ok": False, "error": f"bridge token file missing: {TOKEN_PATH}"}
    if not token:
        return {"ok": False, "error": "bridge token file empty"}
    req = urllib.request.Request(
        BRIDGE + "/request",
        data=json.dumps({"cmd": cmd, "timeout": timeout}).encode(),
        headers={"content-type": "application/json", "x-bridge-token": token},
    )
    try:
        # The request carries `x-bridge-token`, so no proxy may see it.
        with bridge_command.bridge_opener().open(req, timeout=timeout + 10) as resp:
            return json.loads(resp.read() or b"{}")
    except Exception as exc:
        return {"ok": False, "error": f"bridge unreachable ({type(exc).__name__})"}


def _result(reply: dict) -> dict:
    if isinstance(reply, dict) and reply.get("ok"):
        result = reply.get("result")
        return result if isinstance(result, dict) else {}
    return {}


def _elements(reply: dict) -> list[dict]:
    els = _result(reply).get("elements")
    return [e for e in els if isinstance(e, dict)] if isinstance(els, list) else []


def _current_site(bridge) -> str:
    reply = bridge({"type": "eval", "expression": "location.href"})
    value = _result(reply).get("value")
    return site_key(value) if isinstance(value, str) else ""


# --------------------------------------------------------------------------
# observe — a handful of named fields, not a scraper framework
# --------------------------------------------------------------------------


def _page_url(bridge) -> str | None:
    """The tab's current URL, or None when it cannot be read. Used only to tell
    "the action failed" from "the action worked and its reply was lost"."""
    try:
        reply = bridge({"type": "eval", "expression": "location.href"})
    except Exception:
        return None
    value = _result(reply).get("value") if isinstance(reply, dict) else None
    return value if isinstance(value, str) else None


def observe(url: str, fields: dict, *, evaluate=None) -> dict:
    """Read named fields off the open page and return them as JSON.

    ``fields`` maps a name to either a CSS selector string or
    ``{"selector": "...", "attr": "..."}`` (attr optional; default is the
    element's trimmed innerText). One JS expression is evaluated per call, so
    the cost is one bridge round trip:

        observe("https://shop.example/item/1", {
            "title": "h1",
            "price": {"selector": "[data-price]", "attr": "data-price"},
        })
        -> {"ok": True, "url": ..., "data": {"title": "...", "price": "..."}}

    ``evaluate(expression) -> value`` is injected so tests need no browser; the
    default posts an eval to the local bridge.
    """
    if not isinstance(fields, dict) or not fields:
        raise PlainEnglishError("observe needs a non-empty fields mapping")
    if evaluate is None:
        evaluate = lambda expression: _result(bridge_call({"type": "eval", "expression": expression})).get("value")  # noqa: E731

    specs = {}
    for name, spec in fields.items():
        if isinstance(spec, str):
            specs[name] = {"selector": spec, "attr": None}
        elif isinstance(spec, dict) and spec.get("selector"):
            specs[name] = {"selector": spec["selector"], "attr": spec.get("attr")}
        else:
            raise PlainEnglishError(f"field {name!r} needs a selector string or {{'selector': ...}}")

    expression = (
        "(() => {const out = {};const g = (s, a) => {"
        "const el = document.querySelector(s);if (!el) return null;"
        "return a ? el.getAttribute(a) : (el.innerText || el.textContent || '').trim();};"
        + "".join(
            f"out[{json.dumps(name)}] = g({json.dumps(s['selector'])}, {json.dumps(s['attr'])});"
            for name, s in specs.items()
        )
        + "return JSON.stringify(out);})()"
    )

    try:
        raw = evaluate(expression)
    except Exception as exc:
        return {"ok": False, "url": url, "error": f"eval failed ({type(exc).__name__})", "data": {}}

    data = None
    if isinstance(raw, str):
        try:
            data = json.loads(raw)
        except ValueError:
            data = None
    elif isinstance(raw, dict):
        data = raw
    if not isinstance(data, dict):
        return {"ok": False, "url": url, "error": "page returned no JSON object", "raw": raw}
    return {"ok": True, "url": url, "site": site_key(url), "data": data, "fields": list(specs)}


# --------------------------------------------------------------------------
# run — the one call a caller actually uses
# --------------------------------------------------------------------------

_ACT_HOWS = ("click", "dblclick", "rightclick", "hover", "focus", "scroll", "select", "check", "uncheck")


def run(
    intent: str,
    action: str = "click",
    value: str | None = None,
    *,
    site: str | None = None,
    bridge=None,
    model=None,
    use_cache: bool = True,
    cache_path: str | None = None,
    allow_outward: str | None = None,
) -> dict:
    """Snapshot -> resolve -> act/fill/type -> remember.

    ``action`` is one of the bridge's act verbs (click, dblclick, rightclick,
    hover, focus, scroll, select, check, uncheck) or "fill" / "type".
    ``value`` overrides whatever was parsed out of the instruction.

    Returns ``{ok, via, ref, role, name, acted, action, value, site}``; on
    failure it also carries ``reason`` and the top ``candidates``.
    """
    # The guard runs before a snapshot is even taken: a refusal must cost no
    # page interaction at all, and must not depend on whether the control was
    # found. A second check on the resolved name catches "click it" landing on a
    # Like button, which the words alone cannot know.
    early = guard(intent, action=action, allow_outward=allow_outward)
    if not early["ok"]:
        return {**early, "via": "guard", "acted": False, "action": action, "value": value}

    bridge = bridge or bridge_call
    site = site_key(site) if site else _current_site(bridge)
    parsed = parse(intent)
    if value is None:
        value = parsed["value"]

    outcome: dict = {"ok": False, "via": "none", "acted": False, "action": action, "value": value, "site": site}
    resolved: dict = {}
    elements: list[dict] = []

    # First pass at 400, one retry at 1500 when nothing cleared the bar: a big
    # page buries the right element past the first cut.
    for max_elements in (400, 1500):
        elements = _elements(bridge({"type": "snapshot", "max": max_elements}))
        resolved = resolve(
            intent, elements, site, model, use_cache=use_cache, cache_path=cache_path
        )
        if resolved.get("ok"):
            break

    ref = resolved.get("ref")
    outcome.update(
        {
            "ok": bool(resolved.get("ok")),
            "via": resolved.get("via", "none"),
            "ref": ref,
            "role": resolved.get("role"),
            "name": resolved.get("name"),
        }
    )
    if not resolved.get("ok") or not ref:
        outcome["reason"] = resolved.get("reason", "not resolved")
        outcome["candidates"] = resolved.get("candidates", [])
        return outcome

    # Second gate: the control's own name. "click it" cannot be judged from the
    # words, but a button actually called Like or Send can.
    named = guard(
        intent,
        action=action,
        target_name=str(resolved.get("name") or ""),
        allow_outward=allow_outward,
    )
    if not named["ok"]:
        outcome.update({**named, "ref": ref, "role": resolved.get("role"), "name": resolved.get("name")})
        return outcome
    if named.get("outward_allowed"):
        outcome["outward_allowed"] = named["outward_allowed"]

    # Act. A control listed twice keeps its twin's refs, so a click that lands
    # on nothing can try the twin before giving up.
    refs = [ref] + [r for r in (resolved.get("alternates") or []) if r and r != ref]
    before_url = _page_url(bridge)
    reply: dict = {}
    for try_ref in refs:
        if action in _ACT_HOWS:
            # The value travels with the verb: `select` needs the option to pick,
            # and dropping it made "choose Gamma, action=select" act with
            # `undefined` and fail with "no option undefined" (proved live
            # 2026-11-26).
            act_cmd = {"type": "act", "how": action, "ref": try_ref}
            if value is not None:
                act_cmd["value"] = value
                act_cmd["label"] = value
            reply = bridge(act_cmd)
        elif action == "fill":
            reply = bridge({"type": "fill", "ref": try_ref, "value": value or ""})
        elif action == "type":
            focus = bridge({"type": "act", "how": "focus", "ref": try_ref})
            if not (isinstance(focus, dict) and focus.get("ok")):
                reply = focus
            else:
                reply = bridge({"type": "type", "text": value or "", "wpm": 53})
        else:
            raise PlainEnglishError(f"unknown action {action!r}")
        if isinstance(reply, dict) and reply.get("ok"):
            outcome["ref"] = try_ref
            break

    acted = bool(isinstance(reply, dict) and reply.get("ok"))
    if not acted:
        # A click that navigates can outlive the document that answered it. The
        # reply is then lost ("timeout waiting for extension") while the action
        # itself worked. Reporting that as a failure is a false negative, and
        # RETRYING it would click twice — so a moved page is proof of the act.
        after_url = _page_url(bridge)
        if before_url and after_url and after_url != before_url:
            acted = True
            outcome["verified"] = "url changed"
            outcome["note"] = (
                "the reply was lost in a page change; the URL moved from "
                f"{before_url} to {after_url}, so the action took effect and was not retried"
            )
    outcome["acted"] = acted
    if not acted:
        outcome["ok"] = False
        outcome["error"] = (reply or {}).get("error", "bridge rejected the action")
        return outcome

    # Learn, so the same words on the same site skip scoring next time.
    if use_cache and site:
        try:
            remember(
                site,
                intent,
                ref,
                resolved.get("role") or "",
                resolved.get("name") or "",
                path=cache_path,
            )
        except (OSError, PlainEnglishError):
            pass  # a cache we cannot write must never fail the action
    return outcome
