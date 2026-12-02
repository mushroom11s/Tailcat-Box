import { describe, expect, it } from "vitest";
import { codecFromDesc, parseVideoEvent, placeCursor, syncLocalCursor } from "./remoteVideo";

describe("remote video", () => {
  it("reads the codec string from the avcC description", () => {
    expect(codecFromDesc(Uint8Array.from([1, 0x42, 0x00, 0x1e]))).toBe("avc1.42001E");
  });

  it("parses a keyframe packet", () => {
    const frame = parseVideoEvent(
      JSON.stringify({ codec: "avc1.42001E", key: true, w: 64, h: 64, desc: btoa("\x01\x42\x00\x1e"), data: btoa("\x00\x00\x00\x01") }),
    );
    expect(frame?.key).toBe(true);
    expect(frame?.codec).toBe("avc1.42001E");
    expect(frame?.w).toBe(64);
    expect(frame?.data.length).toBe(4);
  });

  it("puts the pointer on the letterboxed picture", () => {
    const stage = document.createElement("div");
    stage.getBoundingClientRect = () =>
      ({ left: 0, top: 0, width: 200, height: 100, right: 200, bottom: 100, x: 0, y: 0, toJSON: () => ({}) }) as DOMRect;
    const cursor = document.createElement("img");
    placeCursor(stage, cursor, 100, 100, { x: 0, y: 0, visible: true, w: 10, h: 12, hx: 1, hy: 2 });
    expect(cursor.style.left).toBe("49px");
    expect(cursor.style.top).toBe("-2px");
    expect(cursor.style.width).toBe("10px");
  });

  it("follows the picture when the picture is inset in its parent", () => {
    const parent = document.createElement("div");
    const stage = document.createElement("div");
    const cursor = document.createElement("img");
    parent.append(stage, cursor);
    parent.getBoundingClientRect = () =>
      ({ left: 10, top: 20, width: 400, height: 300, right: 410, bottom: 320, x: 10, y: 20, toJSON: () => ({}) }) as DOMRect;
    stage.getBoundingClientRect = () =>
      ({ left: 30, top: 50, width: 200, height: 100, right: 230, bottom: 150, x: 30, y: 50, toJSON: () => ({}) }) as DOMRect;
    placeCursor(stage, cursor, 100, 100, { x: 0, y: 0, visible: true, w: 10, h: 12, hx: 1, hy: 2 });
    expect(cursor.style.left).toBe("69px");
    expect(cursor.style.top).toBe("28px");
  });

  it("keeps the local pointer on the picture", () => {
    const picture = document.createElement("canvas");
    const cursor = document.createElement("img");
    const rect = (left: number, top: number, width: number, height: number) =>
      ({ left, top, width, height, right: left + width, bottom: top + height, x: left, y: top, toJSON: () => ({}) }) as DOMRect;
    picture.getBoundingClientRect = () => rect(0, 0, 200, 100);
    cursor.getBoundingClientRect = () => rect(40, 30, 12, 16);
    cursor.style.display = "none";
    syncLocalCursor(picture, cursor);
    expect(picture.style.cursor).toBe("");

    cursor.style.display = "block";
    syncLocalCursor(picture, cursor);
    expect(picture.style.cursor).toBe("");
  });
});