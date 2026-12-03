#!/usr/bin/env python3
"""Live proof for plainenglish.py against the running bridge.

One shot, no test framework: this drives the real browser and prints what came
back, so the claim "it matches without a model" has a receipt rather than a
passed unit test.
"""
import json
import pathlib
import sys

HERE = pathlib.Path(__file__).resolve().parents[1]   # the repo this test lives in
sys.path.insert(0, str(HERE))
import plainenglish as pe

FIX = (HERE / "tests/fixtures/elements.html").as_uri()
THEME = (HERE / "tests/fixtures/theme.html").as_uri()


def show(label, value):
    print(f"{label}: {json.dumps(value, ensure_ascii=False)[:400]}")


def main():
    show("claim", pe.bridge_call({"type": "claim", "url": FIX, "active": True}))
    pe.bridge_call({"type": "eval", "expression": "window.__reset(), 'reset'"})
    # Cold: no learned matches, so rung 2 has to answer on its own.
    print("forget_cache:", json.dumps(pe.forget_cache()))

    first = pe.run("click the shadow button")
    show("run #1 (cold)", first)

    second = pe.run("click the shadow button")
    show("run #2 (warm)", second)

    amb = pe.run("click the thing on the page")
    show("ambiguous intent", amb)

    typo = pe.run("click the botom button")
    show("typo intent", typo)

    sel = pe.run("choose Gamma in the dropdown", action="select", value="Gamma")
    show("select by label", sel)

    state = pe.bridge_call({"type": "eval", "expression": "window.__state()"})
    show("page state", state.get("result"))

    show("claim theme", pe.bridge_call({"type": "claim", "url": THEME, "active": True}))
    obs = pe.observe(None, {"title": "h1", "readout": "#readout", "pill": {"selector": "#pill", "attr": "id"}})
    show("observe", obs)

    print("release:", json.dumps(pe.bridge_call({"type": "release"}))[:120])


if __name__ == "__main__":
    main()
