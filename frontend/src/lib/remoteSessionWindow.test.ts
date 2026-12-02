import { afterEach, describe, expect, it, vi } from "vitest";
import { openRemoteSessionWindow, paintLatestFrame } from "./remoteSessionWindow";

function stream(): MediaStream {
  const track = { kind: "video", getSettings: () => ({ width: 1280, height: 720 }) };
  return { getVideoTracks: () => [track], getTracks: () => [track] } as unknown as MediaStream;
}

function fakePopup() {
  const doc = document.implementation.createHTMLDocument("");
  const popup = {
    document: doc,
    closed: false,
    close: vi.fn(() => {
      popup.closed = true;
    }),
    focus: vi.fn(),
    addEventListener: vi.fn(),
    stop: vi.fn(),
  };
  return popup;
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
});

describe("remote session window", () => {
  it("treats the side bars as outside the desktop", () => {
    const popup = fakePopup();
    vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
    const onInput = vi.fn();
    const handle = openRemoteSessionWindow({
      title: "远程连接",
      peer: "tc:desk",
      stream: stream(),
      controllingLabel: "正在控制",
      path: { kind: "direct", label: "直连", quality: "720p" },
      fitLabel: "适应窗口",
      actualLabel: "原始大小",
      fullscreenLabel: "全屏",
      exitFullscreenLabel: "退出全屏",
      endLabel: "结束",
      onInput,
      onEnd: vi.fn(),
      onClosed: vi.fn(),
    });
    const canvas = popup.document.body.querySelector("canvas.shot");
    const stage = popup.document.body.querySelector(".stage");
    if (!(canvas instanceof HTMLCanvasElement) || !(stage instanceof HTMLElement) || !handle) {
      throw new Error("missing picture");
    }
    canvas.width = 1600;
    canvas.height = 1000;
    canvas.style.display = "block";
    const rect = (left: number, top: number, width: number, height: number) =>
      ({ left, top, width, height, right: left + width, bottom: top + height, x: left, y: top, toJSON: () => ({}) }) as DOMRect;
    stage.getBoundingClientRect = () => rect(0, 40, 400, 100);
    canvas.dispatchEvent(new PointerEvent("pointermove", { clientX: 120, clientY: 40, bubbles: true }));
    expect(onInput).toHaveBeenCalledWith(expect.objectContaining({ kind: "move", x: 0, y: 0 }));
    onInput.mockClear();
    canvas.dispatchEvent(new PointerEvent("pointerdown", { clientX: 10, clientY: 40, bubbles: true }));
    expect(onInput).not.toHaveBeenCalled();
  });

  it("decodes the newest picture and drops the ones still waiting", () => {
    const img = document.createElement("img");
    const slot = { busy: false, pending: "" };
    paintLatestFrame(img, "data:image/jpeg;base64,aaaa", slot);
    expect(img.getAttribute("src")).toBe("data:image/jpeg;base64,aaaa");
    paintLatestFrame(img, "data:image/jpeg;base64,bbbb", slot);
    paintLatestFrame(img, "data:image/jpeg;base64,cccc", slot);
    expect(img.getAttribute("src")).toBe("data:image/jpeg;base64,aaaa");
    img.dispatchEvent(new Event("load"));
    expect(img.getAttribute("src")).toBe("data:image/jpeg;base64,cccc");
  });

  it("opens a separate window with fullscreen and end", () => {
    const popup = fakePopup();
    const open = vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
    const onEnd = vi.fn();
    const handle = openRemoteSessionWindow({
      title: "远程连接",
      peer: "tc:desk",
      stream: stream(),
      controllingLabel: "正在控制",
      path: { kind: "direct", label: "直连", quality: "720p" },
      fitLabel: "适应窗口",
      actualLabel: "原始大小",
      fullscreenLabel: "全屏",
      exitFullscreenLabel: "退出全屏",
      endLabel: "结束",
      onInput: vi.fn(),
      onEnd,
      onClosed: vi.fn(),
    });
    expect(handle).not.toBeNull();
    expect(open.mock.calls[0]?.[0]).toBe("about:blank");
    expect(open.mock.calls[0]?.[1]).toBe("tailcat-remote-session");
    expect(popup.document.title).toBe("远程连接");
    expect(popup.document.body.querySelector("video")).toBeTruthy();
    expect(popup.document.body.textContent).toContain("正在控制");
    expect(popup.document.body.textContent).toContain("tc:desk");
    expect(popup.document.body.textContent).toContain("直连");
    expect(popup.document.body.textContent).toContain("720p");
    expect(popup.document.body.querySelector(".path")?.className).toContain("direct");
    expect(popup.document.body.querySelector("video")?.muted).toBe(true);
    handle?.setFrame("data:image/jpeg;base64,aaaa");
    expect(popup.document.body.querySelector("img.shot")?.getAttribute("src")).toBe("data:image/jpeg;base64,aaaa");
    expect(popup.document.body.querySelector(".path-tip")?.classList.contains("off")).toBe(true);
    expect(popup.document.head.querySelector("link[rel='icon']")).toBeTruthy();
    handle?.setLink({ kind: "direct", label: "直连", quality: "720p", latencyMs: 38 });
    expect(popup.document.body.querySelector(".path-tip")?.textContent).toBe("38 ms");
    expect(popup.document.body.querySelector(".path-tip")?.classList.contains("off")).toBe(false);
    expect(popup.document.body.querySelector(".path")?.getAttribute("title")).toBe("38 ms");
    expect(popup.document.body.querySelector(".clock")?.textContent).toBe("00:00:00");
    expect(popup.document.body.textContent).toContain("控制中心");
    popup.document.body.querySelector<HTMLButtonElement>(".fit")?.click();
    expect(popup.document.body.querySelector("video")?.classList.contains("actual")).toBe(true);
    handle?.setLink({ kind: "derp", label: "中继", quality: "" });
    expect(popup.document.body.textContent).toContain("中继");
    expect(popup.document.body.querySelector(".path")?.className).toContain("derp");
    expect(popup.document.body.querySelector(".quality")?.hasAttribute("hidden")).toBe(true);
    const requestFullscreen = vi.fn().mockResolvedValue(undefined);
    popup.document.documentElement.requestFullscreen = requestFullscreen;
    popup.document.body.querySelector<HTMLButtonElement>(".full")?.click();
    expect(requestFullscreen).toHaveBeenCalledOnce();
    popup.document.body.querySelector<HTMLButtonElement>(".end")?.click();
    expect(onEnd).toHaveBeenCalledOnce();
    expect(popup.close).toHaveBeenCalled();
  });

  it("counts the connection and sends Ctrl+Alt+Del from the control center", () => {
    vi.useFakeTimers();
    const popup = fakePopup();
    vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
    const onSAS = vi.fn();
    openRemoteSessionWindow({
      title: "远程连接",
      peer: "tc:desk",
      stream: stream(),
      controllingLabel: "正在控制",
      path: { kind: "direct", label: "直连", quality: "1080p" },
      fitLabel: "适应窗口",
      actualLabel: "原始大小",
      fullscreenLabel: "全屏",
      exitFullscreenLabel: "退出全屏",
      endLabel: "结束",
      onInput: vi.fn(),
      onEnd: vi.fn(),
      onClosed: vi.fn(),
      onSAS,
    });
    vi.advanceTimersByTime(2000);
    expect(popup.document.body.querySelector(".clock")?.textContent).toBe("00:00:02");
    expect(popup.document.body.querySelector(".bar")?.classList.contains("away")).toBe(false);
    expect(popup.document.body.textContent).toContain("画质");
    expect(popup.document.body.textContent).toContain("窗口");
    expect(popup.document.body.textContent).toContain("安全");
    expect(popup.document.body.textContent).toContain("外设");
    expect(popup.document.body.textContent).toContain("智能鼠标");
    popup.document.body.querySelector<HTMLButtonElement>(".mouse-choice[data-mode='local']")?.click();
    expect(popup.document.body.querySelector(".mouse-choice.on")?.getAttribute("data-mode")).toBe("local");
    expect(popup.document.body.textContent).toContain("更多");
    expect(popup.document.body.querySelector<HTMLInputElement>(".send-keys")?.checked).toBe(true);
    expect(popup.document.body.querySelector("button.center")).toBeNull();
    popup.document.body.querySelector(".menu")?.dispatchEvent(new PointerEvent("pointerenter"));
    expect(popup.document.body.querySelector(".bar")?.classList.contains("center-open")).toBe(true);
    popup.document.body.querySelector<HTMLButtonElement>(".picture-choice[data-id='1080p']")?.click();
    expect(popup.document.body.querySelector(".picture-choice.on")?.getAttribute("data-id")).toBe("1080p");
    popup.document.body.querySelector<HTMLButtonElement>(".sas")?.click();
    expect(onSAS).toHaveBeenCalledOnce();
  });

  it("drags the status bar and keeps it visible while auto-hide is off", () => {
    vi.useFakeTimers();
    const popup = fakePopup();
    vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
    openRemoteSessionWindow({
      title: "远程连接",
      peer: "tc:desk",
      stream: stream(),
      controllingLabel: "正在控制",
      path: { kind: "direct", label: "直连", quality: "1080p" },
      fitLabel: "适应窗口",
      actualLabel: "原始大小",
      fullscreenLabel: "全屏",
      exitFullscreenLabel: "退出全屏",
      endLabel: "结束",
      onInput: vi.fn(),
      onEnd: vi.fn(),
      onClosed: vi.fn(),
    });
    const bar = popup.document.body.querySelector<HTMLDivElement>(".bar");
    expect(bar).toBeTruthy();
    bar?.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, clientX: 30, clientY: 20, pointerId: 1 }));
    bar?.dispatchEvent(new PointerEvent("pointermove", { bubbles: true, clientX: 90, clientY: 70, pointerId: 1 }));
    expect(bar?.classList.contains("dragging")).toBe(true);
    expect(bar?.style.transform).toBe("none");
    expect(bar?.style.left).not.toBe("");
    bar?.dispatchEvent(new PointerEvent("pointerup", { bubbles: true, clientX: 90, clientY: 70, pointerId: 1 }));
    expect(bar?.classList.contains("dragging")).toBe(false);
    vi.advanceTimersByTime(2000);
    expect(bar?.classList.contains("away")).toBe(false);
  });

  it("does not end the visit when the popup is already closed", () => {
    vi.useFakeTimers();
    const popup = fakePopup();
    popup.closed = true;
    vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
    const onClosed = vi.fn();
    const onFailed = vi.fn();
    const handle = openRemoteSessionWindow({
      title: "远程连接",
      peer: "tc:desk",
      stream: stream(),
      controllingLabel: "正在控制",
      path: { kind: "checking", label: "正在检测线路", quality: "" },
      fitLabel: "适应窗口",
      actualLabel: "原始大小",
      fullscreenLabel: "全屏",
      exitFullscreenLabel: "退出全屏",
      endLabel: "结束",
      onInput: vi.fn(),
      onEnd: vi.fn(),
      onClosed,
      onFailed,
      pollMs: 400,
    });
    expect(handle).toBeNull();
    vi.advanceTimersByTime(2000);
    expect(onClosed).not.toHaveBeenCalled();
    expect(onFailed).not.toHaveBeenCalled();
  });

  it("reports a close only after the window was actually open", () => {
    vi.useFakeTimers();
    const popup = fakePopup();
    vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
    const onClosed = vi.fn();
    const onFailed = vi.fn();
    openRemoteSessionWindow({
      title: "远程连接",
      peer: "tc:desk",
      stream: null,
      controllingLabel: "正在控制",
      path: { kind: "checking", label: "正在检测线路", quality: "" },
      fitLabel: "适应窗口",
      actualLabel: "原始大小",
      fullscreenLabel: "全屏",
      exitFullscreenLabel: "退出全屏",
      endLabel: "结束",
      onInput: vi.fn(),
      onEnd: vi.fn(),
      onClosed,
      onFailed,
      pollMs: 400,
    });
    vi.advanceTimersByTime(400);
    expect(onClosed).not.toHaveBeenCalled();
    expect(onFailed).not.toHaveBeenCalled();
    popup.closed = true;
    vi.advanceTimersByTime(400);
    expect(onClosed).toHaveBeenCalledOnce();
    expect(onFailed).not.toHaveBeenCalled();
  });

  it("does not report a user close when the popup vanishes before it is shown", () => {
    vi.useFakeTimers();
    const popup = fakePopup();
    vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
    const onClosed = vi.fn();
    const onFailed = vi.fn();
    openRemoteSessionWindow({
      title: "远程连接",
      peer: "tc:desk",
      stream: null,
      controllingLabel: "正在控制",
      path: { kind: "checking", label: "正在检测线路", quality: "" },
      fitLabel: "适应窗口",
      actualLabel: "原始大小",
      fullscreenLabel: "全屏",
      exitFullscreenLabel: "退出全屏",
      endLabel: "结束",
      onInput: vi.fn(),
      onEnd: vi.fn(),
      onClosed,
      onFailed,
      pollMs: 400,
    });
    popup.closed = true;
    vi.advanceTimersByTime(1200);
    expect(onClosed).not.toHaveBeenCalled();
    expect(onFailed).toHaveBeenCalledOnce();
  });

  it("opens the transfer list when a copied file finishes", () => {
    const popup = fakePopup();
    vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
    const handle = openRemoteSessionWindow({
      title: "远程连接",
      peer: "tc:desk",
      stream: stream(),
      controllingLabel: "正在控制",
      path: { kind: "direct", label: "直连", quality: "720p" },
      fitLabel: "适应窗口",
      actualLabel: "原始大小",
      fullscreenLabel: "全屏",
      exitFullscreenLabel: "退出全屏",
      endLabel: "结束",
      onInput: vi.fn(),
      onEnd: vi.fn(),
      onClosed: vi.fn(),
    });
    vi.useFakeTimers();
    handle?.setTransfers([{ id: "1", name: "note.txt", offset: 4, size: 4, dir: "out", status: "done" }]);
    const bar = popup.document.body.querySelector(".bar");
    const xfer = bar?.querySelector(".xfer");
    const center = bar?.querySelector(".center");
    expect(xfer?.classList.contains("open")).toBe(true);
    vi.advanceTimersByTime(3000);
    expect(xfer?.classList.contains("open")).toBe(false);
    handle?.setTransfers([{ id: "1", name: "note.txt", offset: 4, size: 4, dir: "out", status: "done" }]);
    expect(xfer?.classList.contains("open")).toBe(false);
    expect(center).toBeTruthy();
    expect(xfer && center ? xfer.compareDocumentPosition(center) & Node.DOCUMENT_POSITION_FOLLOWING : 0).toBeTruthy();
    expect(popup.document.body.textContent).toContain("note.txt");
    expect(popup.document.body.textContent).toContain("100%");
    expect(popup.document.body.textContent).toContain("帧率");
    popup.document.body.querySelector<HTMLButtonElement>(".fps-choice[data-fps='30']")?.click();
    expect(popup.document.body.querySelector(".fps-choice.on")?.getAttribute("data-fps")).toBe("30");
  });

  it("shows how many frames arrived in the connection info", () => {
    vi.useFakeTimers();
    const popup = fakePopup();
    vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
    const handle = openRemoteSessionWindow({
      title: "远程连接",
      peer: "tc:desk",
      stream: stream(),
      controllingLabel: "正在控制",
      path: { kind: "direct", label: "直连", quality: "720p" },
      fitLabel: "适应窗口",
      actualLabel: "原始大小",
      fullscreenLabel: "全屏",
      exitFullscreenLabel: "退出全屏",
      endLabel: "结束",
      onInput: vi.fn(),
      onEnd: vi.fn(),
      onClosed: vi.fn(),
    });
    handle?.setFrame("data:image/jpeg;base64,aaaa");
    handle?.setFrame("data:image/jpeg;base64,bbbb");
    vi.advanceTimersByTime(1000);
    expect(popup.document.body.querySelector(".bar .fps")?.textContent).toBe("2 fps");
    expect(popup.document.body.querySelector(".hud .fps")?.textContent).toBe("2 fps");
  });

  it("returns null when the popup is blocked", () => {
    vi.spyOn(window, "open").mockReturnValue(null);
    expect(
      openRemoteSessionWindow({
      title: "远程连接",
      peer: "",
      stream: stream(),
      controllingLabel: "正在控制",
      path: { kind: "checking", label: "正在检测线路", quality: "" },
      fitLabel: "适应窗口",
      actualLabel: "原始大小",
      fullscreenLabel: "全屏",
        exitFullscreenLabel: "退出全屏",
        endLabel: "结束",
        onInput: vi.fn(),
        onEnd: vi.fn(),
        onClosed: vi.fn(),
      }),
    ).toBeNull();
  });
});
