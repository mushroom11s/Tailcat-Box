export type RemoteVideoFrame = {
  codec: string;
  key: boolean;
  w: number;
  h: number;
  desc?: Uint8Array;
  data: Uint8Array;
};

export type RemoteCursor = {
  x: number;
  y: number;
  visible: boolean;
  showing?: boolean;
  arrow?: boolean;
  w: number;
  h: number;
  hx: number;
  hy: number;
  png?: string;
};

export type H264Painter = {
  canvas: HTMLCanvasElement;
  paint: (frame: RemoteVideoFrame) => void;
  close: () => void;
};

type Decoder = {
  state: string;
  decodeQueueSize: number;
  configure: (config: VideoDecoderConfig) => void;
  decode: (chunk: EncodedVideoChunk) => void;
  close: () => void;
};

export function codecFromDesc(desc: Uint8Array | undefined): string {
  if (!desc || desc.length < 4 || desc[0] !== 1) {
    return "";
  }
  const hex = (n: number) => n.toString(16).padStart(2, "0").toUpperCase();
  return `avc1.${hex(desc[1])}${hex(desc[2])}${hex(desc[3])}`;
}

export function parseVideoEvent(raw: string): RemoteVideoFrame | null {
  let body: { codec?: string; key?: boolean; w?: number; h?: number; desc?: string; data?: string };
  try {
    body = JSON.parse(raw) as typeof body;
  } catch {
    return null;
  }
  if (!body?.data) {
    return null;
  }
  const data = bytesFromBase64(body.data);
  if (!data) {
    return null;
  }
  const desc = body.desc ? bytesFromBase64(body.desc) ?? undefined : undefined;
  return {
    codec: body.codec || codecFromDesc(desc),
    key: Boolean(body.key),
    w: body.w || 0,
    h: body.h || 0,
    desc,
    data,
  };
}

export function parseCursorEvent(raw: string): RemoteCursor | null {
  let body: RemoteCursor;
  try {
    body = JSON.parse(raw) as RemoteCursor;
  } catch {
    return null;
  }
  if (typeof body?.x !== "number" || typeof body?.y !== "number") {
    return null;
  }
  return body;
}

/** Arrow used until the host's real cursor bitmap arrives. Tip is the top-left. */
export const fallbackCursorSrc =
  "data:image/svg+xml," +
  encodeURIComponent(
    `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16"><path d="M1 1 L1 13 L4.2 9.6 L7.2 15 L9.2 14 L6.2 8.6 L11 8.6 Z" fill="#fff" stroke="#111" stroke-width="1"/></svg>`,
  );

function boxOf(node: unknown): HTMLElement | null {
  if (!node || typeof (node as HTMLElement).getBoundingClientRect !== "function") {
    return null;
  }
  return node as HTMLElement;
}

/** The OS pointer stays visible. Hiding it left the window with no mouse at all. */
export function syncLocalCursor(picture: HTMLElement, _cursor: HTMLElement): void {
  picture.style.cursor = "";
}

/** Place the host pointer on the letterboxed picture. Hotspot is in screen pixels. */
export function placeCursor(
  stage: HTMLElement,
  cursor: HTMLElement,
  videoW: number,
  videoH: number,
  mark: RemoteCursor,
): void {
  if (!mark.visible || videoW <= 0 || videoH <= 0) {
    cursor.style.display = "none";
    syncLocalCursor(stage, cursor);
    return;
  }
  const box = stage.getBoundingClientRect();
  if (box.width <= 0 || box.height <= 0) {
    cursor.style.display = "none";
    syncLocalCursor(stage, cursor);
    return;
  }
  const scale = Math.min(box.width / videoW, box.height / videoH);
  const dw = videoW * scale;
  const dh = videoH * scale;
  const parent = boxOf(cursor.offsetParent) ?? boxOf(cursor.parentElement);
  const origin = parent && parent !== cursor ? parent.getBoundingClientRect() : { left: 0, top: 0 };
  const ox = box.left - origin.left + (box.width - dw) / 2;
  const oy = box.top - origin.top + (box.height - dh) / 2;
  const cw = Math.max(8, (mark.w || 16) * scale);
  const ch = Math.max(8, (mark.h || 16) * scale);
  cursor.style.display = "block";
  cursor.style.width = `${cw}px`;
  cursor.style.height = `${ch}px`;
  cursor.style.left = `${ox + mark.x * dw - (mark.hx || 0) * scale}px`;
  cursor.style.top = `${oy + mark.y * dh - (mark.hy || 0) * scale}px`;
  syncLocalCursor(stage, cursor);
}

export function createH264Painter(canvas: HTMLCanvasElement): H264Painter {
  const Ctor = (globalThis as { VideoDecoder?: new (init: VideoDecoderInit) => Decoder }).VideoDecoder;
  const ctx = canvas.getContext("2d");
  let decoder: Decoder | null = null;
  let configured = "";
  let needKey = true;
  let closed = false;
  let stamp = 0;
  let last: RemoteVideoFrame | null = null;

  const paint = (frame: RemoteVideoFrame) => {
    if (closed || frame === last || !Ctor || !ctx) {
      return;
    }
    last = frame;
    if (frame.w > 0 && canvas.width !== frame.w) {
      canvas.width = frame.w;
    }
    if (frame.h > 0 && canvas.height !== frame.h) {
      canvas.height = frame.h;
    }
    if (frame.key && frame.desc && frame.codec && configured !== frame.codec) {
      decoder?.close();
      decoder = new Ctor({
        output: (vf) => {
          if (closed) {
            vf.close();
            return;
          }
          if (canvas.width < 2 || canvas.height < 2) {
            canvas.width = vf.displayWidth;
            canvas.height = vf.displayHeight;
          }
          ctx.drawImage(vf, 0, 0, canvas.width, canvas.height);
          vf.close();
        },
        error: () => {
          needKey = true;
          configured = "";
        },
      });
      try {
        decoder.configure({
          codec: frame.codec,
          description: frame.desc,
          optimizeForLatency: true,
          hardwareAcceleration: "prefer-hardware",
        });
        configured = frame.codec;
        needKey = false;
      } catch {
        needKey = true;
        configured = "";
        decoder.close();
        decoder = null;
        return;
      }
    }
    if ((needKey && !frame.key) || !decoder || decoder.state !== "configured") {
      return;
    }
    // A dropped delta is not a spare frame. The next one is decoded against
    // a picture the decoder never saw, which is the blocky trail while scrolling.
    if (!frame.key && decoder.decodeQueueSize > 8) {
      needKey = true;
      return;
    }
    try {
      stamp += 33333;
      decoder.decode(
        new EncodedVideoChunk({
          type: frame.key ? "key" : "delta",
          timestamp: stamp,
          data: frame.data,
        }),
      );
      needKey = false;
    } catch {
      needKey = true;
    }
  };

  return {
    canvas,
    paint,
    close: () => {
      closed = true;
      decoder?.close();
      decoder = null;
    },
  };
}

function bytesFromBase64(value: string): Uint8Array | null {
  try {
    const bin = atob(value);
    const out = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i += 1) {
      out[i] = bin.charCodeAt(i);
    }
    return out;
  } catch {
    return null;
  }
}
