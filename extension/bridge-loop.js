// The worker's connection to the bridge: take one command, run it, hand the answer back.
// No chrome calls here, so tests drive it without a browser (tests/bridge_loop.test.ts).

const IDLE_MS = 500;    // the bridge had nothing for us
const RETRY_MS = 1000;  // the bridge could not be reached

// take()     -> { command } or null when there is no work; throws when unreachable
// handle(c)  -> the answer to send, or null when there is nothing to say
// deliver(a) -> truthy once the bridge has the answer
export function createBridgeLoop({ take, handle, deliver, sleep }) {
  let active = false;

  // One turn; returns how long to rest before the next.
  async function turn() {
    const work = await take();
    if (!work) return IDLE_MS;
    const answer = await handle(work.command);
    if (!answer || await deliver(answer)) return 0;
    await sleep(RETRY_MS);
    await deliver(answer);
    return 0;
  }

  return {
    get active() { return active; },
    // Alarms and tab events all call start(). Two loops would take turns stealing each
    // other's commands, so every call after the first does nothing.
    async start() {
      if (active) return;
      active = true;
      for (;;) {
        const rest = await turn().catch(() => RETRY_MS);
        if (rest) await sleep(rest);
      }
    },
  };
}

// Chromium stops an extension worker that makes no extension call for about half a minute,
// and waiting on the bridge does not count as one. A small call on a timer prevents that.
export function createKeepAwake(ping, { every = 20000, timers = globalThis } = {}) {
  let timer = null;
  const stop = () => { timers.clearInterval(timer); timer = null; };
  return {
    get running() { return timer !== null; },
    start() {
      if (timer !== null) return;
      timer = timers.setInterval(() => { try { ping(); } catch { stop(); } }, every);
    },
  };
}
