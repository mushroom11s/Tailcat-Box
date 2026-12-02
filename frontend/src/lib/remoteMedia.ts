import { callUnsupportedError, iceServers, screenUnavailableError } from "./liveCall";

export type VideoBox = { left: number; top: number; width: number; height: number };

/** Where the picture sits inside a window. A 16:10 desktop stays 16:10 inside a wider window. */
export function fittedSize(
  boxW: number,
  boxH: number,
  videoW: number,
  videoH: number,
): { x: number; y: number; width: number; height: number } | null {
  if (boxW <= 0 || boxH <= 0 || videoW <= 0 || videoH <= 0) {
    return null;
  }
  const scale = Math.min(boxW / videoW, boxH / videoH);
  const width = videoW * scale;
  const height = videoH * scale;
  return { x: (boxW - width) / 2, y: (boxH - height) / 2, width, height };
}

/** The picture element already is the screen, so the click maps straight across it. */
export function elementPoint(box: VideoBox, clientX: number, clientY: number): { x: number; y: number } | null {
  if (box.width <= 0 || box.height <= 0) {
    return null;
  }
  const x = (clientX - box.left) / box.width;
  const y = (clientY - box.top) / box.height;
  if (x < 0 || y < 0 || x > 1 || y > 1) {
    return null;
  }
  return { x, y };
}

/** Bitmap size of a picture element.
 * A remote window is a separate document, so instanceof HTMLCanvasElement is false there. */
export function picturePixels(node: {
  tagName?: string;
  width?: number;
  height?: number;
  naturalWidth?: number;
  naturalHeight?: number;
  videoWidth?: number;
  videoHeight?: number;
}): { width: number; height: number } {
  const tag = String(node.tagName || "").toUpperCase();
  if (tag === "CANVAS") {
    return { width: node.width || 0, height: node.height || 0 };
  }
  if (tag === "IMG") {
    return { width: node.naturalWidth || 0, height: node.naturalHeight || 0 };
  }
  if (tag === "VIDEO") {
    return { width: node.videoWidth || 0, height: node.videoHeight || 0 };
  }
  return { width: 0, height: 0 };
}

/** Map a click onto the displayed picture. Letterboxed pixels are outside the screen. */
export function videoPoint(
  box: VideoBox,
  videoWidth: number,
  videoHeight: number,
  clientX: number,
  clientY: number,
): { x: number; y: number } | null {
  const vw = videoWidth > 0 ? videoWidth : box.width;
  const vh = videoHeight > 0 ? videoHeight : box.height;
  const fit = fittedSize(box.width, box.height, vw, vh);
  if (!fit) {
    return null;
  }
  const ox = box.left + fit.x;
  const oy = box.top + fit.y;
  const dw = fit.width;
  const dh = fit.height;
  const x = (clientX - ox) / dw;
  const y = (clientY - oy) / dh;
  if (x < 0 || y < 0 || x > 1 || y > 1) {
    return null;
  }
  return { x, y };
}

type Signal = { v: 1; type: "rtc-offer" | "rtc-answer" | "rtc-hangup"; description?: { type: RTCSdpType; sdp: string } };

export type RemoteLink = "" | "checking" | "direct" | "derp";

export type RemoteQuality = {
  id: "1440p" | "1080p" | "720p" | "540p";
  width: number;
  height: number;
  frameRate: number;
  maxBitrate: number;
};

const QUALITY: Record<RemoteQuality["id"], RemoteQuality> = {
  "1440p": { id: "1440p", width: 2560, height: 1440, frameRate: 12, maxBitrate: 6_000_000 },
  "1080p": { id: "1080p", width: 1920, height: 1080, frameRate: 20, maxBitrate: 4_000_000 },
  "720p": { id: "720p", width: 1280, height: 720, frameRate: 24, maxBitrate: 2_000_000 },
  "540p": { id: "540p", width: 960, height: 540, frameRate: 15, maxBitrate: 900_000 },
};

const QUALITY_RANK: Record<RemoteQuality["id"], number> = { "540p": 0, "720p": 1, "1080p": 2, "1440p": 3 };

export type NetworkSample = {
  path?: RemoteLink;
  rttMs?: number;
  loss?: number;
};

/** Choose a capture size from the Tailcat path and recent call stats.
 * A short ping is not a wide pipe. 1080p at a steady rate stays usable;
 * a 1440p frame is large enough to miss the next tick and make the pointer late. */
export function pickRemoteQuality(sample: NetworkSample): RemoteQuality {
  const poor = sample.path === "derp" || (sample.rttMs != null && sample.rttMs >= 180) || (sample.loss != null && sample.loss >= 0.08);
  const good = sample.path === "direct" && (sample.rttMs == null || sample.rttMs < 180) && (sample.loss == null || sample.loss < 0.02);
  if (poor) {
    return QUALITY["540p"];
  }
  if (good) {
    return QUALITY["1080p"];
  }
  return QUALITY["720p"];
}

