import { cleanup, fireEvent, render, screen, act, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "./App";
import ChatPage, { type ChatMessage } from "./pages/ChatPage";
import { LocaleProvider } from "./i18n";

beforeEach(() => {
  localStorage.setItem("tailcat-locale", "en");
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

async function renderApp() {
  const view = render(
    <LocaleProvider>
      <App />
    </LocaleProvider>,
  );
  fireEvent.click(document.querySelector(".nav-chat > .nav-btn") as HTMLElement);
  return view;
}

const burnedText: ChatMessage = {
  id: "burn-1",
  direction: "in",
  type: "text",
  body: "secret",
  burn: true,
  ttlSec: 0,
  at: "2026-09-22T00:00:00.000Z",
};

describe("phase 2 files and burn", () => {
  it("sends a dropped image to an official peer as a full transfer", async () => {
    const user = userEvent.setup();
    await renderApp();
    await user.click(screen.getByRole("button", { name: "Create temporary room" }));
    await screen.findByRole("button", { name: "Copy" });
    await user.click(screen.getByRole("button", { name: "Show room details" }));
    await user.type(screen.getByLabelText("Peer"), "tc:fake-official");
    await user.click(screen.getByRole("button", { name: "Connect" }));
    await user.click(screen.getByRole("switch", { name: "Burn" }));
    await user.type(screen.getByLabelText("Message"), "kept");
    await user.click(screen.getByRole("button", { name: "Send" }));
    expect(await screen.findByText("They may keep a copy.")).toBeTruthy();

    const file = new File([Uint8Array.from([1, 2, 3, 4])], "pic.png", { type: "image/png" });
    fireEvent.drop(window, { dataTransfer: { files: [file], types: ["Files"] } });
    expect(await screen.findByRole("img", { name: "pic.png" })).toBeTruthy();
    expect(screen.queryByText("This peer can't resume, so the whole file is sent again.")).toBeNull();
    expect(screen.queryByText(/\d+ \/ \d+/)).toBeNull();
  });

  it("uses the burn badge when the peer advertises burn", async () => {
    const user = userEvent.setup();
    await renderApp();
    await user.click(screen.getByRole("button", { name: "Create temporary room" }));
    await screen.findByRole("button", { name: "Copy" });
    await user.click(screen.getByRole("button", { name: "Show room details" }));
    await user.type(screen.getByLabelText("Peer"), "tc:fake-box");
    await user.click(screen.getByRole("button", { name: "Connect" }));
    await user.click(screen.getByRole("switch", { name: "Burn" }));
    await user.type(screen.getByLabelText("Message"), "gone");
    await user.click(screen.getByRole("button", { name: "Send" }));
    expect(await screen.findByText("Removed on their side after they open it.")).toBeTruthy();
  });

  it("keeps a burned message collapsed until Reveal, then discards it", async () => {
    const user = userEvent.setup();
    const onDiscard = vi.fn().mockResolvedValue(undefined);
    render(
      <LocaleProvider>
        <ChatPage
          address="tc:room"
          peer="tc:peer"
          messages={[burnedText]}
          roomError=""
          onConnect={vi.fn()}
          onSend={vi.fn()}
          onDiscard={onDiscard}
          onRetry={vi.fn()}
        />
      </LocaleProvider>,
    );
    expect(screen.queryByText("secret")).toBeNull();
    expect(screen.getByText("Burn after reading")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Reveal" }));
    expect(screen.getByText("secret")).toBeTruthy();
    expect(screen.getByText("3")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Close" })).toBeNull();
    fireEvent.keyDown(window, { key: "Escape" });
    expect(document.querySelector(".chat-msg.dissolving")).toBeTruthy();
    await waitFor(() => expect(onDiscard).toHaveBeenCalledWith("burn-1"));
  });

  it("discards a burned message when the countdown reaches zero", async () => {
    vi.useFakeTimers();
    const onDiscard = vi.fn().mockResolvedValue(undefined);
    render(
      <LocaleProvider>
        <ChatPage
          address="tc:room"
          peer="tc:peer"
          messages={[{ ...burnedText, ttlSec: 2 }]}
          roomError=""
          onConnect={vi.fn()}
          onSend={vi.fn()}
          onDiscard={onDiscard}
          onRetry={vi.fn()}
        />
      </LocaleProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "Reveal" }));
    expect(screen.getByText("secret")).toBeTruthy();
    expect(screen.getByText("3")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Close" })).toBeNull();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3500);
    });
    expect(onDiscard).toHaveBeenCalledWith("burn-1");
  });

  it("burns the sender's copy on the same countdown", async () => {
    vi.useFakeTimers();
    const onDiscard = vi.fn().mockResolvedValue(undefined);
    render(
      <LocaleProvider>
        <ChatPage
          address="tc:room"
          peer="tc:peer"
          messages={[{ ...burnedText, id: "out-1", direction: "out", body: "mine" }]}
          roomError=""
          onConnect={vi.fn()}
          onSend={vi.fn()}
          onDiscard={onDiscard}
          onRetry={vi.fn()}
        />
      </LocaleProvider>,
    );
    expect(screen.getByText("mine")).toBeTruthy();
    expect(screen.getByText("3")).toBeTruthy();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3500);
    });
    expect(onDiscard).toHaveBeenCalledWith("out-1");
  });

  it("shows resume progress and Resend on a failed transfer", () => {
    render(
      <LocaleProvider>
        <ChatPage
          address="tc:room"
          peer="tc:peer"
          messages={[]}
          transfers={[
            {
              id: "t1",
              offset: 32,
              size: 40,
              mode: "resume",
              status: "error",
              error: "Could not reach peer. Check the address and that they are online.",
            },
          ]}
          roomError=""
          onConnect={vi.fn()}
          onSend={vi.fn()}
          onResend={vi.fn()}
          onRetry={vi.fn()}
        />
      </LocaleProvider>,
    );
    expect(screen.queryByText("32 / 40")).toBeNull();
    const resend = screen.getByRole("button", { name: "Resend" });
    expect(resend.querySelector("svg")).toBeTruthy();
    expect(resend.textContent).toBe("");
    expect(screen.getByText("Could not reach peer. Check the address and that they are online.")).toBeTruthy();
  });

  it("shows the peer avatar beside an incoming file while it is still sending", () => {
    const { container } = render(
      <LocaleProvider>
        <ChatPage
          address="tc:room"
          peer="tc:peer"
          messages={[]}
          transfers={[
            { id: "in-1", offset: 4, size: 40, mode: "resume", status: "active", name: "shot.png", dir: "in" },
            { id: "out-1", offset: 4, size: 40, mode: "resume", status: "active", name: "mine.png", dir: "out" },
          ]}
          roomError=""
          onConnect={vi.fn()}
          onSend={vi.fn()}
          onRetry={vi.fn()}
        />
      </LocaleProvider>,
    );
    expect(container.querySelectorAll(".chat-msg.in .chat-avatar")).toHaveLength(1);
    expect(container.querySelector(".chat-msg.out .chat-avatar")).toBeNull();
    expect(container.querySelector(".chat-msg.in .chat-file-ring")).toBeTruthy();
    expect(container.querySelector(".chat-msg.out .chat-file-ring")).toBeTruthy();
  });

  it("spins around an incoming file that has not started yet", () => {
    const { container } = render(
      <LocaleProvider>
        <ChatPage
          address="tc:room"
          peer="tc:peer"
          messages={[]}
          transfers={[
            { id: "in-1", offset: 0, size: 40, mode: "resume", status: "meta", name: "shot.png", dir: "in" },
            { id: "out-1", offset: 0, size: 40, mode: "resume", status: "meta", name: "mine.png", dir: "out" },
          ]}
          roomError=""
          onConnect={vi.fn()}
          onSend={vi.fn()}
          onRetry={vi.fn()}
        />
      </LocaleProvider>,
    );
    expect(container.querySelector(".chat-msg.in .chat-file-ring.is-waiting")).toBeTruthy();
    expect(container.querySelector(".chat-msg.out .chat-file-ring")).toBeNull();
  });

  it("shows the save warning on a burned file", async () => {
    const user = userEvent.setup();
    const onSave = vi.fn().mockResolvedValue(undefined);
    const onDiscard = vi.fn().mockResolvedValue(undefined);
    render(
      <LocaleProvider>
        <ChatPage
          address="tc:room"
          peer="tc:peer"
          messages={[
            {
              id: "file-1",
              direction: "in",
              type: "file",
              name: "notes.txt",
              mime: "text/plain",
              size: 4,
              burn: true,
              ttlSec: 0,
              at: "2026-09-22T00:00:00.000Z",
            },
          ]}
          roomError=""
          onConnect={vi.fn()}
          onSend={vi.fn()}
          onSave={onSave}
          onDiscard={onDiscard}
          onRetry={vi.fn()}
        />
      </LocaleProvider>,
    );
    expect(screen.getByText("Saving a copy keeps the file on disk.")).toBeTruthy();
    expect(screen.queryByText("notes.txt · 4")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(onSave).toHaveBeenCalledWith("file-1");
    await waitFor(() => expect(onDiscard).toHaveBeenCalledWith("file-1"));
  });
});
