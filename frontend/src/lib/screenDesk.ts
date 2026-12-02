import { useEffect, useState } from "react";
import { EventsOff, EventsOn } from "../../wailsjs/runtime/runtime";
import { codecFromDesc, type RemoteCursor, type RemoteVideoFrame } from "./remoteVideo";

const FRAME_EVENT = "tailcat:screen-frame";
const CURSOR_EVENT = "tailcat:screen-cursor";

type Listener = (frame: RemoteVideoFrame | null, cursor: RemoteCursor | null) => void;

const listeners = new Set<Listener>();
let latest: RemoteVideoFrame | null = null;
let cursor: RemoteCursor | null = null;
let sender: ((payload: string | Uint8Array) => void) | null = null;
let listening = false;

type GrabApp = {
  StartScreenGrab?: () => Promise<void>;
  StopScreenGrab?: () => Promise<void> | void;
};

function grabApp(): GrabApp | undefined {
  const go = (window as unknown as { go?: { main?: { App?: GrabApp } } }).go;
  return go?.main?.App;
}

export function unpackScreenFrame(bytes: Uint8Array): RemoteVideoFrame | null {
  if (bytes.length < 8 || String.fromCharCode(bytes[0], bytes[1], bytes[2], bytes[3]) !== "TCH1") {
    return null;
  }
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const size = view.getUint32(4);
  if (size <= 0 || 8 + size > bytes.length) {
    return null;
  }
  let meta: { type?: string; codec?: string; key?: boolean; w?: number; h?: number; desc?: string };
  try {
    meta = JSON.parse(new TextDecoder().decode(bytes.subarray(8, 8 + size))) as typeof meta;
  } catch {
    return null;
  }
  const data = bytes.subarray(8 + size);
  if (!data.length) {
    return null;
  }
  const desc = meta.desc ? bytesFromBase64(meta.desc) : undefined;
  return {
    codec: meta.codec || codecFromDesc(desc),
    key: Boolean(meta.key),
    w: meta.w || 0,
    h: meta.h || 0,
    desc,
    data,
  };
}

function bytesFromBase64(value: string): Uint8Array | undefined {
  try {
    const raw = atob(value);
    const out = new Uint8Array(raw.length);
    for (let i = 0; i < raw.length; i += 1) {
      out[i] = raw.charCodeAt(i);
    }
    return out;
  } catch {
    return undefined;
  }
}

function publish(): void {
  for (const listener of listeners) {
    listener(latest, cursor);
  }
}

function ensureListen(): void {
  if (listening) {
    return;
  }
  listening = true;
  EventsOn(FRAME_EVENT, (payload: unknown) => {
    if (typeof payload !== "string" || !sender) {
      return;
    }
    const bytes = bytesFromBase64(payload);
    if (bytes) {
      sender(bytes);
    }
  });
  EventsOn(CURSOR_EVENT, (payload: unknown) => {
    if (typeof payload === "string" && sender) {
      sender(payload);
    }
  });
}

/** The sharer forwards grabbed frames. Returns false when this system has no grab. */
export async function startScreenGrab(): Promise<boolean> {
  const app = grabApp();
  if (typeof app?.StartScreenGrab !== "function") {
    return false;
  }
  try {
    ensureListen();
    await app.StartScreenGrab();
    return true;
  } catch {
    return false;
  }
}

export function stopScreenGrab(): void {
  sender = null;
  void grabApp()?.StopScreenGrab?.();
}

export function setScreenSender(next: ((payload: string | Uint8Array) => void) | null): void {
  sender = next;
}

export function ingestScreenPacket(payload: string | ArrayBuffer): void {
  if (typeof payload === "string") {
    try {
      const body = JSON.parse(payload) as RemoteCursor & { type?: string };
      if (body?.type === "cursor" && typeof body.x === "number") {
        cursor = body;
        publish();
      }
    } catch {
      // Not a cursor update.
    }
    return;
  }
  const frame = unpackScreenFrame(new Uint8Array(payload));
  if (!frame) {
    return;
  }
  latest = frame;
  publish();
}

export function screenDeskActive(): boolean {
  return latest != null;
}

export function clearScreenDesk(): void {
  latest = null;
  cursor = null;
  publish();
}

export function subscribeScreenDesk(listener: Listener): () => void {
  listeners.add(listener);
  listener(latest, cursor);
  return () => {
    listeners.delete(listener);
  };
}

export function useScreenDesk(): { frame: RemoteVideoFrame | null; cursor: RemoteCursor | null } {
  const [view, setView] = useState<{ frame: RemoteVideoFrame | null; cursor: RemoteCursor | null }>({
    frame: latest,
    cursor,
  });
  useEffect(() => subscribeScreenDesk((frame, mark) => setView({ frame, cursor: mark })), []);
  return view;
}

export function detachScreenDesk(): void {
  if (!listening) {
    return;
  }
  EventsOff(FRAME_EVENT);
  EventsOff(CURSOR_EVENT);
  listening = false;
}
