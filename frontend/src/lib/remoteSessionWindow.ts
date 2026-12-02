import iconHref from "../assets/icon.png?inline";
import { armRemoteKeys, sendRemoteKey, type RemoteInput } from "./remoteDesk";
import { videoPoint } from "./remoteMedia";
import { createH264Painter, placeCursor, type H264Painter, type RemoteCursor, type RemoteVideoFrame } from "./remoteVideo";

export type RemoteTransfer = {
  id: string;
  name: string;
  offset: number;
  size: number;
  dir: "in" | "out" | string;
  status: "active" | "done" | "error" | string;
};

export type RemoteSessionWindow = {
  setStream: (stream: MediaStream | null) => void;
  setFrame: (url: string) => void;
  setVideo: (frame: RemoteVideoFrame) => void;
  setCursor: (cursor: RemoteCursor) => void;
  setLink: (link: RemoteWindowLink) => void;
  setTransfers: (items: RemoteTransfer[]) => void;
  close: () => void;
};

export type FrameSlot = { busy: boolean; pending: string };

/** Decode one picture at a time and keep only the newest one waiting.
 * Setting a new source on every arrival cancels the decode that was about
 * to paint, so a fast link looks frozen and then jumps. */
export function paintLatestFrame(img: HTMLImageElement, url: string, slot: FrameSlot): void {
  if (!url) {
    slot.pending = "";
    slot.busy = false;
    img.onload = null;
    img.onerror = null;
    img.removeAttribute("src");
    return;
  }
  slot.pending = url;
  if (slot.busy) {
    return;
  }
  const pump = () => {
    const next = slot.pending;
    if (!next) {
      slot.busy = false;
      return;
    }
    if (img.getAttribute("src") === next) {
      slot.pending = "";
      slot.busy = false;
      return;
    }
    slot.busy = true;
    slot.pending = "";
    const done = () => {
      img.onload = null;
      img.onerror = null;
      pump();
    };
    img.onload = done;
    img.onerror = done;
    img.src = next;
  };
  pump();
}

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
  centerLabel?: string;
  clockLabel?: string;
  sasLabel?: string;
  pictureLabel?: string;
  windowLabel?: string;
  securityLabel?: string;
  inputLabel?: string;
  moreLabel?: string;
  autoHideLabel?: string;
  hideDockLabel?: string;
  sendKeysLabel?: string;
  networkLabel?: string;
  pictureAuto?: string;
  picture540?: string;
  picture720?: string;
  picture1080?: string;
  picture1440?: string;
  transferLabel?: string;
  transferEmpty?: string;
  transferIn?: string;
  transferOut?: string;
  onPicture?: (id: string) => void;
  onSAS?: () => void;
  onInput: (input: RemoteInput) => void;
  onEnd: () => void;
  onClosed: () => void;
  /** The popup never became visible. The visit stays up; the page shows the picture. */
  onFailed?: () => void;
  host?: Window;
  pollMs?: number;
};

