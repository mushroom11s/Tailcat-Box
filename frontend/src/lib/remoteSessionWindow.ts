import iconHref from "../assets/icon.png?inline";
import type { RemoteInput } from "./remoteDesk";
import { videoPoint } from "./remoteMedia";

export type RemoteSessionWindow = {
  setStream: (stream: MediaStream | null) => void;
  setFrame: (url: string) => void;
  setLink: (link: RemoteWindowLink) => void;
  close: () => void;
};

export type RemoteWindowLink = {
  kind: "" | "checking" | "direct" | "derp";
  label: string;
  quality: string;
  latencyMs?: number | null;
};

type Opts = {
  title: string;
  peer: string;
  stream: MediaStream | null;
  controllingLabel: string;
  path: RemoteWindowLink;
  fitLabel: string;
  actualLabel: string;
  fullscreenLabel: string;
  exitFullscreenLabel: string;
  endLabel: string;
  onInput: (input: RemoteInput) => void;
  onEnd: () => void;
  onClosed: () => void;
  /** The popup never became visible. The visit stays up; the page shows the picture. */
  onFailed?: () => void;
  host?: Window;
  pollMs?: number;
};

/** The remote screen in its own window, with a bar for fullscreen and ending the session. */
export function openRemoteSessionWindow(opts: Opts): RemoteSessionWindow | null {
  const host = opts.host ?? window;
  const scr = host.screen as Screen & { availLeft?: number; availTop?: number; availWidth?: number; availHeight?: number };
  const availW = scr?.availWidth || 1280;
  const availH = scr?.availHeight || 800;
  const width = Math.min(1280, Math.max(640, availW - 80));
  const height = Math.min(800, Math.max(480, availH - 120));
  const left = Math.max(0, Math.round((scr?.availLeft ?? 0) + (availW - width) / 2));
  const top = Math.max(0, Math.round((scr?.availTop ?? 0) + (availH - height) / 2));
  let popup: Window | null = null;
  try {
    popup = host.open(
      "about:blank",
      "tailcat-remote-session",
      `popup=yes,width=${width},height=${height},left=${left},top=${top}`,
    );
  } catch {
    popup = null;
  }
  if (!popup || popup.closed) {
    return null;
  }
  const win = popup;
  let video: HTMLVideoElement;
  let shot: HTMLImageElement;
  let bar: HTMLDivElement;
  let fullBtn: HTMLButtonElement;
  let endBtn: HTMLButtonElement;
  let paintLink: (link: RemoteWindowLink) => void = () => undefined;
  try {
    const doc = win.document;
    doc.title = opts.title;
    doc.body.replaceChildren();
    const style = doc.createElement("style");
    style.textContent = [
      "html,body{height:100%;margin:0;background:#0e0e10;overflow:hidden;}",
      ".stage{position:absolute;inset:0;display:flex;align-items:center;justify-content:center;overflow:auto;background:#000;}",
      "video{display:none;}",
      "img.shot{display:block;width:100%;height:100%;object-fit:contain;background:#000;outline:none;}",
      "img.shot.actual{width:auto;height:auto;max-width:none;max-height:none;object-fit:none;}",
      ".bar{position:absolute;top:12px;left:50%;transform:translateX(-50%);display:flex;align-items:center;flex-wrap:wrap;justify-content:center;gap:8px;max-width:calc(100% - 24px);padding:8px 10px 8px 14px;border-radius:14px;background:rgba(22,22,26,.94);color:#f4f4f5;font:13px/1.2 sans-serif;z-index:2;}",
      ".bar.overlay{opacity:0;transition:opacity .18s;}",
      ".bar.overlay.show{opacity:1;}",
      ".title{font-weight:650;white-space:nowrap;}",
      ".peer{overflow:hidden;text-overflow:ellipsis;white-space:nowrap;max-width:220px;opacity:.82;}",
      ".path{display:inline-flex;align-items:center;gap:6px;padding:3px 8px;border-radius:999px;background:rgba(255,255,255,.08);font-size:12px;font-weight:650;white-space:nowrap;}",
      ".path{position:relative;}",
      ".path i{width:8px;height:8px;border-radius:50%;background:#9a9aa3;}",
      ".path.direct i{background:#3dd68c;}",
      ".path.derp i{background:#f5a524;}",
      ".path-tip{display:none;position:absolute;top:calc(100% + 8px);left:0;padding:4px 8px;border-radius:8px;background:#111;color:#fff;font:12px/1.2 sans-serif;white-space:nowrap;pointer-events:none;z-index:4;}",
      ".path:hover .path-tip{display:block;}",
      ".path-tip.off,.path:hover .path-tip.off{display:none;}",
      ".quality{color:#c8c8d0;font-size:12px;white-space:nowrap;}",
      "button{appearance:none;border-radius:9px;padding:6px 12px;font:600 13px/1 sans-serif;cursor:pointer;}",
      ".fit,.full{border:1px solid #3a3a40;background:transparent;color:#f4f4f5;}",
      ".end{border:0;background:#e5484d;color:#fff;}",
    ].join("");
    const built = doc.createElement("video");
    built.autoplay = true;
    built.muted = true;
    built.playsInline = true;
    built.tabIndex = 0;
    built.setAttribute("playsinline", "");
    shot = doc.createElement("img");
    shot.className = "shot";
    shot.alt = "";
    shot.draggable = false;
    shot.tabIndex = 0;
    const stage = doc.createElement("div");
    stage.className = "stage";
    stage.append(shot, built);
    bar = doc.createElement("div");
    bar.className = "bar show";
    const title = doc.createElement("span");
    title.className = "title";
    title.textContent = opts.controllingLabel;
    const peer = doc.createElement("span");
    peer.className = "peer";
    peer.textContent = opts.peer || opts.title;
    const path = doc.createElement("span");
    path.className = "path";
    const pathDot = doc.createElement("i");
    const pathTip = doc.createElement("span");
    pathTip.className = "path-tip";
    pathTip.hidden = true;
    const pathText = doc.createElement("span");
    path.append(pathDot, pathTip, pathText);
    const quality = doc.createElement("span");
    quality.className = "quality";
    const fitBtn = doc.createElement("button");
    fitBtn.type = "button";
    fitBtn.className = "fit";
    fitBtn.textContent = opts.actualLabel;
    fullBtn = doc.createElement("button");
    fullBtn.type = "button";
    fullBtn.className = "full";
    fullBtn.textContent = opts.fullscreenLabel;
    endBtn = doc.createElement("button");
    endBtn.type = "button";
    endBtn.className = "end";
    endBtn.textContent = opts.endLabel;
    bar.append(title, peer, path, quality, fitBtn, fullBtn, endBtn);
    const favicon = doc.createElement("link");
    favicon.rel = "icon";
    favicon.href = iconHref;
    doc.head.append(favicon, style);
    doc.body.append(stage, bar);
    video = built;
    paintLink = (link: RemoteWindowLink) => {
      path.className = `path ${link.kind || "checking"}`;
      pathText.textContent = link.label;
      const ms = link.latencyMs;
      const known = typeof ms === "number";
      pathTip.classList.toggle("off", !known);
      pathTip.textContent = known ? `${ms} ms` : "";
      path.title = known ? `${ms} ms` : "";
      quality.textContent = link.quality;
      quality.hidden = !link.quality;
    };
    paintLink(opts.path);
    let actual = false;
    const applyFit = () => {
      video.classList.toggle("actual", actual);
      shot.classList.toggle("actual", actual);
      const width = shot.naturalWidth || video.videoWidth;
      const height = shot.naturalHeight || video.videoHeight;
      if (actual && width > 0) {
        shot.style.width = `${width}px`;
        shot.style.height = `${height}px`;
      } else {
        shot.style.width = "";
        shot.style.height = "";
      }
      fitBtn.textContent = actual ? opts.fitLabel : opts.actualLabel;
    };
    fitBtn.addEventListener("click", (event) => {
      event.stopPropagation();
      actual = !actual;
      applyFit();
    });
    video.addEventListener("loadedmetadata", applyFit);
    win.stop?.();
  } catch {
    try {
      win.close();
    } catch {
      // Already gone.
    }
    return null;
  }

  const doc = win.document;
  const applyFrame = (url: string) => {
    if (!url) {
      shot.removeAttribute("src");
      return;
    }
    if (shot.getAttribute("src") !== url) {
      shot.src = url;
    }
  };
  const applyStream = (stream: MediaStream | null) => {
    try {
      (video as HTMLVideoElement & { srcObject: MediaStream | null }).srcObject = stream;
      if (stream) {
        void video.play?.()?.catch?.(() => undefined);
      }
    } catch {
      // Test doubles are not real media streams.
    }
  };
  applyStream(opts.stream);
  try {
    shot.focus();
    win.focus();
  } catch {
    // Some popups reject focus.
  }

  const toggleFullscreen = () => {
    const root = doc.documentElement as HTMLElement & { requestFullscreen?: () => Promise<void> };
    if (doc.fullscreenElement) {
      void doc.exitFullscreen?.();
      return;
    }
    void root.requestFullscreen?.();
  };
  const syncBar = () => {
    const fullscreen = Boolean(doc.fullscreenElement);
    fullBtn.textContent = fullscreen ? opts.exitFullscreenLabel : opts.fullscreenLabel;
    bar.classList.toggle("overlay", fullscreen);
    if (!fullscreen) {
      bar.classList.add("show");
    }
  };
  let hideTimer = 0;
  const pokeBar = () => {
    bar.classList.add("show");
    host.clearTimeout(hideTimer);
    if (doc.fullscreenElement) {
      hideTimer = host.setTimeout(() => bar.classList.remove("show"), 2200);
    }
  };
  fullBtn.addEventListener("click", (event) => {
    event.stopPropagation();
    toggleFullscreen();
  });
  endBtn.addEventListener("click", (event) => {
    event.stopPropagation();
    opts.onEnd();
    finish(true);
  });
  doc.addEventListener("fullscreenchange", syncBar);
  shot.addEventListener("dblclick", () => toggleFullscreen());
  win.addEventListener("pointermove", pokeBar);

  let moveAt = 0;
  const pointOf = (event: PointerEvent) => {
    const box = shot.getBoundingClientRect();
    const width = shot.naturalWidth || video.videoWidth;
    const height = shot.naturalHeight || video.videoHeight;
    return videoPoint(box, width, height, event.clientX, event.clientY);
  };
  const sendPointer = (event: PointerEvent, kind: "move" | "down" | "up") => {
    if (kind === "move") {
      const now = Date.now();
      if (now - moveAt < 30) {
        return;
      }
      moveAt = now;
    }
    const point = pointOf(event);
    if (!point) {
      return;
    }
    const button = event.button === 2 ? "right" : event.button === 1 ? "middle" : "left";
    if (kind === "move") {
      opts.onInput({ kind, x: point.x, y: point.y });
      return;
    }
    opts.onInput({ kind: "move", x: point.x, y: point.y });
    opts.onInput({ kind, button });
  };
  shot.addEventListener("pointermove", (event) => sendPointer(event, "move"));
  shot.addEventListener("pointerdown", (event) => {
    shot.focus();
    try {
      shot.setPointerCapture(event.pointerId);
    } catch {
      // Capture is optional.
    }
    sendPointer(event, "down");
  });
  shot.addEventListener("pointerup", (event) => sendPointer(event, "up"));
  shot.addEventListener("contextmenu", (event) => event.preventDefault());
  shot.addEventListener("wheel", (event) => {
    event.preventDefault();
    const dy = event.deltaY > 0 ? 1 : event.deltaY < 0 ? -1 : 0;
    if (dy) {
      opts.onInput({ kind: "wheel", dy });
    }
  });
  const onKey = (down: boolean) => (event: KeyboardEvent) => {
    const target = event.target as HTMLElement | null;
    if (target?.closest(".bar")) {
      return;
    }
    if (event.code === "Escape" && doc.fullscreenElement) {
      event.preventDefault();
      void doc.exitFullscreen?.();
      return;
    }
    if (!event.code) {
      return;
    }
    event.preventDefault();
    opts.onInput({ kind: "key", code: event.code, down });
  };
  win.addEventListener("keydown", onKey(true));
  win.addEventListener("keyup", onKey(false));

  let done = false;
  // WebView2 can report a popup as closed before it is painted, or close it
  // immediately. Ending the visit then looks like "connected, no window, then
  // dropped". Only a window we have seen open counts as the user closing it.
  let shown = false;
  let unseen = 0;
  const finish = (closePopup: boolean) => {
    if (done) {
      return;
    }
    done = true;
    host.clearInterval(timer);
    host.clearTimeout(hideTimer);
    if (closePopup) {
      try {
        win.close();
      } catch {
        // Already gone.
      }
    }
  };
  const timer = host.setInterval(() => {
    if (!win.closed) {
      shown = true;
      unseen = 0;
      return;
    }
    if (shown) {
      finish(false);
      opts.onClosed();
      return;
    }
    unseen += 1;
    if (unseen >= 3) {
      finish(false);
      opts.onFailed?.();
    }
  }, opts.pollMs ?? 400);

  return {
    setStream: applyStream,
    setFrame: applyFrame,
    setLink: (link) => paintLink(link),
    close: () => finish(true),
  };
}
