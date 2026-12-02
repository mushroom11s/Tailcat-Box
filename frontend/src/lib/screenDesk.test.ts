import { describe, expect, it } from "vitest";
import { unpackScreenFrame } from "./screenDesk";

function frame(meta: unknown, payload: Uint8Array): Uint8Array {
  const body = new TextEncoder().encode(JSON.stringify(meta));
  const out = new Uint8Array(8 + body.length + payload.length);
  out.set([84, 67, 72, 49]);
  new DataView(out.buffer).setUint32(4, body.length);
  out.set(body, 8);
  out.set(payload, 8 + body.length);
  return out;
}

describe("screen grab frames", () => {
  it("unpacks the same H.264 envelope remote control sends", () => {
    const packed = frame({ type: "remote-video", codec: "avc1.640028", key: true, w: 1920, h: 1080 }, new Uint8Array([1, 2, 3, 4]));
    const got = unpackScreenFrame(packed);
    expect(got?.codec).toBe("avc1.640028");
    expect(got?.key).toBe(true);
    expect(got?.w).toBe(1920);
    expect(got?.data).toEqual(new Uint8Array([1, 2, 3, 4]));
  });

  it("rejects a short or foreign packet", () => {
    expect(unpackScreenFrame(new Uint8Array([1, 2, 3]))).toBeNull();
    expect(unpackScreenFrame(frame({ type: "remote-video" }, new Uint8Array()))).toBeNull();
  });
});
