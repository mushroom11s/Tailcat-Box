import { afterEach, describe, expect, it, vi } from "vitest";
import { openRemoteSessionWindow } from "./remoteSessionWindow";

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