/** Drop resolution immediately when the link gets worse. Climb only after two good samples. */
export function nextRemoteQuality(current: RemoteQuality | null, sample: NetworkSample, goodStreak: number): { quality: RemoteQuality; goodStreak: number } {
  const wanted = pickRemoteQuality(sample);
  if (!current || wanted.id === current.id) {
    return { quality: wanted, goodStreak: 0 };
  }
  if (QUALITY_RANK[wanted.id] < QUALITY_RANK[current.id]) {
    return { quality: wanted, goodStreak: 0 };
  }
  const streak = goodStreak + 1;
  if (streak >= 2) {
    return { quality: wanted, goodStreak: 0 };
  }
  return { quality: current, goodStreak: streak };
}

export type RemoteMedia = {
  share: () => Promise<void>;
  signal: (raw: string) => Promise<void>;
  setLink: (path: RemoteLink) => void;
  close: () => void;
};

export function createRemoteMedia(
  send: (meta: string) => Promise<void>,
  onStream: (stream: MediaStream | null) => void,
  onQuality?: (quality: RemoteQuality) => void,
  captureDesk?: (width: number, height: number) => Promise<string>,
  onLatency?: (rttMs: number | null) => void,
): RemoteMedia {
  let pc: RTCPeerConnection | null = null;
  let local: MediaStream | null = null;
  let deskGen = 0;
  let deskTimer = 0;
  let deskCanvas: HTMLCanvasElement | null = null;
  let deskCtx: CanvasRenderingContext2D | null = null;
  let deskTrack: (MediaStreamTrack & { requestFrame?: () => void }) | null = null;
  let link: RemoteLink = "";
  let quality: RemoteQuality | null = null;
  let goodStreak = 0;
  let statsTimer = 0;
  let deskBusy = false;

  function close(): void {
    deskGen += 1;
    if (deskTimer) {
      window.clearInterval(deskTimer);
      deskTimer = 0;
    }
    deskCanvas?.remove();
    deskCanvas = null;
    deskCtx = null;
    deskTrack = null;
    local?.getTracks().forEach((track) => track.stop());
    local = null;
    pc?.close();
    pc = null;
    if (statsTimer) {
      window.clearInterval(statsTimer);
      statsTimer = 0;
    }
    quality = null;
    goodStreak = 0;
    onStream(null);
  }

  function scheduleDesk(_gen: number, _fps: number): void {
    if (deskTimer) {
      window.clearInterval(deskTimer);
      deskTimer = 0;
    }
    // The host process grabs the desktop, skips an unchanged picture, and
    // sends the newest frame while the next grab is already running.
    // A timer here would capture the screen a second time and wait the
    // whole round trip out before the next one.
  }

  async function drawDesk(gen: number): Promise<void> {
    if (gen !== deskGen || deskBusy || !deskCanvas || !captureDesk) {
      return;
    }
    deskBusy = true;
    try {
      const size = quality ?? QUALITY["1080p"];
      if (deskCanvas.width !== size.width || deskCanvas.height !== size.height) {
        deskCanvas.width = size.width;
        deskCanvas.height = size.height;
      }
      const b64 = await captureDesk(deskCanvas.width, deskCanvas.height);
      if (gen !== deskGen) {
        return;
      }
      if (!b64) {
        throw new Error(screenUnavailableError);
      }
      // The host process sends the picture. This call only proves the
      // desktop can be read and gives the hidden canvas a frame.
      deskTrack?.requestFrame?.();
    } finally {
      deskBusy = false;
    }
  }

  async function applyQuality(next: RemoteQuality): Promise<void> {
    if (deskCanvas) {
      scheduleDesk(deskGen, next.frameRate);
    }
    const track = local?.getVideoTracks()[0];
    if (!deskTrack && track && typeof track.applyConstraints === "function") {
      try {
        await track.applyConstraints({
          width: { ideal: next.width },
          height: { ideal: next.height },
          frameRate: { ideal: next.frameRate, max: next.frameRate },
        });
      } catch {
        // The capture device keeps the previous size when a constraint is refused.
      }
    }
    const sender = pc?.getSenders().find((item) => item.track?.kind === "video");
    if (sender && typeof sender.getParameters === "function") {
      try {
        const params = sender.getParameters();
        const encodings = params.encodings?.length ? params.encodings : [{}];
        encodings[0] = { ...encodings[0], maxBitrate: next.maxBitrate, maxFramerate: next.frameRate };
        params.encodings = encodings;
        await sender.setParameters(params);
      } catch {
        // Some engines only accept sender parameters after the offer is applied.
      }
    }
  }

  function consider(sample: NetworkSample): void {
    const step = nextRemoteQuality(quality, { ...sample, path: sample.path ?? link }, goodStreak);
    goodStreak = step.goodStreak;
    if (quality?.id === step.quality.id) {
      return;
    }
    quality = step.quality;
    onQuality?.(step.quality);
    void applyQuality(step.quality);
  }

  async function readStats(): Promise<void> {
    if (!pc || typeof pc.getStats !== "function") {
      return;
    }
    const report = await pc.getStats();
    let rttMs: number | undefined;
    let lost = 0;
    let sent = 0;
    report.forEach((stat) => {
      const row = stat as {
        type?: string;
        kind?: string;
        packetsLost?: number;
        packetsSent?: number;
        currentRoundTripTime?: number;
        roundTripTime?: number;
        state?: string;
      };
      if (row.type === "remote-inbound-rtp" && (row.kind === "video" || row.kind == null)) {
        if (typeof row.roundTripTime === "number") {
          rttMs = row.roundTripTime * 1000;
        }
        if (typeof row.packetsLost === "number") {
          lost = row.packetsLost;
        }
      }
      if (row.type === "candidate-pair" && row.state === "succeeded" && typeof row.currentRoundTripTime === "number") {
        rttMs = row.currentRoundTripTime * 1000;
      }
      if (row.type === "outbound-rtp" && row.kind === "video" && typeof row.packetsSent === "number") {
        sent = row.packetsSent;
      }
    });
    const loss = sent > 0 ? lost / (sent + lost) : undefined;
    consider({ rttMs, loss });
    if (typeof rttMs === "number" && Number.isFinite(rttMs) && rttMs > 0) {
      onLatency?.(Math.max(1, Math.round(rttMs)));
    }
  }

  function peer(): RTCPeerConnection {
    if (typeof RTCPeerConnection !== "function") {
      throw new Error(callUnsupportedError);
    }
    const next = new RTCPeerConnection({ iceServers });
    next.addEventListener("track", (event) => {
      const stream = (event as RTCTrackEvent).streams?.[0];
      if (stream) {
        onStream(stream);
      }
    });
    pc = next;
    if (!statsTimer) {
      statsTimer = window.setInterval(() => {
        void readStats().catch(() => undefined);
      }, 2000);
    }
    return next;
  }

  async function gathered(conn: RTCPeerConnection): Promise<void> {
    if (conn.iceGatheringState === "complete") {
      return;
    }
    await new Promise<void>((resolve) => {
      const timer = window.setTimeout(resolve, 4000);
      conn.addEventListener("icegatheringstatechange", () => {
        if (conn.iceGatheringState === "complete") {
          window.clearTimeout(timer);
          resolve();
        }
      });
    });
  }

  async function sendDesc(type: "rtc-offer" | "rtc-answer", conn: RTCPeerConnection): Promise<void> {
    const desc = conn.localDescription;
    if (!desc?.sdp || !desc.type) {
      throw new Error(screenUnavailableError);
    }
    const meta: Signal = { v: 1, type, description: { type: desc.type, sdp: desc.sdp } };
    await send(JSON.stringify(meta));
  }

  return {
    close,
    setLink(path: RemoteLink) {
      link = path;
      if (local) {
        consider({ path });
      }
    },
    async share() {
      close();
      if (!captureDesk) {
        throw new Error(screenUnavailableError);
      }
      const canvas = document.createElement("canvas");
      const ctx = canvas.getContext("2d");
      if (!ctx || typeof canvas.captureStream !== "function") {
        throw new Error(screenUnavailableError);
      }
      const initial = pickRemoteQuality({ path: link });
      quality = initial;
      canvas.width = initial.width;
      canvas.height = initial.height;
      deskCanvas = canvas;
      deskCtx = ctx;
      const gen = ++deskGen;
      try {
        await drawDesk(gen);
      } catch (err) {
        close();
        throw err;
      }
      if (gen !== deskGen || !deskCanvas) {
        return;
      }
      // A canvas that is not in the document captures black in WebView2.
      // requestFrame pushes each draw; the frame rate keeps sampling if that call is ignored.
      canvas.className = "remote-desk-src";
      canvas.setAttribute("aria-hidden", "true");
      document.body.appendChild(canvas);
      local = deskCanvas.captureStream(initial.frameRate);
      deskTrack = local.getVideoTracks()[0] ?? null;
      deskTrack?.requestFrame?.();
      scheduleDesk(gen, initial.frameRate);
      const conn = peer();
      local.getTracks().forEach((track) => conn.addTrack(track, local as MediaStream));
      consider({ path: link });
      const offer = await conn.createOffer();
      await conn.setLocalDescription(offer);
      await gathered(conn);
      await sendDesc("rtc-offer", conn);
    },
    async signal(raw: string) {
      const meta = JSON.parse(raw) as Signal;
      if (meta.type === "rtc-hangup") {
        close();
        return;
      }
      if (!meta.description?.sdp) {
        return;
      }
      if (meta.type === "rtc-offer") {
        const conn = peer();
        await conn.setRemoteDescription(meta.description);
        const answer = await conn.createAnswer();
        await conn.setLocalDescription(answer);
        await gathered(conn);
        await sendDesc("rtc-answer", conn);
        return;
      }
      if (meta.type === "rtc-answer" && pc) {
        await pc.setRemoteDescription(meta.description);
      }
    },
  };
}
