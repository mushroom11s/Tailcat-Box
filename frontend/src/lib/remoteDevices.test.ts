import { describe, expect, it } from "vitest";
import { deviceCanBeTrusted, dialTarget, rememberDevice, resolveDial } from "./remoteDevices";

describe("remote reconnect", () => {
  it("dials the saved connection code instead of the bare address", () => {
    const code = "rc1.abc";
    const list = rememberDevice([], "tc:host", 1, "", code);
    expect(list[0]?.code).toBe(code);
    expect(dialTarget(list, "tc:host")).toBe(code);
    expect(dialTarget(list, code)).toBe(code);
  });

  it("uses the code from this visit when the card only has the address", () => {
    const code = "rc1.abc";
    const stale = rememberDevice([], "tc:host", 1, "", "rc1.old");
    expect(resolveDial("tc:host", stale, { "tc:host": code })).toBe(code);
    expect(resolveDial(code, stale, {})).toBe(code);
  });

  it("offers trust only when that computer can connect here", () => {
    expect(deviceCanBeTrusted("tc:played", [], [{ address: "tc:played" }], [])).toBe(false);
    expect(deviceCanBeTrusted("tc:played", [], [], [{ address: "tc:played", dir: "out" }])).toBe(false);
    expect(deviceCanBeTrusted("tc:came", [{ address: "tc:came" }], [{ address: "tc:came" }], [])).toBe(true);
    expect(deviceCanBeTrusted("tc:saved", [], [], [])).toBe(true);
  });

  it("prefers the newer saved code", () => {
    const older = rememberDevice([], "tc:host", 1, "", "rc1.old");
    const newer = rememberDevice(older, "tc:host", 5, "", "rc1.new");
    expect(dialTarget([...older, ...newer], "tc:host")).toBe("rc1.new");
  });
});
