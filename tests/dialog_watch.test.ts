// Run with: bun test tests/dialog_watch.test.ts
import { expect, test } from "bun:test";
import { createDialogWatch } from "../extension/dialog-watch.js";

function setup() {
  const dialogs = new Map<number, { type: string; message: string }>();
  return { dialogs, watch: createDialogWatch((id: number) => dialogs.get(id)) };
}
const never = () => new Promise(() => {});

test("a command returns its answer when no dialog opens", async () => {
  const { watch } = setup();
  expect(await watch.run(1, async () => "answer")).toBe("answer");
  await expect(watch.run(1, async () => { throw new Error("lost"); })).rejects.toThrow("lost");
});

test("a dialog stops the command that is waiting on that tab only", async () => {
  const { dialogs, watch } = setup();
  let other = "waiting";
  watch.run(2, never).then(() => { other = "done"; }, () => { other = "stopped"; });
  const click = watch.run(1, never);
  dialogs.set(1, { type: "confirm", message: "Sure?" });
  watch.opened(1);
  const error = await click.then(() => null, (e: any) => e);
  expect(error.message).toContain('confirm: "Sure?"');
  expect(error.message).toContain("handle_dialog");
  expect(error.dialog.type).toBe("confirm");
  expect(other).toBe("waiting");
});

test("a command sent while a dialog is open fails without being sent", async () => {
  const { dialogs, watch } = setup();
  dialogs.set(1, { type: "alert", message: "Hi" });
  let sent = false;
  await expect(watch.run(1, async () => { sent = true; })).rejects.toThrow("handle_dialog");
  expect(sent).toBe(false);
  dialogs.delete(1);
  await watch.run(1, async () => { sent = true; });
  expect(sent).toBe(true);
});

test("a leave-page dialog does not stop navigation", async () => {
  const { dialogs, watch } = setup();
  dialogs.set(1, { type: "beforeunload", message: "" });
  watch.opened(1);
  expect(await watch.run(1, async () => "went")).toBe("went");
});