export function formatRemoteClock(ms: number): string {
  const total = Math.max(0, Math.floor(ms / 1000));
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${pad(h)}:${pad(m)}:${pad(s)}`;
}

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
  let canvas: HTMLCanvasElement;
  let cursor: HTMLImageElement;
  let bar: HTMLDivElement;
  let fullBtn: HTMLButtonElement;
  let endBtn: HTMLButtonElement;
  let clock: HTMLSpanElement;
  let panelTime: HTMLDivElement;
  let centerBtn: HTMLElement;
  let panel: HTMLDivElement;
  let sasBtn: HTMLButtonElement;
  let pictureLine: HTMLDivElement;
  let paintTransfers: (items: RemoteTransfer[]) => void = () => undefined;
  let sendKeysBox: HTMLInputElement;
  let networkBox: HTMLInputElement;
  let paintLink: (link: RemoteWindowLink) => void = () => undefined;
  let hudTime: HTMLDivElement;
  try {
    const doc = win.document;
    doc.title = opts.title;
    doc.body.replaceChildren();
    const style = doc.createElement("style");
    style.textContent = [
      "html,body{height:100%;margin:0;background:#0e0e10;overflow:hidden;}",
      "*,*::before,*::after{box-sizing:border-box;}",
      ".stage{position:absolute;top:40px;left:0;right:0;bottom:0;display:flex;align-items:center;justify-content:center;overflow:auto;background:#000;}",
      "body.bar-away .stage{top:0;}",
      "video{display:none;}",
      "img.shot,canvas.shot{display:block;width:100%;height:100%;object-fit:contain;background:#000;cursor:none;outline:none;}",
      "canvas.shot{display:none;}",
      "img.shot.actual,canvas.shot.actual{width:auto;height:auto;max-width:none;max-height:none;object-fit:none;}",
      "img.cursor{position:absolute;left:0;top:0;pointer-events:none;z-index:3;display:none;}",
      ".bar{position:absolute;top:0;left:0;right:0;height:40px;display:flex;align-items:center;gap:10px;padding:0 10px 0 14px;background:#e7e9ee;color:#1f2329;font:13px/1.2 'Microsoft YaHei UI',sans-serif;z-index:4;box-shadow:inset 0 -1px rgba(15,18,28,.08);}",
      ".bar.away{transform:translateY(-100%);opacity:0;pointer-events:none;}",
      ".spacer{flex:1;min-width:8px;}",
      ".menu{position:relative;display:flex;align-items:center;height:40px;}",
      ".title{font-weight:650;white-space:nowrap;}",
      ".peer{overflow:hidden;text-overflow:ellipsis;white-space:nowrap;max-width:240px;color:#5c6370;}",
      ".path{display:inline-flex;align-items:center;gap:6px;color:#1f2329;font-size:12px;font-weight:650;white-space:nowrap;}",
      ".path{position:relative;}",
      ".path i{width:8px;height:8px;border-radius:50%;background:#9a9aa3;}",
      ".path.direct i{background:#3dd68c;}",
      ".path.derp i{background:#f5a524;}",
      ".path-tip{display:none;position:absolute;top:calc(100% + 8px);left:0;padding:4px 8px;border-radius:8px;background:#111;color:#fff;font:12px/1.2 sans-serif;white-space:nowrap;pointer-events:none;z-index:4;}",
      ".path:hover .path-tip{display:block;}",
      ".path-tip.off,.path:hover .path-tip.off{display:none;}",
      ".quality{color:inherit;font-size:12px;white-space:nowrap;}",
      ".clock{font-variant-numeric:tabular-nums;font-weight:700;color:#1f8a4c;white-space:nowrap;}",
      ".bar.relay .clock{color:#c47b00;}",
      ".center{padding:0 8px;color:#1f2329;font-weight:650;}",
      ".hud{position:absolute;right:12px;bottom:12px;z-index:3;min-width:112px;padding:8px 10px;border-radius:8px;background:rgba(32,36,44,.78);color:#f4f5f7;font:12px/1.5 ui-monospace,'Microsoft YaHei UI',sans-serif;pointer-events:none;}",
      "body:not(.show-network) .hud{display:none;}",
      ".panel{display:none;position:absolute;top:100%;right:0;min-width:220px;padding:6px;border-radius:12px;background:#fff;color:#1f2329;border:1px solid rgba(15,18,28,.06);box-shadow:0 10px 28px rgba(15,18,28,.16);}",
      ".menu:hover>.panel,.bar.center-open .panel{display:block;}",
      ".item{position:relative;display:flex;align-items:center;gap:8px;width:100%;min-height:36px;margin:0;padding:0 10px;border:0;border-radius:8px;background:transparent;color:#1f2329;text-align:left;font:400 13px/1.2 'Microsoft YaHei UI',sans-serif;}",
      ".panel>.item:hover,.panel>.item.open,.sub>.item:hover,.sub>.check:hover{background:#f2f3f5;}",
      ".item .chev{margin-left:auto;color:#8a9199;font-size:16px;}",
      ".panel>.item.danger,.panel>.item.danger:hover{color:#e34d59;}",
      ".panel>.item.danger:hover{background:#fff1f0;}",
      ".sep{height:1px;margin:6px 4px;background:#eceef1;}",
      ".sub{display:none;position:absolute;top:0;right:calc(100% - 4px);min-width:196px;padding:6px;border-radius:12px;background:#fff;color:#1f2329;border:1px solid rgba(15,18,28,.06);box-shadow:0 10px 28px rgba(15,18,28,.16);}",
      ".item.open>.sub{display:block;}",
      ".sub .item,.check{display:flex;align-items:center;gap:8px;width:100%;min-height:34px;padding:0 10px;border-radius:8px;background:transparent;font-size:13px;cursor:pointer;}",
      ".picture-line,.panel-time{display:block;padding:8px 10px;font-size:12px;color:#5c6370;}",
      ".sub>.picture-choice.on{background:#e7f6ee;font-weight:650;}",
      ".sub>.picture-choice.on:hover{background:#dff3e8;}",
      ".picture-choice.on::before{content:'✓';color:#1f8a4c;}",
      ".xfer{position:absolute;left:12px;bottom:12px;z-index:5;font:12px/1.3 'Microsoft YaHei UI',sans-serif;color:#f4f5f7;}",
      ".xfer-tab{height:28px;padding:0 10px;border-radius:8px;background:rgba(32,36,44,.78);color:#f4f5f7;}",
      ".xfer-panel{display:none;position:absolute;left:0;bottom:calc(100% + 8px);width:260px;max-height:240px;overflow:auto;padding:8px;border-radius:12px;background:rgba(32,36,44,.92);box-shadow:0 10px 28px rgba(0,0,0,.28);}",
      ".xfer:hover>.xfer-panel,.xfer.open>.xfer-panel{display:block;}",
      ".xfer-empty{padding:8px 4px;color:#c5c8ce;}",
      ".xfer-row{padding:6px 4px;}",
      ".xfer-name{display:flex;justify-content:space-between;gap:8px;}",
      ".xfer-track{height:4px;margin-top:6px;border-radius:99px;background:rgba(255,255,255,.18);overflow:hidden;}",
      ".xfer-track i{display:block;height:100%;width:0;border-radius:99px;background:#3dd68c;}",
      ".xfer-row.error .xfer-track i{background:#e34d59;}",
      ".hud .quality[hidden],.hud .latency[hidden]{display:none;}",
      "button{appearance:none;border:0;background:transparent;font:inherit;cursor:pointer;}",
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
    canvas = doc.createElement("canvas");
    canvas.className = "shot";
    canvas.tabIndex = 0;
    cursor = doc.createElement("img");
    cursor.className = "cursor";
    cursor.alt = "";
    cursor.draggable = false;
    const stage = doc.createElement("div");
    stage.className = "stage";
    stage.append(shot, canvas, cursor, built);
    bar = doc.createElement("div");
    bar.className = "bar show show-network";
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
    const spacer = doc.createElement("span");
    spacer.className = "spacer";
    clock = doc.createElement("span");
    clock.className = "clock";
    clock.textContent = "00:00:00";
    const menu = doc.createElement("div");
    menu.className = "menu";
    centerBtn = doc.createElement("span");
    centerBtn.className = "center";
    centerBtn.textContent = opts.centerLabel || "控制中心";
    panel = doc.createElement("div");
    panel.className = "panel";
    const checkRow = (box: HTMLInputElement, text: string) => {
      const label = doc.createElement("label");
      label.className = "check";
      label.append(box, doc.createTextNode(text));
      return label;
    };
    const flyout = (name: string, fill: (sub: HTMLDivElement) => void) => {
      const row = doc.createElement("div");
      row.className = "item has-sub";
      const label = doc.createElement("span");
      label.textContent = name;
      const chevron = doc.createElement("span");
      chevron.className = "chev";
      chevron.textContent = "›";
      const sub = doc.createElement("div");
      sub.className = "sub";
      fill(sub);
      row.append(label, chevron, sub);
      panel.append(row);
      return row;
    };
    pictureLine = doc.createElement("div");
    pictureLine.className = "picture-line";
    const pictureButtons: HTMLButtonElement[] = [];
    let picturePick = "auto";
    const markPicture = () => {
      for (const btn of pictureButtons) {
        btn.classList.toggle("on", btn.dataset.id === picturePick);
      }
    };
    flyout(opts.pictureLabel || "画质", (sub) => {
      sub.append(pictureLine);
      for (const [id, label] of [
        ["auto", opts.pictureAuto || "自动"],
        ["1440p", opts.picture1440 || "超清 1440p"],
        ["1080p", opts.picture1080 || "高清 1080p"],
        ["720p", opts.picture720 || "标清 720p"],
        ["540p", opts.picture540 || "流畅 540p"],
      ] as const) {
        const btn = doc.createElement("button");
        btn.type = "button";
        btn.className = "item picture-choice";
        btn.dataset.id = id;
        btn.textContent = label;
        btn.addEventListener("click", (event) => {
          event.stopPropagation();
          picturePick = id;
          markPicture();
          opts.onPicture?.(id);
        });
        pictureButtons.push(btn);
        sub.append(btn);
      }
      markPicture();
    });
    const fitBtn = doc.createElement("button");
    fitBtn.type = "button";
    fitBtn.className = "item fit";
    fitBtn.textContent = opts.actualLabel;
    flyout(opts.windowLabel || "窗口", (sub) => sub.append(fitBtn));
    sasBtn = doc.createElement("button");
    sasBtn.type = "button";
    sasBtn.className = "item sas";
    sasBtn.textContent = opts.sasLabel || "发送 Ctrl+Alt+Del";
    flyout(opts.securityLabel || "安全", (sub) => sub.append(sasBtn));
    sendKeysBox = doc.createElement("input");
    sendKeysBox.type = "checkbox";
    sendKeysBox.className = "send-keys";
    sendKeysBox.checked = true;
    flyout(opts.inputLabel || "外设", (sub) => sub.append(checkRow(sendKeysBox, opts.sendKeysLabel || "发送快捷键到被控端")));
    networkBox = doc.createElement("input");
    networkBox.type = "checkbox";
    networkBox.className = "show-network";
    networkBox.checked = true;
    panelTime = doc.createElement("div");
    panelTime.className = "panel-time";
    flyout(opts.moreLabel || "更多", (sub) => sub.append(checkRow(networkBox, opts.networkLabel || "显示网络状态"), panelTime));
    const sep = doc.createElement("div");
    sep.className = "sep";
    fullBtn = doc.createElement("button");
    fullBtn.type = "button";
    fullBtn.className = "item full";
    fullBtn.textContent = opts.fullscreenLabel;
    endBtn = doc.createElement("button");
    endBtn.type = "button";
    endBtn.className = "item end danger";
    endBtn.textContent = opts.endLabel;
    panel.append(sep, fullBtn, endBtn);
    const hud = doc.createElement("div");
    hud.className = "hud";
    hudTime = doc.createElement("div");
    hudTime.className = "hud-time";
    const hudPath = doc.createElement("div");
    const hudLatency = doc.createElement("div");
    hudLatency.className = "latency";
    hud.append(hudTime, hudPath, quality, hudLatency);
    menu.append(centerBtn, panel);
    bar.append(title, peer, spacer, path, clock, menu);
    const favicon = doc.createElement("link");
    favicon.rel = "icon";
    favicon.href = iconHref;
    doc.head.append(favicon, style);
    const xfer = doc.createElement("div");
    xfer.className = "xfer";
    const xferTab = doc.createElement("button");
    xferTab.type = "button";
    xferTab.className = "xfer-tab";
    xferTab.textContent = opts.transferLabel || "传输";
    const xferPanel = doc.createElement("div");
    xferPanel.className = "xfer-panel";
    const xferList = doc.createElement("div");
    xferPanel.append(xferList);
    xfer.append(xferTab, xferPanel);
    paintTransfers = (items) => {
      xferList.replaceChildren();
      const active = items.some((item) => item.status === "active");
      xfer.classList.toggle("open", active);
      const count = items.filter((item) => item.status === "active").length;
      xferTab.textContent = count > 0 ? `${opts.transferLabel || "传输"} ${count}` : opts.transferLabel || "传输";
      if (items.length === 0) {
        const empty = doc.createElement("div");
        empty.className = "xfer-empty";
        empty.textContent = opts.transferEmpty || "没有正在传输的文件";
        xferList.append(empty);
        return;
      }
      for (const item of items) {
        const row = doc.createElement("div");
        row.className = `xfer-row${item.status === "error" ? " error" : ""}`;
        const name = doc.createElement("div");
        name.className = "xfer-name";
        const title = doc.createElement("span");
        title.textContent = item.name;
        const meta = doc.createElement("span");
        const pct = item.size > 0 ? Math.min(100, Math.round((item.offset / item.size) * 100)) : item.status === "done" ? 100 : 0;
        const way = item.dir === "out" ? opts.transferOut || "发到对方" : opts.transferIn || "来自对方";
        meta.textContent = `${way} ${pct}%`;
        name.append(title, meta);
        const track = doc.createElement("div");
        track.className = "xfer-track";
        const fill = doc.createElement("i");
        fill.style.width = `${pct}%`;
        track.append(fill);
        row.append(name, track);
        xferList.append(row);
      }
    };
    paintTransfers([]);
    doc.body.classList.add("show-network");
    doc.body.append(stage, bar, hud, xfer);
    video = built;
    paintLink = (link: RemoteWindowLink) => {
      path.className = `path ${link.kind || "checking"}`;
      pathText.textContent = link.label;
      hudPath.textContent = link.label;
      const ms = link.latencyMs;
      const known = typeof ms === "number";
      pathTip.classList.toggle("off", !known);
      pathTip.textContent = known ? `${ms} ms` : "";
      path.title = known ? `${ms} ms` : "";
      quality.textContent = link.quality;
      quality.hidden = !link.quality;
      bar.classList.toggle("relay", link.kind === "derp");
      hudLatency.textContent = known ? `${ms} ms` : "";
      hudLatency.hidden = !known;
      const parts = [link.quality, link.label, known ? `${ms} ms` : ""].filter(Boolean);
      pictureLine.textContent = parts.join(" · ");
    };
    paintLink(opts.path);
    let actual = false;
    const applyFit = () => {
      video.classList.toggle("actual", actual);
      shot.classList.toggle("actual", actual);
      canvas.classList.toggle("actual", actual);
      const width = (canvas.style.display === "block" ? canvas.width : 0) || shot.naturalWidth || video.videoWidth;
      const height = (canvas.style.display === "block" ? canvas.height : 0) || shot.naturalHeight || video.videoHeight;
      const sized = canvas.style.display === "block" ? canvas : shot;
      if (actual && width > 0) {
        sized.style.width = `${width}px`;
        sized.style.height = `${height}px`;
      } else {
        shot.style.width = "";
        shot.style.height = "";
        canvas.style.width = "";
        canvas.style.height = "";
      }
      fitBtn.textContent = actual ? opts.fitLabel : opts.actualLabel;
    };
    fitBtn.addEventListener("click", (event) => {
      event.stopPropagation();
      actual = !actual;
      applyFit();
      bar.classList.remove("center-open");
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
  const frameSlot: FrameSlot = { busy: false, pending: "" };
  let painter: H264Painter | null = null;
  let cursorPng = "";
  const showVideo = () => {
    shot.style.display = "none";
    canvas.style.display = "block";
  };
  const showJpeg = () => {
    canvas.style.display = "none";
    shot.style.display = "";
  };
  const surface = () => (canvas.style.display === "block" ? canvas : shot);
  const applyFrame = (url: string) => {
    if (url) {
      showJpeg();
    }
    paintLatestFrame(shot, url, frameSlot);
  };
  const applyVideo = (frame: RemoteVideoFrame) => {
    showVideo();
    if (!painter || painter.canvas !== canvas) {
      painter?.close();
      painter = createH264Painter(canvas);
    }
    painter.paint(frame);
    const mark = cursor.dataset.mark;
    if (mark) {
      applyCursor(JSON.parse(mark) as RemoteCursor);
    }
  };
  const applyCursor = (mark: RemoteCursor) => {
    cursor.dataset.mark = JSON.stringify({ ...mark, png: undefined });
    if (mark.png && mark.png !== cursorPng) {
      cursorPng = mark.png;
      cursor.src = `data:image/png;base64,${mark.png}`;
    }
    const node = surface();
    const width = node instanceof HTMLCanvasElement ? node.width : node.naturalWidth;
    const height = node instanceof HTMLCanvasElement ? node.height : node.naturalHeight;
    if (canvas.style.display !== "block") {
      cursor.style.display = "none";
      return;
    }
    placeCursor(node, cursor, width, height, mark);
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
  let dragging = false;
  const syncChrome = () => {
    doc.body.classList.toggle("bar-away", bar.style.transform === "none");
  };
  const syncBar = () => {
    const fullscreen = Boolean(doc.fullscreenElement);
    fullBtn.textContent = fullscreen ? opts.exitFullscreenLabel : opts.fullscreenLabel;
  };
  fullBtn.addEventListener("click", (event) => {
    event.stopPropagation();
    toggleFullscreen();
    closeMenu();
  });
  const started = Date.now();
  const paintClock = () => {
    const text = formatRemoteClock(Date.now() - started);
    clock.textContent = text;
    hudTime.textContent = text;
    panelTime.textContent = `${opts.clockLabel || "连接时间"} ${text}`;
  };
  paintClock();
  const clockTimer = host.setInterval(paintClock, 1000);
  const closeMenu = () => {
    bar.classList.remove("center-open");
    panel.querySelectorAll(".item.open").forEach((node) => node.classList.remove("open"));
  };
  const menu = centerBtn.parentElement;
  menu?.addEventListener("pointerenter", () => bar.classList.add("center-open"));
  menu?.addEventListener("pointerleave", () => closeMenu());
  panel.addEventListener("pointerover", (event) => {
    const row = (event.target as HTMLElement | null)?.closest?.(".item.has-sub");
    panel.querySelectorAll(".item.open").forEach((node) => {
      if (node !== row) {
        node.classList.remove("open");
      }
    });
    if (!row) {
      return;
    }
    row.classList.add("open");
    const sub = row.querySelector(".sub");
    if (!(sub instanceof HTMLElement)) {
      return;
    }
    sub.style.left = "";
    sub.style.right = "";
    const box = sub.getBoundingClientRect();
    if (box.left < 8) {
      sub.style.right = "auto";
      sub.style.left = "calc(100% + 6px)";
    }
  });
  doc.addEventListener("pointerdown", (event) => {
    if (!bar.contains(event.target as Node)) {
      closeMenu();
    }
  });
  sasBtn.addEventListener("click", (event) => {
    event.stopPropagation();
    opts.onSAS?.();
    closeMenu();
  });
  endBtn.addEventListener("click", (event) => {
    event.stopPropagation();
    closeMenu();
    opts.onEnd();
    finish(true);
  });
  doc.addEventListener("fullscreenchange", syncBar);
  shot.addEventListener("dblclick", () => toggleFullscreen());
  networkBox.addEventListener("change", () => {
    bar.classList.toggle("show-network", networkBox.checked);
    doc.body.classList.toggle("show-network", networkBox.checked);
  });
  let drag: { dx: number; dy: number } | null = null;
  bar.addEventListener("pointerdown", (event) => {
    const target = event.target as HTMLElement | null;
    if (target?.closest("button, .menu, .panel, .path, label, input")) {
      return;
    }
    const box = bar.getBoundingClientRect();
    drag = { dx: event.clientX - box.left, dy: event.clientY - box.top };
    dragging = true;
    bar.classList.add("dragging");
    try {
      bar.setPointerCapture(event.pointerId);
    } catch {
      // Capture is optional.
    }
  });
  bar.addEventListener("pointermove", (event) => {
    if (!drag) {
      return;
    }
    const root = doc.body.getBoundingClientRect();
    const box = bar.getBoundingClientRect();
    const maxLeft = Math.max(8, root.width - box.width - 8);
    const maxTop = Math.max(8, root.height - Math.max(box.height, 36) - 8);
    const x = Math.min(maxLeft, Math.max(8, event.clientX - drag.dx - root.left));
    const y = Math.min(maxTop, Math.max(8, event.clientY - drag.dy - root.top));
    bar.style.left = `${x}px`;
    bar.style.top = `${y}px`;
    bar.style.right = "auto";
    bar.style.transform = "none";
    syncChrome();
  });
  const stopDrag = () => {
    if (!drag) {
      return;
    }
    drag = null;
    dragging = false;
    bar.classList.remove("dragging");
  };
  bar.addEventListener("pointerup", stopDrag);
  bar.addEventListener("pointercancel", stopDrag);

  let moveAt = 0;
  const pointOf = (event: PointerEvent) => {
    const node = surface();
    const box = node.getBoundingClientRect();
    const width = node instanceof HTMLCanvasElement ? node.width || video.videoWidth : node.naturalWidth || video.videoWidth;
    const height = node instanceof HTMLCanvasElement ? node.height || video.videoHeight : node.naturalHeight || video.videoHeight;
    return videoPoint(box, width, height, event.clientX, event.clientY);
  };
  const sendPointer = (event: PointerEvent, kind: "move" | "down" | "up") => {
    if (kind === "move") {
      const now = Date.now();
      if (now - moveAt < 16) {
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
  const bindSurface = (node: HTMLElement) => {
    node.addEventListener("pointermove", (event) => sendPointer(event, "move"));
    node.addEventListener("pointerdown", (event) => {
      node.focus();
      try {
        node.setPointerCapture(event.pointerId);
      } catch {
        // Capture is optional.
      }
      sendPointer(event, "down");
    });
    node.addEventListener("pointerup", (event) => sendPointer(event, "up"));
    node.addEventListener("contextmenu", (event) => event.preventDefault());
    node.addEventListener("wheel", (event) => {
      event.preventDefault();
      const dy = event.deltaY > 0 ? 1 : event.deltaY < 0 ? -1 : 0;
      if (dy) {
        opts.onInput({ kind: "wheel", dy });
      }
    });
  };
  bindSurface(shot);
  bindSurface(canvas);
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
    if (!event.code || !sendKeysBox.checked) {
      return;
    }
    event.preventDefault();
    void sendRemoteKey(event.code, down, event.ctrlKey || event.metaKey, event.altKey);
  };
  const syncKeys = () => armRemoteKeys(sendKeysBox.checked && doc.hasFocus());
  sendKeysBox.addEventListener("change", syncKeys);
  win.addEventListener("keydown", onKey(true));
  win.addEventListener("keyup", onKey(false));
  win.addEventListener("focus", syncKeys);
  win.addEventListener("blur", () => armRemoteKeys(false));
  armRemoteKeys(true);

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
    armRemoteKeys(false);
    painter?.close();
    painter = null;
    host.clearInterval(timer);
    host.clearInterval(clockTimer);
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
    setVideo: applyVideo,
    setCursor: applyCursor,
    setLink: (link) => paintLink(link),
    setTransfers: (items) => paintTransfers(items),
    close: () => finish(true),
  };
}
