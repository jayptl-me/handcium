// An alert, confirm or prompt freezes its page: every browser command sent to that tab waits
// until someone answers. Without this, a click that opens a dialog only fails at its time limit.
//
// "Leave this page?" dialogs are left alone, because navigation answers those itself.

const freezes = (dialog) => !!dialog && dialog.type !== 'beforeunload';

function dialogError(dialog) {
  const said = JSON.stringify(String(dialog.message || '').slice(0, 200));
  const error = new Error(`the page opened a dialog (${dialog.type}: ${said}); answer it with handle_dialog`);
  error.dialog = dialog;
  return error;
}

export function createDialogWatch(openDialog) {
  const waiting = new Map(); // tabId -> Set of functions that stop a waiting command

  return {
    /** Tell every command waiting on this tab that a dialog now blocks it. */
    opened(tabId) {
      const dialog = openDialog(tabId);
      if (!freezes(dialog)) return;
      for (const stop of [...(waiting.get(tabId) || [])]) stop(dialogError(dialog));
    },

    /** Run one browser command, or fail at once if a dialog blocks the tab. */
    run(tabId, send) {
      const dialog = openDialog(tabId);
      if (freezes(dialog)) return Promise.reject(dialogError(dialog));
      return new Promise((done, stop) => {
        const stops = waiting.get(tabId) || new Set();
        waiting.set(tabId, stops.add(stop));
        (async () => send())().then(done, stop).finally(() => {
          stops.delete(stop);
          if (!stops.size && waiting.get(tabId) === stops) waiting.delete(tabId);
        });
      });
    },
  };
}
