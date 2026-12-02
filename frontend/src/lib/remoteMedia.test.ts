import { afterEach, describe, expect, it, vi } from "vitest";
import { createRemoteMedia } from "./remoteMedia";

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

function stubPeer() {
  class FakePC {
    iceGatheringState = "complete";
    localDescription = { type: "offer", sdp: "v=0" };
    addTrack() {}
    addEventListener() {}
    close() {}
    getSenders() {
      return [];
    }
    getStats() {
      return Promise.resolve({ forEach() {} });
    }
    createOffer() {
      return Promise.resolve(this.localDescription);
    }
    async setLocalDescription() {}
    async setRemoteDescription() {}
    async createAnswer() {
      return { type: "answer", sdp: "v=0" };
    }
  }
  vi.stubGlobal("RTCPeerConnection", FakePC);
  (HTMLCanvasElement.prototype as unknown as { getContext: () => { drawImage: () => void } }).getContext = () => ({
    drawImage() {},
  });
  const requestFrame = vi.fn();
  HTMLCanvasElement.prototype.captureStream = () =>
    ({
      getTracks: () => [{ kind: "video", stop() {}, applyConstraints: async () => undefined, requestFrame }],
      getVideoTracks: () => [{ kind: "video", stop() {}, applyConstraints: async () => undefined, requestFrame }],
    }) as unknown as MediaStream;
  return requestFrame;
  vi.stubGlobal(
    "Image",
    class {
      decode() {
        return Promise.resolve();
      }
      set src(_value: string) {}
    },
  );
}

describe("silent desktop capture", () => {
  it("feeds the peer connection from desktop frames and never opens a picker", async () => {
    const requestFrame = stubPeer();
    const getDisplayMedia = vi.fn();
    Object.defineProperty(navigator, "mediaDevices", {
      configurable: true,
      value: { getDisplayMedia },
    });
    const capture = vi.fn().mockResolvedValue("aGVsbG8=");
    const sent: string[] = [];
    const media = createRemoteMedia(
      async (meta) => {
        sent.push(meta);
      },
      () => undefined,
      undefined,
      capture,
    );
    await media.share();
    expect(getDisplayMedia).not.toHaveBeenCalled();
    expect(capture).toHaveBeenCalled();
    expect(sent.some((item) => item.includes("rtc-offer"))).toBe(true);
    expect(document.querySelector(".remote-desk-src")).toBeTruthy();
    expect(requestFrame).toHaveBeenCalled();
    media.close();
    expect(document.querySelector(".remote-desk-src")).toBeNull();
  });

  it("does not capture when desktop frames are unavailable", async () => {
    const getDisplayMedia = vi.fn();
    Object.defineProperty(navigator, "mediaDevices", {
      configurable: true,
      value: { getDisplayMedia },
    });
    const media = createRemoteMedia(async () => undefined, () => undefined);
    await expect(media.share()).rejects.toThrow("Screen sharing is unavailable on this system.");
    expect(getDisplayMedia).not.toHaveBeenCalled();
  });
});
