import { Fragment, useEffect, useLayoutEffect, useRef, useState, type ChangeEvent, type ClipboardEvent, type CSSProperties, type KeyboardEvent, type MouseEvent as ReactMouseEvent, type PointerEvent, type ReactNode, type RefObject } from "react";
import { createPortal } from "react-dom";
import { OnFileDrop, OnFileDropOff } from "../../wailsjs/runtime/runtime";
import CallStatus from "../components/CallStatus";
import HelpTip from "../components/HelpTip";
import QrScanButton from "../components/QrScanButton";
import RelayCascade from "../components/RelayCascade";
import QrShareButton from "../components/QrShareButton";
import ScreenDeskView from "../components/ScreenDeskView";
import ScreenSharePopout from "../components/ScreenSharePopout";
import VoiceNote from "../components/VoiceNote";
import iconUrl from "../assets/icon.png";
import roomQrMark from "../assets/room-qr-cat.png?inline";
import { useI18n, type MessageKey } from "../i18n";
import { useClipboardFieldPaste, type PasteFailure } from "../lib/clipboardPaste";
import { copyQrImage } from "../lib/copyQrImage";
import { encodeQrDataURL, extractShareableAddress } from "../lib/qr";
import { linkParts } from "../lib/chatLinks";
import { highlightParts } from "../lib/chatSearch";
import { localizeChatError, systemText } from "../lib/chatText";
import { purgeDiscardIds } from "../lib/chatPurge";
import { createLiveCall, type CallMode, type CallRecord, type CallView, type LiveCall, type LiveDevices } from "../lib/liveCall";
import { useScreenDesk } from "../lib/screenDesk";
import { callModeLabel, callRecordMode, callRecordOutcome, callRecordText } from "../lib/callRecord";
import { audioBytesToBase64, formatRecordElapsed } from "../lib/voiceBubble";
import { startVoiceCapture, type VoiceCapture } from "../lib/voiceCapture";
import { readPlayedVoices, rememberPlayedVoice } from "../lib/voicePlayed";
import { formatBytes } from "../lib/miao";
import { displayNickname } from "../lib/nickname";
import { labelPeerAddress, remarkAddress, remarkFor, type RemarkMap } from "../lib/remark";
import { abbreviateAddress } from "../lib/roomLabel";
import { hasWailsBindings, openHttpURL, selectFiles } from "../lib/wails";

async function writeClipboard(text: string): Promise<void> {
  const value = text.replaceAll("\u00a0", " ");
  if (!value) {
    return;
  }
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(value);
      return;
    }
  } catch {
    // The webview can reject the async clipboard while a menu is open.
  }
  const area = document.createElement("textarea");
  area.value = value;
  area.setAttribute("readonly", "");
  area.style.position = "fixed";
  area.style.left = "-9999px";
  document.body.appendChild(area);
  area.select();
  document.execCommand("copy");
  area.remove();
}

function selectionInside(root: HTMLElement): string {
  const sel = window.getSelection();
  if (!sel || sel.isCollapsed) {
    return "";
  }
  const node = sel.anchorNode;
  if (!node || !root.contains(node)) {
    return "";
  }
  return sel.toString();
}

function clipboardFiles(data: DataTransfer | null): File[] {
  if (!data) {
    return [];
  }
  const found: File[] = [];
  if (data.items && data.items.length > 0) {
    for (const item of Array.from(data.items)) {
      if (item.kind !== "file") {
        continue;
      }
      const file = item.getAsFile();
      if (file) {
        found.push(file);
      }
    }
  }
  if (found.length === 0 && data.files && data.files.length > 0) {
    found.push(...Array.from(data.files));
  }
  return found;
}

const PASTE_REPEAT_MS = 1000;

function filePasteKey(file: { name: string; size: number }): string {
  return `file\0${file.name}\0${file.size}`;
}

function pathPasteKey(path: string): string {
  return `path\0${path}`;
}

/** First paste of a file sends. Another paste of that same file inside the
 * quiet window does not, so one Ctrl+V cannot land twice. */
export function takeRepeatedPaste(seen: Map<string, number>, key: string, now: number, gap = PASTE_REPEAT_MS): boolean {
  const previous = seen.get(key);
  seen.set(key, now);
  for (const [token, at] of seen) {
    if (token !== key && now - at >= gap) {
      seen.delete(token);
    }
  }
  return previous == null || now - previous >= gap;
}

function clipboardPaths(data: DataTransfer | null): string[] {
  const raw = data?.getData("text/uri-list") ?? "";
  if (!raw.trim()) {
    return [];
  }
  const paths: string[] = [];
  for (const line of raw.split(/\r?\n/)) {
    const text = line.trim();
    if (!text || text.startsWith("#") || !text.toLowerCase().startsWith("file:")) {
      continue;
    }
    try {
      const url = new URL(text);
      let path = decodeURIComponent(url.pathname);
      if (/^\/[A-Za-z]:/.test(path)) {
        path = path.slice(1);
      }
      if (path) {
        paths.push(path);
      }
    } catch {
      // A malformed file URI is not a file to send.
    }
  }
  return paths;
}

type HistoryTab = "all" | "file" | "media" | "link" | "voice" | "call" | "date";

const historyTabs: HistoryTab[] = ["all", "file", "media", "link", "voice", "call", "date"];

const historyTabLabel: Record<HistoryTab, MessageKey> = {
  all: "chatHistoryAll",
  file: "chatHistoryFiles",
  media: "chatHistoryMedia",
  link: "chatHistoryLinks",
  voice: "chatHistoryVoice",
  call: "chatHistoryCalls",
  date: "chatHistoryDate",
};

function historyKind(msg: ChatMessage, openId?: string): HistoryTab | "" {
  if (msg.direction === "system") {
    return "";
  }
  if (msg.burn && msg.direction === "in" && openId !== msg.id) {
    return "";
  }
  if (msg.type === "call") {
    return "call";
  }
  if (msg.type === "voice") {
    return "voice";
  }
  if (msg.type === "file") {
    const mime = msg.mime ?? "";
    const name = msg.name ?? "";
    if (mime.startsWith("image/") || /\.(png|jpe?g|gif|webp|bmp|heic)$/i.test(name)) {
      return "media";
    }
    return "file";
  }
  if (/https?:\/\/\S+/i.test(msg.body ?? "")) {
    return "link";
  }
  return "all";
}

function groupHistory(items: ChatMessage[]): { day: string; items: ChatMessage[] }[] {
  const groups: { day: string; items: ChatMessage[] }[] = [];
  for (const msg of items) {
    const day = new Date(msg.at).toLocaleDateString();
    const last = groups[groups.length - 1];
    if (!last || last.day !== day) {
      groups.push({ day, items: [msg] });
    } else {
      last.items.push(msg);
    }
  }
  return groups;
}

export type ChatMessage = {
  id: string;
  direction: "in" | "out" | "system";
  type: string;
  code?: string;
  body?: string;
  at: string;
  name?: string;
  mime?: string;
  size?: number;
  burn?: boolean;
  ttlSec?: number;
  peer?: string;
  preview?: string;
  fileId?: string;
  duration?: number;
  audio?: string;
};

export type ChatTransfer = {
  id: string;
  offset: number;
  size: number;
  mode: string;
  status?: string;
  name?: string;
  mime?: string;
  preview?: string;
  error?: string;
  dir?: string;
};

type Props = {
  address: string;
  peer: string;
  caps?: string[];
  messages: ChatMessage[];
  /** First unread inbound message when the room was opened; a "New messages" line sits above it. */
  newMarkerId?: string;
  transfers?: ChatTransfer[];
  roomError: string;
  onConnect: (addr: string) => Promise<void>;
  onSend: (body: string, burn: boolean, ttlSec: number) => Promise<void>;
  onSendVoice?: (mime: string, durationSec: number, audio: Uint8Array, burn: boolean, ttlSec: number) => Promise<void>;
  startCapture?: () => Promise<VoiceCapture>;
  canPlayMime?: (mime: string) => boolean;
  decodeVoice?: (mime: string, audio: string) => Promise<string | null>;
  onSendPath?: (path: string, burn: boolean, ttlSec: number) => Promise<string>;
  onSendBrowserFile?: (file: File, burn: boolean, ttlSec: number) => Promise<string>;
  onDiscard?: (id: string) => Promise<void>;
  onResend?: (id: string) => Promise<void>;
  onSave?: (id: string) => Promise<void>;
  onRetry: () => Promise<void>;
  initialPeerDraft?: string;
  initialComposer?: string;
  initialBurn?: boolean;
  onRoomDraft?: (draft: { peer: string; composer: string; burn: boolean }) => void;
  onSendSignal?: (metaJSON: string) => Promise<void>;
  incomingSignal?: { seq: number; data: string } | null;
  liveMedia?: LiveDevices;
  peerConnection?: new (config?: RTCConfiguration) => RTCPeerConnection;
  shellCall?: LiveCall;
  shellView?: CallView;
  shellScreenOpen?: boolean;
  onShellScreenPopout?: () => void;
  onBindCall?: () => void | Promise<void>;
  /** Saves a finished call to the transcript. Only the page's own call uses it; the shell call records in App. */
  onRecordCall?: (record: CallRecord) => Promise<void>;
  nickname?: string;
  notifyNote?: string;
  remarks?: RemarkMap;
  onRemark?: (address: string, raw: string, commit: boolean) => void;
  onSSH?: (address: string) => void;
  relay?: string;
  onRelay?: (token: string) => void;
  roomName?: string;
  onRoomName?: (name: string) => void;
};

const noRemarks: RemarkMap = {};

/** Pixels from the bottom that still count as "following" the transcript. */
const NEAR_BOTTOM_PX = 80;

function isNearBottom(el: HTMLElement): boolean {
  return el.scrollHeight - el.scrollTop - el.clientHeight <= NEAR_BOTTOM_PX;
}


function peerPasteKey(reason: PasteFailure): MessageKey {
  if (reason === "empty") {
    return "qrPasteEmpty";
  }
  if (reason === "unusable") {
    return "qrPasteUnusable";
  }
  if (reason === "denied") {
    return "qrPasteDenied";
  }
  if (reason === "no-qr") {
    return "qrNotFound";
  }
  return "chatAddrError";
}

function RoomTools({ address, compact }: { address: string; compact?: boolean }) {
  const { t } = useI18n();
  const text = address.trim();
  const [src, setSrc] = useState("");
  useEffect(() => {
    let live = true;
    if (!text) {
      setSrc("");
      return () => {
        live = false;
      };
    }
    void encodeQrDataURL(text, { errorCorrectionLevel: "H", centerMark: roomQrMark })
      .then((url) => {
        if (live) {
          setSrc(url);
        }
      })
      .catch(() => {
        if (live) {
          setSrc("");
        }
      });
    return () => {
      live = false;
    };
  }, [text]);
  if (!text) {
    return null;
  }
  return (
    <>
      <code className={compact ? "chat-identity-addr" : "chat-address"} title={text}>
        {text}
      </code>
      <button
        className="btn btn-ghost"
        type="button"
        aria-label={t("copy")}
        title={text}
        disabled={!src}
        onClick={(event) => {
          event.stopPropagation();
          if (src) {
            void copyQrImage(src, text).catch(() => undefined);
          }
        }}
      >
        {t("copy")}
      </button>
      <QrShareButton value={text} centerMark={roomQrMark} />
    </>
  );
}

function stamp(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) {
    return "";
  }
  return d.toLocaleTimeString();
}

const BURN_SECONDS = 3;

function burnChoice(on: boolean): { burn: boolean; ttl: number } {
  if (on) {
    return { burn: true, ttl: BURN_SECONDS };
  }
  return { burn: false, ttl: 0 };
}

function fillCount(template: string, n: number): string {
  return template.replaceAll("{n}", String(n));
}

const DISSOLVE_MS = 480;

type PendingOut = {
  baseline: string[];
  msg: ChatMessage;
};

function pendingLanded(item: PendingOut, list: readonly ChatMessage[]): boolean {
  const baseline = new Set(item.baseline);
  return list.some((msg) => {
    if (baseline.has(msg.id) || msg.direction !== "out") {
      return false;
    }
    if (Boolean(msg.burn) !== Boolean(item.msg.burn)) {
      return false;
    }
    if (item.msg.type === "text") {
      return msg.type === "text" && msg.body === item.msg.body;
    }
    if (item.msg.type === "voice") {
      return (
        msg.type === "voice" &&
        msg.mime === item.msg.mime &&
        msg.duration === item.msg.duration &&
        msg.audio === item.msg.audio
      );
    }
    return false;
  });
}

export default function ChatPage({
  address,
  peer,
  caps = [],
  messages,
  newMarkerId = "",
  transfers = [],
  roomError,
  onConnect,
  onSend,
  onSendVoice,
  startCapture,
  canPlayMime,
  decodeVoice,
  onSendPath,
  onSendBrowserFile,
  onDiscard,
  onResend,
  onSave,
  onRetry,
  initialPeerDraft,
  initialComposer,
  initialBurn,
  onRoomDraft,
  onSendSignal,
  incomingSignal,
  liveMedia,
  peerConnection,
  shellCall,
  shellView,
  shellScreenOpen = false,
  onShellScreenPopout,
  onBindCall,
  onRecordCall,
  nickname = "",
  notifyNote = "",
  remarks = noRemarks,
  onRemark,
  onSSH,
  relay = "",
  onRelay,
  roomName = "",
  onRoomName,
}: Props) {
  const { t } = useI18n();
  const [historyOpen, setHistoryOpen] = useState(false);
  const [historyTab, setHistoryTab] = useState<HistoryTab>("all");
  const ownLabel = displayNickname(nickname) || t("chatYou");
  const connected = peer.trim().length > 0;
  const detailsPin = useRef<"open" | "closed" | null>(null);
  const focusPeerAfterOpen = useRef(false);
  const [detailsOpen, setDetailsOpen] = useState(() => Boolean(roomError) || !address.trim());
  useEffect(() => {
    if (roomError) {
      setDetailsOpen(true);
      return;
    }
    if (detailsPin.current === "open") {
      setDetailsOpen(true);
      return;
    }
    if (detailsPin.current === "closed") {
      setDetailsOpen(false);
      return;
    }
    setDetailsOpen(!address.trim());
  }, [address, roomError]);
  const prevPeerConnected = useRef(peer.trim().length > 0);
  useEffect(() => {
    const nowConnected = peer.trim().length > 0;
    const becameConnected = !prevPeerConnected.current && nowConnected;
    prevPeerConnected.current = nowConnected;
    if (!becameConnected || roomError) {
      return;
    }
    detailsPin.current = "closed";
    setDetailsOpen(false);
  }, [peer, roomError]);
  const peerRef = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (!detailsOpen || !focusPeerAfterOpen.current) {
      return;
    }
    focusPeerAfterOpen.current = false;
    peerRef.current?.focus();
  }, [detailsOpen]);
  const fileRef = useRef<HTMLInputElement>(null);
  const burnRef = useRef(false);
  const [draftPeer, setDraftPeer] = useState(initialPeerDraft ?? "");
  const remarkAddr = remarkAddress(peer, draftPeer);
  const [draft, setDraft] = useState(initialComposer ?? "");
  const [inline, setInline] = useState("");
  const onPeerPaste = useClipboardFieldPaste(
    draftPeer,
    (value) => {
      setInline("");
      setDraftPeer(value);
    },
    extractShareableAddress,
    (reason) => setInline(t(peerPasteKey(reason))),
  );
  const [notice, setNotice] = useState("");
  const [burnOn, setBurnOn] = useState(initialBurn ?? false);
  const draftSink = useRef(onRoomDraft);
  draftSink.current = onRoomDraft;
  useEffect(() => {
    draftSink.current?.({ peer: draftPeer, composer: draft, burn: burnOn });
  }, [draftPeer, draft, burnOn]);
  const [viewer, setViewer] = useState<{ id: string; left: number | null } | null>(null);
  const [recording, setRecording] = useState(false);
  const [recordLevel, setRecordLevel] = useState(0);
  const [recordElapsed, setRecordElapsed] = useState(0);
  const [recordTick, setRecordTick] = useState(0);
  const [playedVoices, setPlayedVoices] = useState<Set<string>>(() => new Set(readPlayedVoices()));
  const markVoicePlayed = (id: string) => {
    setPlayedVoices((prev) => {
      if (prev.has(id)) {
        return prev;
      }
      const next = new Set(prev);
      next.add(id);
      return next;
    });
    rememberPlayedVoice(id);
  };
  const [multiSelectActive, setMultiSelectActive] = useState(false);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [copyMenu, setCopyMenu] = useState<{ x: number; y: number; text: string } | null>(null);
  const copyMenuRef = useRef<HTMLDivElement>(null);
  const confirmDialogRef = useRef<HTMLDivElement>(null);
  const [sending, setSending] = useState(false);
  const [pending, setPending] = useState<PendingOut[]>([]);
  const [dissolving, setDissolving] = useState<Set<string>>(() => new Set());
  const sendingRef = useRef(false);
  const pastedFiles = useRef(new Map<string, number>());
  const dissolvingRef = useRef(new Set<string>());
  const burnTimer = useRef<number | null>(null);
  const captureRef = useRef<VoiceCapture | null>(null);
  const holdRef = useRef<number | null>(null);
  const pendingRef = useRef(false);
  const stopEarlyRef = useRef(false);
  const recordSource = useRef<"button" | "enter" | null>(null);

  useEffect(() => {
    if (!recording) {
      setRecordLevel(0);
      setRecordElapsed(0);
      setRecordTick(0);
      return;
    }
    const started = Date.now();
    const id = window.setInterval(() => {
      setRecordElapsed(Math.floor((Date.now() - started) / 1000));
      setRecordTick((n) => n + 1);
      setRecordLevel(captureRef.current?.getLevel?.() ?? 0);
    }, 80);
    return () => window.clearInterval(id);
  }, [recording]);
  const liveMediaRef = useRef(liveMedia);
  const peerCtorRef = useRef(peerConnection);
  const sendSignalRef = useRef(onSendSignal);
  const recordCallRef = useRef(onRecordCall);
  recordCallRef.current = onRecordCall;
  const signalSeq = useRef(0);
  const logRef = useRef<HTMLDivElement>(null);
  const stickBottomRef = useRef(true);
  const forceScrollRef = useRef(true);
  const dragRectEl = useRef<HTMLDivElement>(null);
  const bubbleEls = useRef(new Map<string, HTMLElement>());
  const justDragged = useRef(false);
  const dragRef = useRef<{
    pointerId: number;
    startX: number;
    startY: number;
    active: boolean;
    originX: number;
    originY: number;
  } | null>(null);
  liveMediaRef.current = liveMedia;
  peerCtorRef.current = peerConnection;
  sendSignalRef.current = onSendSignal;
  const callRef = useRef<LiveCall | null>(null);
  const [callView, setCallView] = useState<CallView>({
    phase: "idle",
    mode: null,
    role: null,
    error: "",
    localStream: null,
    remoteStream: null,
    linked: false,
    muted: false,
  });
  const [screenPopout, setScreenPopout] = useState(false);
  const deskFrame = useScreenDesk().frame;
  const screenSource = shellView ?? callView;
  const remoteScreen = screenSource.mode === "screen" && (deskFrame != null || hasVideoTrack(screenSource.remoteStream));
  const popoutOpen = shellCall ? shellScreenOpen : screenPopout;
  const showScreenPopout = remoteScreen && !popoutOpen;
  if (!shellCall && !callRef.current) {
    callRef.current = createLiveCall({
      send: (meta) => {
        const send = sendSignalRef.current;
        if (!send) {
          throw new Error("no peer");
        }
        return send(JSON.stringify(meta));
      },
      devices: () => liveMediaRef.current,
      PeerConnection: () => peerCtorRef.current ?? RTCPeerConnection,
      onChange: setCallView,
      onRecord: (record) => {
        void recordCallRef.current?.(record).catch(() => undefined);
      },
    });
  }
  burnRef.current = burnOn;

  useEffect(() => {
    // The popout opens only from the expand icon; close it when the share ends.
    if (!shellCall && !remoteScreen) {
      setScreenPopout(false);
    }
  }, [shellCall, remoteScreen]);

  function fillN(template: string, n: number): string {
    return template.replaceAll("{n}", String(n));
  }

  function exitMultiSelect(): void {
    setMultiSelectActive(false);
    setSelectedIds(new Set());
    setConfirmOpen(false);
  }

  function applySelection(next: Set<string>): void {
    if (next.size === 0) {
      exitMultiSelect();
      return;
    }
    setMultiSelectActive(true);
    setSelectedIds(next);
  }

  const DRAG_THRESHOLD = 4;

  function isInteractiveTarget(target: EventTarget | null): boolean {
    if (!(target instanceof Element)) {
      return false;
    }
    return Boolean(target.closest("a, button, input, textarea, select, [role='button']"));
  }

  function rectsIntersect(
    a: { left: number; top: number; width: number; height: number },
    b: { left: number; top: number; width: number; height: number },
  ): boolean {
    const ar = { left: a.left, top: a.top, right: a.left + a.width, bottom: a.top + a.height };
    const br = { left: b.left, top: b.top, right: b.left + b.width, bottom: b.top + b.height };
    return !(ar.right < br.left || ar.left > br.right || ar.bottom < br.top || ar.top > br.bottom);
  }

  function paintDragRect(left: number, top: number, width: number, height: number): void {
    const el = dragRectEl.current;
    if (!el) {
      return;
    }
    el.hidden = false;
    el.style.left = `${left}px`;
    el.style.top = `${top}px`;
    el.style.width = `${width}px`;
    el.style.height = `${height}px`;
  }

  function clearDragRect(): void {
    const el = dragRectEl.current;
    if (!el) {
      return;
    }
    el.hidden = true;
  }

  function onLogPointerDown(ev: PointerEvent<HTMLDivElement>): void {
    if (ev.button !== 0 || isInteractiveTarget(ev.target)) {
      return;
    }
    const log = logRef.current;
    if (!log) {
      return;
    }
    const box = log.getBoundingClientRect();
    justDragged.current = false;
    dragRef.current = {
      pointerId: ev.pointerId,
      startX: ev.clientX,
      startY: ev.clientY,
      active: false,
      originX: box.left,
      originY: box.top,
    };
    // A drag that starts on a bubble must not paint a text selection across rows.
    ev.preventDefault();
    log.setPointerCapture?.(ev.pointerId);
  }

  function onLogPointerMove(ev: PointerEvent<HTMLDivElement>): void {
    const drag = dragRef.current;
    if (!drag || drag.pointerId !== ev.pointerId) {
      return;
    }
    const dx = ev.clientX - drag.startX;
    const dy = ev.clientY - drag.startY;
    if (!drag.active && Math.hypot(dx, dy) < DRAG_THRESHOLD) {
      return;
    }
    drag.active = true;
    const log = logRef.current;
    log?.classList.add("dragging");
    window.getSelection()?.removeAllRanges();
    const left = Math.min(drag.startX, ev.clientX) - drag.originX + (log?.scrollLeft ?? 0);
    const top = Math.min(drag.startY, ev.clientY) - drag.originY + (log?.scrollTop ?? 0);
    paintDragRect(left, top, Math.abs(dx), Math.abs(dy));
  }

  function onLogPointerUp(ev: PointerEvent<HTMLDivElement>): void {
    const drag = dragRef.current;
    dragRef.current = null;
    logRef.current?.classList.remove("dragging");
    clearDragRect();
    if (!drag || drag.pointerId !== ev.pointerId) {
      return;
    }
    if (!drag.active) {
      return;
    }
    // The click that follows pointerup still sees the previous selection.
    // Ignore it, or the first box is merged back in.
    justDragged.current = true;
    const left = Math.min(drag.startX, ev.clientX) - drag.originX;
    const top = Math.min(drag.startY, ev.clientY) - drag.originY;
    const width = Math.abs(ev.clientX - drag.startX);
    const height = Math.abs(ev.clientY - drag.startY);
    const local = { left, top, width, height };
    const hit = new Set<string>();
    const visible = [
      ...messages,
      ...pending.filter((item) => !pendingLanded(item, messages)).map((item) => item.msg),
    ];
    for (const msg of visible) {
      if (msg.direction === "system") {
        continue;
      }
      const row = bubbleEls.current.get(msg.id);
      const bubble = row?.querySelector(".chat-bubble");
      if (!(bubble instanceof HTMLElement)) {
        continue;
      }
      const br = bubble.getBoundingClientRect();
      const rel = {
        left: br.left - drag.originX,
        top: br.top - drag.originY,
        width: br.width,
        height: br.height,
      };
      if (rectsIntersect(local, rel)) {
        hit.add(msg.id);
      }
    }
    applySelection(hit);
  }

  async function confirmDelete(): Promise<void> {
    const selectedSnapshot = new Set(selectedIds);
    const ids = purgeDiscardIds(messages, selectedSnapshot);
    setConfirmOpen(false);
    const remaining = new Set(selectedSnapshot);
    let failed = false;
    for (const id of ids) {
      try {
        await onDiscard?.(id);
        remaining.delete(id);
      } catch {
        failed = true;
        break;
      }
    }
    if (failed) {
      setInline(t("chatSelectDeleteError"));
      applySelection(remaining);
      return;
    }
    exitMultiSelect();
  }

  async function reportStatus(status: string): Promise<void> {
    if (status === "replaced") {
      setNotice(t("chatReplacedQueue"));
    }
  }

  async function sendPath(path: string): Promise<void> {
    if (!onSendPath || !path) {
      return;
    }
    const choice = burnChoice(burnRef.current);
    const status = await onSendPath(path, choice.burn, choice.ttl);
    await reportStatus(status);
  }

  async function sendBrowserFile(file: File): Promise<void> {
    if (!onSendBrowserFile) {
      return;
    }
    const choice = burnChoice(burnRef.current);
    const status = await onSendBrowserFile(file, choice.burn, choice.ttl);
    await reportStatus(status);
  }

  useEffect(() => {
    if (hasWailsBindings()) {
      OnFileDrop((_x, _y, paths) => {
        paths.forEach((path) => {
          void sendPath(path).catch((err) => {
            const message = err instanceof Error ? err.message : String(err);
            setInline(localizeChatError(message, t) || message);
          });
        });
      }, true);
      return () => OnFileDropOff();
    }
    const over = (event: globalThis.DragEvent) => {
      if (event.dataTransfer?.types?.includes("Files")) {
        event.preventDefault();
      }
    };
    const drop = (event: globalThis.DragEvent) => {
      const files = event.dataTransfer?.files;
      if (!files || files.length === 0) {
        return;
      }
      event.preventDefault();
      Array.from(files).forEach((file) => {
        void sendBrowserFile(file).catch((err) => {
          const message = err instanceof Error ? err.message : String(err);
          setInline(localizeChatError(message, t) || message);
        });
      });
    };
    window.addEventListener("dragover", over);
    window.addEventListener("drop", drop);
    return () => {
      window.removeEventListener("dragover", over);
      window.removeEventListener("drop", drop);
    };
  }, [onSendBrowserFile, onSendPath, t]);

  useEffect(() => {
    if (!viewer) {
      return;
    }
    if (!messages.some((msg) => msg.id === viewer.id)) {
      setViewer(null);
    }
  }, [messages, viewer]);

  useEffect(() => {
    setPending((prev) => {
      const next = prev.filter((item) => !pendingLanded(item, messages));
      return next.length === prev.length ? prev : next;
    });
  }, [messages]);

  function scrollLogToBottom(): void {
    const log = logRef.current;
    if (!log) {
      return;
    }
    log.scrollTop = log.scrollHeight;
  }

  // Room address change (and remount, where forceScroll starts true): land on latest.
  const prevAddressRef = useRef(address);
  useLayoutEffect(() => {
    if (prevAddressRef.current !== address) {
      prevAddressRef.current = address;
      stickBottomRef.current = true;
      forceScrollRef.current = true;
    }
  }, [address]);

  useEffect(() => {
    const log = logRef.current;
    if (!log) {
      return;
    }
    const onScroll = () => {
      stickBottomRef.current = isNearBottom(log);
      if (!stickBottomRef.current) {
        forceScrollRef.current = false;
      }
    };
    log.addEventListener("scroll", onScroll, { passive: true });
    const onSelectStart = (event: Event) => {
      if (dragRef.current) {
        event.preventDefault();
      }
    };
    log.addEventListener("selectstart", onSelectStart);
    const ro =
      typeof ResizeObserver !== "undefined"
        ? new ResizeObserver(() => {
            if (stickBottomRef.current) {
              scrollLogToBottom();
            }
          })
        : null;
    ro?.observe(log);
    for (const child of Array.from(log.children)) {
      ro?.observe(child);
    }
    return () => {
      log.removeEventListener("scroll", onScroll);
      log.removeEventListener("selectstart", onSelectStart);
      ro?.disconnect();
    };
  }, []);

  const countdownID = viewer && viewer.left != null ? viewer.id : "";
  useEffect(() => {
    if (!countdownID || !viewer || viewer.left == null) {
      return;
    }
    const messageID = countdownID;
    let left = viewer.left;
    const timer = window.setInterval(() => {
      left -= 1;
      if (left <= 0) {
        window.clearInterval(timer);
        if (burnTimer.current === timer) {
          burnTimer.current = null;
        }
        void finishBurn(messageID);
        return;
      }
      setViewer({ id: messageID, left });
    }, 1000);
    burnTimer.current = timer;
    return () => {
      window.clearInterval(timer);
      if (burnTimer.current === timer) {
        burnTimer.current = null;
      }
    };
    // Restart only when a different burned item is opened.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [countdownID, onDiscard]);

  const [outLeft, setOutLeft] = useState<Record<string, number>>({});
  const outBurnStarted = useRef(new Set<string>());
  const outBurnTimers = useRef<number[]>([]);
  useEffect(() => {
    const timers = outBurnTimers.current;
    return () => {
      for (const handle of timers) {
        window.clearTimeout(handle);
      }
      timers.length = 0;
    };
  }, []);
  useEffect(() => {
    for (const msg of messages) {
      if (!msg.burn || msg.direction !== "out" || outBurnStarted.current.has(msg.id) || dissolvingRef.current.has(msg.id)) {
        continue;
      }
      outBurnStarted.current.add(msg.id);
      const total = BURN_SECONDS;
      setOutLeft((prev) => ({ ...prev, [msg.id]: total }));
      for (let step = 1; step <= total; step += 1) {
        const handle = window.setTimeout(() => {
          if (dissolvingRef.current.has(msg.id) && step !== total) {
            return;
          }
          if (step === total) {
            setOutLeft((prev) => {
              if (!(msg.id in prev)) {
                return prev;
              }
              const next = { ...prev };
              delete next[msg.id];
              return next;
            });
            void finishBurn(msg.id);
            return;
          }
          setOutLeft((prev) => (msg.id in prev ? { ...prev, [msg.id]: total - step } : prev));
        }, step * 1000);
        outBurnTimers.current.push(handle);
      }
    }
    // Each outgoing burn keeps its own clock. A later render must not restart it.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [messages]);

  useEffect(() => {
    if (!viewer) {
      return;
    }
    const onKey = (event: globalThis.KeyboardEvent) => {
      if (event.key !== "Escape") {
        return;
      }
      if (confirmOpen || multiSelectActive) {
        return;
      }
      void finishBurn(viewer.id);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [viewer, onDiscard, confirmOpen, multiSelectActive]);

  useEffect(() => {
    if (import.meta.env.MODE !== "test") {
      return;
    }
    function onSeed(ev: Event): void {
      const detail = (ev as CustomEvent<{ ids: string[] }>).detail;
      const ids = detail?.ids ?? [];
      if (ids.length === 0) {
        setMultiSelectActive(false);
        setSelectedIds(new Set());
        setConfirmOpen(false);
        return;
      }
      setMultiSelectActive(true);
      setSelectedIds(new Set(ids));
    }
    window.addEventListener("tailcat-test-select", onSeed);
    return () => window.removeEventListener("tailcat-test-select", onSeed);
  }, []);

  useEffect(() => {
    if (!multiSelectActive) {
      return;
    }
    function onKey(ev: globalThis.KeyboardEvent): void {
      if (ev.key !== "Escape") {
        return;
      }
      if (confirmOpen) {
        setConfirmOpen(false);
        return;
      }
      setMultiSelectActive(false);
      setSelectedIds(new Set());
      setConfirmOpen(false);
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [multiSelectActive, confirmOpen]);

  useEffect(() => {
    if (!confirmOpen) {
      return;
    }
    const prev = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    confirmDialogRef.current?.focus();
    return () => {
      if (prev && document.contains(prev)) {
        prev.focus();
      }
    };
  }, [confirmOpen]);

  function expandDetails(): void {
    detailsPin.current = "open";
    setDetailsOpen(true);
  }

  function collapseDetails(): void {
    detailsPin.current = "closed";
    setDetailsOpen(false);
  }

  function focusPeer(): void {
    if (detailsOpen) {
      peerRef.current?.focus();
      return;
    }
    focusPeerAfterOpen.current = true;
    expandDetails();
  }

  async function connect(): Promise<void> {
    const addr = draftPeer.trim();
    if (!addr.startsWith("tc")) {
      setInline(t("chatAddrError"));
      focusPeer();
      return;
    }
    setInline("");
    try {
      await onConnect(addr);
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      setInline(localizeChatError(message, t) || message);
      focusPeer();
    }
  }

  async function send(): Promise<void> {
    if (sendingRef.current) {
      return;
    }
    const body = draft;
    if (!body.trim()) {
      return;
    }
    if (!peer) {
      focusPeer();
      return;
    }
    sendingRef.current = true;
    setSending(true);
    const choice = burnChoice(burnOn);
    const item: PendingOut = {
      baseline: messages.map((msg) => msg.id),
      msg: {
        id: `local-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`,
        direction: "out",
        type: "text",
        body,
        at: new Date().toISOString(),
        burn: choice.burn,
        ttlSec: choice.ttl,
      },
    };
    forceScrollRef.current = true;
    stickBottomRef.current = true;
    setPending((prev) => [...prev, item]);
    setDraft("");
    try {
      await onSend(body, choice.burn, choice.ttl);
    } catch {
      setPending((prev) => prev.filter((entry) => entry.msg.id !== item.msg.id));
      setDraft((current) => (current.trim() ? current : body));
    } finally {
      sendingRef.current = false;
      setSending(false);
    }
  }

  useEffect(() => {
    return () => {
      if (holdRef.current != null) {
        window.clearTimeout(holdRef.current);
      }
      void captureRef.current?.stop();
      captureRef.current = null;
    };
  }, []);

  useEffect(() => {
    if (shellCall || !incomingSignal || incomingSignal.seq === signalSeq.current) {
      return;
    }
    signalSeq.current = incomingSignal.seq;
    void callRef.current?.receive(incomingSignal.data);
  }, [incomingSignal, shellCall]);

  useEffect(() => {
    if (shellCall) {
      return;
    }
    const call = callRef.current;
    return () => {
      void call?.hangup();
    };
  }, [shellCall]);

  const activeCall = shellCall ?? callRef.current;
  const view = shellView ?? callView;
  const [callNeedsPeer, setCallNeedsPeer] = useState(false);
  useEffect(() => {
    if (peer) {
      setCallNeedsPeer(false);
    }
  }, [peer]);

  async function placeCall(mode: CallMode): Promise<void> {
    // Never open the room details from a call button; say why in the call panel instead.
    if (!peer) {
      setCallNeedsPeer(true);
      return;
    }
    setCallNeedsPeer(false);
    await onBindCall?.();
    if (activeCall?.snapshot().phase === "ringing") {
      await activeCall.decline();
    }
    await activeCall?.start(mode);
  }

  async function beginRecording(source: "button" | "enter"): Promise<void> {
    if (pendingRef.current || captureRef.current) {
      return;
    }
    if (!peer) {
      focusPeer();
      return;
    }
    pendingRef.current = true;
    stopEarlyRef.current = false;
    recordSource.current = source;
    try {
      const capture = await (startCapture ?? startVoiceCapture)();
      if (stopEarlyRef.current) {
        await capture.stop();
        recordSource.current = null;
        return;
      }
      captureRef.current = capture;
      setRecording(true);
    } catch (err) {
      recordSource.current = null;
      const message = err instanceof Error ? err.message : String(err);
      setInline(localizeChatError(message, t) || message);
    } finally {
      pendingRef.current = false;
    }
  }

  async function finishRecording(): Promise<void> {
    const capture = captureRef.current;
    captureRef.current = null;
    recordSource.current = null;
    setRecording(false);
    if (!capture) {
      return;
    }
    let item: PendingOut | null = null;
    try {
      const take = await capture.stop();
      if (take.audio.length === 0) {
        return;
      }
      const choice = burnChoice(burnRef.current);
      const encoded = audioBytesToBase64(take.audio);
      item = {
        baseline: messages.map((msg) => msg.id),
        msg: {
          id: `local-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`,
          direction: "out",
          type: "voice",
          mime: take.mime,
          duration: take.durationSec,
          audio: encoded,
          at: new Date().toISOString(),
          burn: choice.burn,
          ttlSec: choice.ttl,
        },
      };
      forceScrollRef.current = true;
      stickBottomRef.current = true;
      setPending((prev) => [...prev, item!]);
      try {
        await onSendVoice?.(take.mime, take.durationSec, take.audio, choice.burn, choice.ttl);
      } catch (err) {
        setPending((prev) => prev.filter((entry) => entry.msg.id !== item!.msg.id));
        const message = err instanceof Error ? err.message : String(err);
        setInline(localizeChatError(message, t) || message);
      }
    } catch (err) {
      if (item) {
        setPending((prev) => prev.filter((entry) => entry.msg.id !== item!.msg.id));
      }
      const message = err instanceof Error ? err.message : String(err);
      setInline(localizeChatError(message, t) || message);
    }
  }

  function requestStop(): void {
    if (pendingRef.current && !captureRef.current) {
      stopEarlyRef.current = true;
      return;
    }
    void finishRecording();
  }

  function onComposerKey(e: KeyboardEvent<HTMLTextAreaElement>): void {
    if (e.key !== "Enter" || e.shiftKey) {
      return;
    }
    e.preventDefault();
    if (e.repeat || sendingRef.current) {
      return;
    }
    if (draft.trim()) {
      void send();
      return;
    }
    if (holdRef.current != null) {
      return;
    }
    holdRef.current = window.setTimeout(() => {
      holdRef.current = null;
      void beginRecording("enter");
    }, 100);
  }

  function onComposerKeyUp(e: KeyboardEvent<HTMLTextAreaElement>): void {
    if (e.key !== "Enter" || e.shiftKey) {
      return;
    }
    if (holdRef.current != null) {
      window.clearTimeout(holdRef.current);
      holdRef.current = null;
      return;
    }
    if (recordSource.current === "enter") {
      requestStop();
    }
  }

  function onMicDown(e: PointerEvent<HTMLButtonElement> | ReactMouseEvent<HTMLButtonElement>): void {
    if (e.button !== 0) {
      return;
    }
    e.preventDefault();
    if ("pointerId" in e) {
      try {
        e.currentTarget.setPointerCapture(e.pointerId);
      } catch {
        // Pointer capture is unavailable in some test environments.
      }
    }
    void beginRecording("button");
  }

  function onComposerPaste(event: ClipboardEvent<HTMLTextAreaElement>): void {
    const files = clipboardFiles(event.clipboardData);
    const paths = files.length === 0 ? clipboardPaths(event.clipboardData) : [];
    if (files.length === 0 && paths.length === 0) {
      return;
    }
    event.preventDefault();
    const now = Date.now();
    const freshFiles = files.filter((file) => takeRepeatedPaste(pastedFiles.current, filePasteKey(file), now));
    const freshPaths = paths.filter((path) => takeRepeatedPaste(pastedFiles.current, pathPasteKey(path), now));
    if (freshFiles.length === 0 && freshPaths.length === 0) {
      return;
    }
    void (async () => {
      try {
        for (const file of freshFiles) {
          await sendBrowserFile(file);
        }
        for (const path of freshPaths) {
          await sendPath(path);
        }
      } catch (err) {
        const message = err instanceof Error ? err.message : String(err);
        setInline(localizeChatError(message, t) || message);
      }
    })();
  }

  async function attach(): Promise<void> {
    setNotice("");
    if (hasWailsBindings()) {
      try {
        const paths = await selectFiles(t("chatAttach"));
        for (const path of paths) {
          await sendPath(path);
        }
      } catch (err) {
        const message = err instanceof Error ? err.message : String(err);
        setInline(localizeChatError(message, t) || message);
      }
      return;
    }
    fileRef.current?.click();
  }

  async function onPicked(event: ChangeEvent<HTMLInputElement>): Promise<void> {
    const input = event.target;
    const files = input.files ? Array.from(input.files) : [];
    input.value = "";
    try {
      for (const file of files) {
        await sendBrowserFile(file);
      }
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      setInline(localizeChatError(message, t) || message);
    }
  }

  function openBurn(msg: ChatMessage): void {
    if (dissolvingRef.current.has(msg.id)) {
      return;
    }
    setViewer({ id: msg.id, left: BURN_SECONDS });
  }

  async function finishBurn(id: string): Promise<void> {
    if (dissolvingRef.current.has(id)) {
      return;
    }
    if (burnTimer.current != null) {
      window.clearInterval(burnTimer.current);
      burnTimer.current = null;
    }
    dissolvingRef.current.add(id);
    setDissolving(new Set(dissolvingRef.current));
    await new Promise<void>((resolve) => {
      window.setTimeout(resolve, DISSOLVE_MS);
    });
    setViewer((current) => (current?.id === id ? null : current));
    try {
      await onDiscard?.(id);
    } finally {
      dissolvingRef.current.delete(id);
      setDissolving(new Set(dissolvingRef.current));
    }
  }

  useEffect(() => {
    if (!copyMenu) {
      return;
    }
    const close = (event: Event) => {
      if (event.target instanceof Node && copyMenuRef.current?.contains(event.target)) {
        return;
      }
      setCopyMenu(null);
    };
    const onKey = (event: globalThis.KeyboardEvent) => {
      if (event.key === "Escape") {
        setCopyMenu(null);
      }
    };
    window.addEventListener("pointerdown", close);
    window.addEventListener("keydown", onKey);
    window.addEventListener("scroll", close, true);
    return () => {
      window.removeEventListener("pointerdown", close);
      window.removeEventListener("keydown", onKey);
      window.removeEventListener("scroll", close, true);
    };
  }, [copyMenu]);

  function openCopyMenu(event: ReactMouseEvent<HTMLElement>, text: string): void {
    const picked = selectionInside(event.currentTarget);
    const value = (picked || text).trim();
    if (!value) {
      return;
    }
    event.preventDefault();
    const width = 128;
    const height = 44;
    setCopyMenu({
      x: Math.max(8, Math.min(event.clientX, window.innerWidth - width)),
      y: Math.max(8, Math.min(event.clientY, window.innerHeight - height)),
      text: value,
    });
  }

  function toggleSelected(id: string): void {
    const next = new Set(selectedIds);
    if (next.has(id)) {
      next.delete(id);
    } else {
      next.add(id);
    }
    applySelection(next);
  }

  const openMessage = viewer ? messages.find((msg) => msg.id === viewer.id) : undefined;
  const pendingVisible = pending.filter((item) => !pendingLanded(item, messages));
  const pendingIds = new Set(pendingVisible.map((item) => item.msg.id));
  const transcript = [...messages, ...pendingVisible.map((item) => item.msg)];
  const query = "";
  function searchableText(msg: ChatMessage): string {
    if (msg.direction === "system") {
      return systemText(msg.code, msg.body ?? "", t);
    }
    if (msg.type === "call") {
      return `${callModeLabel(callRecordMode(msg), t)}\n${callRecordText(msg, t)}`;
    }
    const sealed = Boolean(msg.burn && msg.direction === "in" && openMessage?.id !== msg.id);
    if (sealed) {
      return "";
    }
    return [msg.body, msg.name].filter((part) => Boolean(part && part.trim())).join("\n");
  }
  function copyTextFor(msg: ChatMessage): string {
    if (msg.direction === "system") {
      return systemText(msg.code, msg.body ?? "", t);
    }
    const sealed = Boolean(msg.burn && msg.direction === "in" && openMessage?.id !== msg.id);
    if (sealed || msg.type === "voice") {
      return "";
    }
    if (msg.type === "call") {
      return [callModeLabel(callRecordMode(msg), t), callRecordText(msg, t)].filter(Boolean).join(" ");
    }
    if (msg.type === "file") {
      return msg.name ?? "";
    }
    return msg.body ?? "";
  }
  const historyItems = transcript
    .filter((msg) => {
      const kind = historyKind(msg, openMessage?.id);
      if (!kind) {
        return false;
      }
      return historyTab === "all" || historyTab === "date" || kind === historyTab;
    })
    .sort((a, b) => Date.parse(b.at) - Date.parse(a.at));
  const lastShownId = transcript.length > 0 ? transcript[transcript.length - 1].id : "";

  useLayoutEffect(() => {
    if (!forceScrollRef.current && !stickBottomRef.current) {
      return;
    }
    scrollLogToBottom();
    stickBottomRef.current = true;
    forceScrollRef.current = false;
    // Flex/WebView often finalizes scrollHeight after the first paint.
    let inner = 0;
    const outer = window.requestAnimationFrame(() => {
      if (stickBottomRef.current) {
        scrollLogToBottom();
      }
      inner = window.requestAnimationFrame(() => {
        if (stickBottomRef.current) {
          scrollLogToBottom();
        }
      });
    });
    return () => {
      window.cancelAnimationFrame(outer);
      if (inner) {
        window.cancelAnimationFrame(inner);
      }
    };
  }, [address, lastShownId, transcript.length]);

  // Opening a room with more unread than fits: start at the divider, not the bottom.
  const dividerRef = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const log = logRef.current;
    const line = dividerRef.current;
    if (!newMarkerId || !log || !line) {
      return;
    }
    const top = Math.max(0, line.offsetTop - 8);
    if (top >= log.scrollHeight - log.clientHeight) {
      return;
    }
    stickBottomRef.current = false;
    forceScrollRef.current = false;
    log.scrollTop = top;
  }, [newMarkerId]);

  function sideActions(msg: ChatMessage): ReactNode {
    const inboundBurn = Boolean(msg.burn && msg.direction === "in");
    const sealed = inboundBurn && openMessage?.id !== msg.id;
    const actions: ReactNode[] = [];
    if (sealed) {
      const label = msg.type === "voice" ? t("chatPlay") : msg.type === "text" ? t("chatReveal") : t("chatPreview");
      actions.push(
        <button
          key="view"
          className="chat-outside-action chat-burn-eye"
          type="button"
          aria-label={label}
          title={label}
          onClick={() => openBurn(msg)}
        >
          <EyeIcon />
        </button>,
      );
    }
    if (msg.type === "file") {
      const label = inboundBurn ? t("chatSave") : t("chatDownload");
      actions.push(
        <button
          key="save"
          className="chat-outside-action"
          type="button"
          aria-label={label}
          title={inboundBurn ? t("chatSavingKeeps") : label}
          onClick={() => {
            void (async () => {
              await onSave?.(msg.id);
              if (inboundBurn) {
                await finishBurn(msg.id);
              }
            })();
          }}
        >
          <DownloadIcon />
        </button>,
      );
      if (inboundBurn) {
        actions.push(
          <p key="keep" className="chat-side-note">
            {t("chatSavingKeeps")}
          </p>,
        );
      }
    }
    if (actions.length === 0) {
      return null;
    }
    return <div className="chat-outside-actions">{actions}</div>;
  }

  function openHistory(): void {
    setHistoryTab("all");
    setHistoryOpen(true);
  }

  function historyRow(msg: ChatMessage) {
    const text = searchableText(msg).replace(/\s+/g, " ").trim();
    const who = msg.direction === "out" ? t("chatYou") : msg.direction === "in" ? t("chatPeerName") : "";
    const when = stamp(msg.at);
    return (
      <button
        key={msg.id}
        type="button"
        className="chat-history-hit"
        data-msgid={msg.id}
        onClick={() => {
          setHistoryOpen(false);
          window.requestAnimationFrame(() => {
            document.querySelector(`[data-msgid="${CSS.escape(msg.id)}"]`)?.scrollIntoView({ block: "center" });
          });
        }}
      >
        <small>{[who, when].filter(Boolean).join(" · ")}</small>
        <span>{text}</span>
      </button>
    );
  }

  return (
    <section className="page chat-page">
      <div className="chat-layout">
      <div className="chat-main">
      <div className={`glass chat-identity${detailsOpen ? "" : " is-compact"}`}>
        {detailsOpen ? null : (
          <div className="chat-identity-compact" onClick={() => expandDetails()}>
            <span className={`status-dot${roomError ? " bad" : ""}`} aria-hidden="true" />
            {roomError ? (
              <span className="status-pill bad">{t("chatRoomFailed")}</span>
            ) : (
              <span className="status-pill">{t("chatListening")}</span>
            )}
            {roomError ? (
              <button
                className="btn"
                type="button"
                onClick={(ev) => {
                  ev.stopPropagation();
                  onRetry();
                }}
              >
                {t("chatRetry")}
              </button>
            ) : null}
            <RoomTools address={address} compact />
            <span
              className={`chat-identity-peer${remarkFor(remarks, peer) || peer.trim() ? "" : " is-quiet"}`}
              title={peer || t("chatNotConnected")}
            >
              {remarkFor(remarks, peer) || (peer.trim() ? abbreviateAddress(peer) : t("chatNotConnected"))}
            </span>
            {peer.trim() && onSSH ? (
              <button
                className="btn"
                type="button"
                aria-label={t("sshOpenShellLabel")}
                onClick={(ev) => {
                  ev.stopPropagation();
                  onSSH(peer.trim());
                }}
              >
                {t("sshOpenShell")}
              </button>
            ) : null}
            <button
              className="chat-identity-toggle"
              type="button"
              aria-expanded={false}
              aria-label={t("chatIdentityExpand")}
              onClick={(ev) => {
                ev.stopPropagation();
                expandDetails();
              }}
            >
              <ChevronIcon />
            </button>
          </div>
        )}
        {detailsOpen ? (
        <div className="chat-room-bar">
          <span className={`status-dot${roomError ? " bad" : ""}`} aria-hidden="true" />
          <span className="chat-kicker label-with-help">
            <span>{t("chatRoomLabel")}</span>
            <HelpTip>{t("chatCopyHelper")}</HelpTip>
          </span>
          {roomError ? (
            <span className="status-pill bad">{t("chatRoomFailed")}</span>
          ) : (
            <span className="status-pill">{t("chatListening")}</span>
          )}
          <RoomTools address={address} />
          {roomError ? (
            <button className="btn" type="button" onClick={() => onRetry()}>
              {t("chatRetry")}
            </button>
          ) : null}
          {address.trim() && !roomError ? (
            <button
              className="chat-identity-toggle"
              type="button"
              aria-expanded={true}
              aria-label={t("chatIdentityCollapse")}
              onClick={() => collapseDetails()}
            >
              <ChevronIcon up />
            </button>
          ) : null}
        </div>
        ) : null}
        {detailsOpen ? (
        <>
        <div className="chat-peer-bar">
          <div className="label-with-help">
            <label htmlFor="chat-peer">
              <LockIcon />
              {t("chatPeerLabel")}
            </label>
            <HelpTip>{t("chatPeerHelper")}</HelpTip>
          </div>
          <input
            id="chat-peer"
            ref={peerRef}
            value={draftPeer}
            onChange={(e) => {
              setInline("");
              setDraftPeer(e.target.value);
            }}
            onPaste={onPeerPaste}
            placeholder={t("chatPeerPlaceholder")}
            aria-describedby={peer ? "chat-peer-help" : undefined}
            autoComplete="off"
          />
          <QrScanButton
            onAccept={(value) => {
              setDraftPeer(value);
              setInline("");
            }}
          />
          {peer ? <span className="status-dot" aria-hidden="true" /> : null}
          <button className="btn" type="button" disabled={!address} onClick={() => connect()}>
            {t("chatConnect")}
          </button>
          {peer.trim() && onSSH ? (
            <button className="btn btn-ghost" type="button" aria-label={t("sshOpenShellLabel")} onClick={() => onSSH(peer.trim())}>
              {t("sshOpenShell")}
            </button>
          ) : null}
        </div>
        {peer ? (
          <p id="chat-peer-help" className="chat-quiet chat-help">
            {t("chatPeerConnected")}
          </p>
        ) : null}
        <div className="chat-peer-bar chat-remark-bar">
          <div className="label-with-help">
            <label htmlFor="chat-remark">{t("chatRemark")}</label>
            <HelpTip>{t("chatRemarkHelp")}</HelpTip>
          </div>
          <input
            id="chat-remark"
            value={remarkAddr ? (remarks[remarkAddr] ?? "") : ""}
            disabled={!remarkAddr}
            autoComplete="off"
            spellCheck={false}
            onChange={(e) => {
              if (remarkAddr) {
                onRemark?.(remarkAddr, e.target.value, false);
              }
            }}
            onBlur={(e) => {
              if (remarkAddr) {
                onRemark?.(remarkAddr, e.currentTarget.value, true);
              }
            }}
          />
        </div>
        <div className="chat-peer-bar chat-remark-bar">
          <label htmlFor="chat-room-name">{t("chatRoomName")}</label>
          <input
            id="chat-room-name"
            value={roomName}
            disabled={!address.trim()}
            placeholder={t("chatRoomNamePlaceholder")}
            autoComplete="off"
            spellCheck={false}
            onChange={(e) => onRoomName?.(e.target.value)}
          />
        </div>
        <div className="chat-peer-bar chat-remark-bar">
          <div className="label-with-help">
            <label id="chat-relay-label">{t("remoteRelay")}</label>
            <HelpTip>{t("remoteRelayHelp")}</HelpTip>
          </div>
          <div className="chat-room-relay">
            <RelayCascade id="chat-relay" value={relay} onChange={(value) => onRelay?.(value)} />
          </div>
        </div>
        </>
        ) : null}
        {inline ? <p className="err" role="alert">{inline}</p> : null}
      </div>
      <div className="chat-stage">
      <div className="chat-transcript-column">
      {selectedIds.size >= 1 ? (
        <div
          className="chat-select-bar"
          role="toolbar"
          aria-label={fillN(t("chatSelectCount"), selectedIds.size)}
        >
          <span>{fillN(t("chatSelectCount"), selectedIds.size)}</span>
          <IconButton label={t("chatSelectDelete")} onClick={() => setConfirmOpen(true)}>
            <TrashIcon />
          </IconButton>
          <IconButton label={t("chatSelectClose")} onClick={() => exitMultiSelect()}>
            <CloseIcon />
          </IconButton>
        </div>
      ) : null}
      <div
        className="chat-log"
        ref={logRef}
        onPointerDown={onLogPointerDown}
        onPointerMove={onLogPointerMove}
        onPointerUp={onLogPointerUp}
        onPointerCancel={() => {
          dragRef.current = null;
          clearDragRect();
        }}
        style={{ position: "relative" }}
      >
        <div ref={dragRectEl} className="chat-drag-rect" hidden />
        {transcript.length === 0 ? <p className="lede">{t("chatEmptyLede")}</p> : null}
        {transcript.map((msg) => (
          <Fragment key={msg.id}>
          {msg.id === newMarkerId && msg.direction === "in" ? (
            <div ref={dividerRef} className="chat-new-divider" role="separator" aria-label={t("chatNewMessages")}>
              <span>{t("chatNewMessages")}</span>
            </div>
          ) : null}
          {msg.direction === "system" ? (
            <p
              key={msg.id}
              className="chat-system"
              onContextMenu={(event) => openCopyMenu(event, systemText(msg.code, msg.body ?? "", t))}
            >
              {systemText(msg.code, msg.body ?? "", t)}
            </p>
          ) : (
            <div
              key={msg.id}
              ref={(el) => {
                if (el) {
                  bubbleEls.current.set(msg.id, el);
                } else {
                  bubbleEls.current.delete(msg.id);
                }
              }}
              className={`chat-msg ${msg.direction}${multiSelectActive ? " selecting" : ""}${dissolving.has(msg.id) ? " dissolving" : ""}`}
            >
            {multiSelectActive ? (
              <button
                type="button"
                className="chat-select-check"
                role="checkbox"
                aria-checked={selectedIds.has(msg.id)}
                aria-label={t("chatSelectToggle")}
                onClick={() => toggleSelected(msg.id)}
              >
                {selectedIds.has(msg.id) ? <CheckIcon /> : null}
              </button>
            ) : null}
            {msg.direction === "in" ? <img className="chat-avatar" src={iconUrl} alt="" /> : null}
            <div className="chat-bubble-wrap">
            <div className="chat-bubble-main">
            <article
              data-msgid={msg.id}
              className={`glass chat-bubble ${msg.direction}${selectedIds.has(msg.id) ? " selected" : ""}${msg.burn && msg.direction === "in" && openMessage?.id !== msg.id ? " burn-sealed" : ""}${fileShot(msg, openMessage?.id === msg.id) ? " has-shot" : ""}`}
              onContextMenu={(event) => {
                const link = event.target instanceof Element ? event.target.closest(".chat-link") : null;
                openCopyMenu(event, link?.textContent || copyTextFor(msg));
              }}
              onClick={(ev) => {
                if (justDragged.current) {
                  justDragged.current = false;
                  ev.preventDefault();
                  return;
                }
                if (!multiSelectActive) {
                  return;
                }
                if (isInteractiveTarget(ev.target)) {
                  return;
                }
                ev.preventDefault();
                toggleSelected(msg.id);
              }}
            >
              <BubbleBody
                msg={msg}
                caps={caps}
                open={openMessage?.id === msg.id}
                query={query}
                sending={pendingIds.has(msg.id)}
                onClose={() => finishBurn(msg.id)}
                onVoicePlay={() => markVoicePlayed(msg.id)}
                canPlayMime={canPlayMime}
                decodeVoice={decodeVoice}
                onRedial={
                  !multiSelectActive && connected && view.phase === "idle" ? (mode) => void placeCall(mode) : undefined
                }
                onOpenFile={() => void onSave?.(msg.id)}
              />
              <header>
                <span className="chat-who">
                  {msg.direction === "out"
                    ? ownLabel
                    : remarkFor(remarks, labelPeerAddress(msg.peer, peer)) || t("chatPeerName")}
                </span>
                <time>{stamp(msg.at)}</time>
              </header>
              {msg.burn && msg.direction === "in" && openMessage?.id !== msg.id ? (
                <div className="chat-burn-mask" aria-hidden="true">
                  <FlameIcon filled />
                </div>
              ) : null}
            </article>
            {msg.direction === "out" && outLeft[msg.id] != null ? (
              <BurnCountdown left={outLeft[msg.id]} />
            ) : openMessage?.id === msg.id ? (
              <BurnCountdown left={viewer?.id === msg.id ? viewer.left : null} />
            ) : null}
            </div>
            {msg.type === "voice" && msg.direction === "in" && !playedVoices.has(msg.id) ? (
              <span className="chat-voice-unread" role="img" aria-label={t("chatVoiceUnplayed")} />
            ) : null}
            {sideActions(msg)}
            </div>
            </div>
          )}
          </Fragment>
        ))}
        {transfers
          .filter((tr) => tr.status !== "done")
          .map((tr) => {
            const ratio = tr.size > 0 ? Math.min(1, Math.max(0, tr.offset / tr.size)) : 0;
            const failed = tr.status === "error";
            const incoming = tr.dir === "in";
            // The sender already has the file, so the ring starts when bytes move.
            // The receiver is still waiting on meta, and needs the same spinner.
            const waiting = !failed && (ratio <= 0 || (incoming && tr.status === "meta"));
            const progressing = failed || tr.status !== "meta" || incoming;
            const reason = failed
              ? tr.error === "File failed verification."
                ? t("chatFileVerify")
                : t("chatUnreachable")
              : "";
            const fileBody = (
              <article className={`glass chat-bubble ${tr.dir === "in" ? "in" : "out"}${tr.preview ? " has-shot" : ""}`}>
                <div className="chat-file">
                  {tr.preview ? (
                    <span className="chat-file-shot">
                      <img alt={tr.name || ""} src={tr.preview} />
                    </span>
                  ) : (
                    <p className="chat-file-meta">{tr.name || t("chatAttach")}</p>
                  )}
                  {reason ? <p className="chat-file-error">{reason}</p> : null}
                </div>
              </article>
            );
            return (
              <div key={tr.id} className={`chat-msg ${tr.dir === "in" ? "in" : "out"}`}>
                {tr.dir === "in" ? <img className="chat-avatar" src={iconUrl} alt="" /> : null}
                <div className="chat-bubble-wrap">
                  {progressing ? (
                    <div
                      className={`chat-file-ring${waiting ? " is-waiting" : ""}${failed ? " is-error" : ""}`}
                      style={{ "--file-progress": `${Math.round(ratio * 100)}%` } as CSSProperties}
                    >
                      {fileBody}
                    </div>
                  ) : (
                    fileBody
                  )}
                  {failed ? (
                    <div className="chat-outside-actions">
                      <button
                        className="chat-outside-action"
                        type="button"
                        aria-label={t("chatResend")}
                        title={t("chatResend")}
                        onClick={() => onResend?.(tr.id)}
                      >
                        <RetryIcon />
                      </button>
                    </div>
                  ) : null}
                </div>
              </div>
            );
          })}
      </div>
      </div>
      </div>
      {notice ? <p className="chat-quiet">{notice}</p> : null}
      {notifyNote ? (
        <p className="chat-quiet" role="status">
          {notifyNote}
        </p>
      ) : null}
      {recording ? (
        <div className="glass voice-record-overlay" role="status" aria-live="polite">
          <div className="voice-record-wave" aria-hidden="true">
            {Array.from({ length: 9 }, (_, i) => {
              const phase = Math.abs(Math.sin((recordTick + i) * 0.65));
              const h = 6 + Math.max(recordLevel, 0.08) * 26 * (0.35 + 0.65 * phase);
              return <span key={i} className="voice-record-bar" style={{ height: `${h}px` }} />;
            })}
          </div>
          <span className="voice-record-timer">{formatRecordElapsed(recordElapsed)}</span>
          <span className="voice-record-hint">{t("chatRecordRelease")}</span>
        </div>
      ) : null}
      <div className="glass composer-bar">
        <label className="sr-only" htmlFor="chat-composer">{t("chatMessageLabel")}</label>
        <textarea
          id="chat-composer"
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={onComposerKey}
          onKeyUp={onComposerKeyUp}
          onPaste={onComposerPaste}
          onContextMenu={(event) => {
            const el = event.currentTarget;
            const selected = el.selectionStart !== el.selectionEnd ? el.value.slice(el.selectionStart, el.selectionEnd) : "";
            openCopyMenu(event, selected || el.value);
          }}
        />
        <div className="row composer-actions">
          <IconButton label={t("chatAttach")} onClick={() => void attach()}>
            <ClipIcon />
          </IconButton>
          <IconButton
            label={recording ? t("chatRecording") : t("chatRecord")}
            pressed={recording}
            onPointerDown={onMicDown}
            onMouseDown={onMicDown}
            onPointerUp={() => requestStop()}
            onMouseUp={() => requestStop()}
            onPointerCancel={() => requestStop()}
          >
            <MicIcon />
          </IconButton>
          <IconButton label={t("chatHistory")} onClick={() => openHistory()}>
            <HistoryIcon />
          </IconButton>
          <label className="burn-switch" htmlFor="chat-burn">
            <FlameIcon />
            <span title={t("chatBurnHint")}>{t("chatBurnLabel")}</span>
            <input
              id="chat-burn"
              className="switch"
              type="checkbox"
              role="switch"
              checked={burnOn}
              aria-checked={burnOn}
              onChange={(e) => setBurnOn(e.target.checked)}
            />
          </label>
          <button className="btn composer-send" type="button" disabled={sending} onClick={() => void send()}>
            {t("send")}
          </button>
        </div>
      </div>
      <input
        ref={fileRef}
        type="file"
        aria-label={t("chatAttachFile")}
        style={{ display: "none" }}
        onChange={(e) => void onPicked(e)}
      />
      </div>
      <CallPanel
        view={view}
        title={remarkFor(remarks, peer) || (peer ? abbreviateAddress(peer) : "")}
        error={
          callNeedsPeer && !peer
            ? t("chatCallNeedPeer")
            : view.error
              ? localizeChatError(view.error, t) || view.error
              : ""
        }
        remoteMuted={Boolean(shellCall) && (view.mode === "voice" || view.mode === "video" || popoutOpen)}
        showScreenPopout={showScreenPopout}
        onVoice={() => void placeCall("voice")}
        onVideo={() => void placeCall("video")}
        onScreen={() => void placeCall("screen")}
        onAccept={() => void activeCall?.accept()}
        onDecline={() => void activeCall?.decline()}
        onHangup={() => void activeCall?.hangup()}
        onMute={() => activeCall?.toggleMute()}
        onScreenPopout={() => {
          if (onShellScreenPopout) {
            onShellScreenPopout();
            return;
          }
          setScreenPopout(true);
        }}
      />
      {!shellCall && screenPopout && (view.remoteStream || deskFrame) ? (
        <ScreenSharePopout
          stream={view.remoteStream}
          onClose={() => setScreenPopout(false)}
        />
      ) : null}
      </div>
      {historyOpen ? (
        <div
          className="modal-backdrop"
          role="presentation"
          onClick={() => setHistoryOpen(false)}
        >
          <div
            className="glass modal chat-history"
            role="dialog"
            aria-modal="true"
            aria-label={t("chatHistory")}
            onClick={(event) => event.stopPropagation()}
            onKeyDown={(event) => {
              if (event.key === "Escape") {
                setHistoryOpen(false);
              }
            }}
          >
            <div className="chat-history-head">
              <h3>{t("chatHistory")}</h3>
              <button
                className="chat-history-btn"
                type="button"
                aria-label={t("chatSelectClose")}
                onClick={() => setHistoryOpen(false)}
              >
                <CloseIcon />
              </button>
            </div>
            <div className="chat-history-tabs" role="tablist">
              {historyTabs.map((tab) => (
                <button
                  key={tab}
                  type="button"
                  role="tab"
                  aria-selected={historyTab === tab}
                  className={historyTab === tab ? "on" : ""}
                  onClick={() => setHistoryTab(tab)}
                >
                  {t(historyTabLabel[tab])}
                </button>
              ))}
            </div>
            <div className="chat-history-list">
              {historyItems.length === 0 ? <p className="lede">{t("chatHistoryEmpty")}</p> : null}
              {historyTab === "date"
                ? groupHistory(historyItems).map((group) => (
                    <section key={group.day} className="chat-history-day">
                      <h4>{group.day}</h4>
                      {group.items.map((msg) => historyRow(msg))}
                    </section>
                  ))
                : historyItems.map((msg) => historyRow(msg))}
            </div>
          </div>
        </div>
      ) : null}
      {confirmOpen ? (
        <div className="modal-backdrop" role="presentation" onClick={() => setConfirmOpen(false)}>
          <div
            ref={confirmDialogRef}
            className="glass modal modal-compact"
            role="dialog"
            aria-modal="true"
            aria-labelledby="chat-select-delete-title"
            aria-describedby="chat-select-delete-body"
            tabIndex={-1}
            onClick={(e) => e.stopPropagation()}
          >
            <h3 id="chat-select-delete-title">{t("chatSelectDelete")}</h3>
            <p id="chat-select-delete-body">{fillN(t("chatSelectDeleteConfirm"), selectedIds.size)}</p>
            <div className="row">
              <button className="btn btn-ghost" type="button" onClick={() => setConfirmOpen(false)}>
                {t("cancel")}
              </button>
              <button className="btn btn-danger" type="button" onClick={() => void confirmDelete()}>
                {t("chatSelectDelete")}
              </button>
            </div>
          </div>
        </div>
      ) : null}
      {copyMenu
        ? createPortal(
            <div
              ref={copyMenuRef}
              className="glass chat-copy-menu"
              role="menu"
              style={{ left: copyMenu.x, top: copyMenu.y }}
            >
              <button
                type="button"
                role="menuitem"
                onClick={() => {
                  void writeClipboard(copyMenu.text);
                  setCopyMenu(null);
                }}
              >
                {t("copy")}
              </button>
            </div>,
            document.body,
          )
        : null}
    </section>
  );
}

function hasVideoTrack(stream: MediaStream | null): boolean {
  return Boolean(stream && stream.getVideoTracks().length > 0);
}

function CallPanel({
  view,
  title,
  error,
  remoteMuted = false,
  showScreenPopout,
  onVoice,
  onVideo,
  onScreen,
  onAccept,
  onDecline,
  onHangup,
  onMute,
  onScreenPopout,
}: {
  view: CallView;
  title: string;
  error: string;
  remoteMuted?: boolean;
  showScreenPopout: boolean;
  onVoice: () => void;
  onVideo: () => void;
  onScreen: () => void;
  onAccept: () => void;
  onDecline: () => void;
  onHangup: () => void;
  onMute: () => void;
  onScreenPopout: () => void;
}) {
  const { t } = useI18n();
  const desk = useScreenDesk();
  const live = view.phase === "building" || view.phase === "live";
  const status = (
    <CallStatus
      view={view}
      title={title}
      onAccept={onAccept}
      onDecline={onDecline}
      onHangup={onHangup}
      onMute={onMute}
    />
  );
  // Screen share: the status sits as a bar at the bottom of the shared-screen preview.
  const deskOn = live && view.mode === "screen" && desk.frame != null;
  const screenOn =
    live && view.mode === "screen"
      ? deskOn || hasVideoTrack(view.remoteStream)
        ? "remote"
        : hasVideoTrack(view.localStream)
          ? "local"
          : null
      : null;
  return (
    <aside className="glass call-panel media-dock" role="complementary" aria-label={t("chatCallPanel")}>
      <h2 className="call-panel-title">{t("chatCallPanel")}</h2>
      <div className="call-panel-actions">
        <CallStartButton label={t("chatCallVoice")} onClick={onVoice}>
          <PhoneIcon />
        </CallStartButton>
        <CallStartButton label={t("chatCallVideo")} onClick={onVideo}>
          <VideoIcon />
        </CallStartButton>
        <CallStartButton label={t("chatCallScreen")} onClick={onScreen}>
          <ScreenIcon />
        </CallStartButton>
      </div>
      {view.phase !== "idle" ? (
        <div className="call-panel-live" role="group" aria-label={t("chatMediaDock")}>
          {live ? (
            <>
              <MediaPreview
                label={t("chatLocalPreview")}
                stream={view.localStream}
                muted
                overlay={screenOn === "local" ? status : null}
              />
              <MediaPreview
                label={t("chatRemoteMedia")}
                stream={view.remoteStream}
                muted={remoteMuted}
                desk={deskOn}
                onExpand={showScreenPopout || deskOn ? onScreenPopout : undefined}
                overlay={screenOn === "remote" ? status : null}
              />
            </>
          ) : null}
          {screenOn ? null : status}
        </div>
      ) : (
        <p className="chat-quiet call-panel-idle">{t("chatCallIdle")}</p>
      )}
      {error ? <p className="err">{error}</p> : null}
    </aside>
  );
}

function CallStartButton({ label, onClick, children }: { label: string; onClick: () => void; children: ReactNode }) {
  return (
    <button className="btn btn-ghost call-start" type="button" onClick={onClick}>
      {children}
      <span>{label}</span>
    </button>
  );
}

function MediaPreview({
  label,
  stream,
  muted,
  onExpand,
  overlay = null,
  desk = false,
}: {
  label: string;
  stream: MediaStream | null;
  muted?: boolean;
  onExpand?: () => void;
  overlay?: ReactNode;
  desk?: boolean;
}) {
  const { t } = useI18n();
  const videoRef = useRef<HTMLVideoElement>(null);
  const audioRef = useRef<HTMLAudioElement>(null);
  const showVideo = Boolean(stream && stream.getVideoTracks().length > 0);
  useEffect(() => {
    const el = showVideo ? videoRef.current : audioRef.current;
    if (!el) {
      return;
    }
    try {
      el.srcObject = stream;
    } catch {
      // Test doubles are not DOM media streams.
    }
  }, [showVideo, stream]);
  return (
    // The label stays for screen readers only; the panel shows no "Local preview" / "Remote media" captions.
    <div className="media-slot" role="group" aria-label={label}>
      {showVideo || desk ? (
        <div className="media-frame">
          {desk ? <ScreenDeskView /> : <video ref={videoRef as RefObject<HTMLVideoElement>} autoPlay muted={muted} playsInline />}
          {onExpand ? (
            <button
              className="media-expand"
              type="button"
              aria-label={t("chatScreenPopout")}
              title={t("chatScreenPopout")}
              onClick={onExpand}
            >
              <ExpandIcon />
            </button>
          ) : null}
          {overlay}
        </div>
      ) : (
        <audio ref={audioRef as RefObject<HTMLAudioElement>} autoPlay muted={muted} />
      )}
    </div>
  );
}

function fileShot(msg: ChatMessage, open: boolean): boolean {
  const image = (msg.mime ?? "").startsWith("image/") && Boolean(msg.preview);
  if (msg.type !== "file" || !image) {
    return false;
  }
  return !(msg.burn && msg.direction === "in" && !open);
}

function FileShot({ msg, onOpen }: { msg: ChatMessage; onOpen?: () => void }) {
  const { t } = useI18n();
  const label = msg.name || t("chatPreview");
  return (
    <button type="button" className="chat-file-shot" aria-label={label} title={label} onClick={() => onOpen?.()}>
      <img alt={msg.name || ""} src={msg.preview} />
    </button>
  );
}

function MessageText({ text, query }: { text: string; query: string }) {
  const parts = linkParts(text);
  return (
    <>
      {parts.map((part, index) =>
        part.href ? (
          <button
            key={`${index}:${part.text}`}
            type="button"
            className="chat-link"
            onClick={(ev) => {
              ev.stopPropagation();
              openHttpURL(part.href ?? "");
            }}
          >
            <HighlightText text={part.text} query={query} />
          </button>
        ) : (
          <HighlightText key={`${index}:${part.text}`} text={part.text} query={query} />
        ),
      )}
    </>
  );
}

function HighlightText({ text, query }: { text: string; query: string }) {
  const parts = highlightParts(text, query);
  if (parts.length === 0 || (parts.length === 1 && !parts[0].match)) {
    return <>{text}</>;
  }
  return (
    <>
      {parts.map((part, index) =>
        part.match ? (
          <mark key={`${index}:${part.text}`} className="chat-hit">
            {part.text}
          </mark>
        ) : (
          <span key={`${index}:${part.text}`}>{part.text}</span>
        ),
      )}
    </>
  );
}

function BubbleBody({
  msg,
  caps,
  open,
  query,
  sending,
  onClose,
  onVoicePlay,
  canPlayMime,
  decodeVoice,
  onRedial,
  onOpenFile,
}: {
  msg: ChatMessage;
  caps: string[];
  open: boolean;
  query: string;
  sending?: boolean;
  onClose: () => Promise<void>;
  onVoicePlay?: () => void;
  canPlayMime?: (mime: string) => boolean;
  decodeVoice?: (mime: string, audio: string) => Promise<string | null>;
  onRedial?: (mode: CallMode) => void;
  onOpenFile?: () => void;
}) {
  const { t } = useI18n();
  if (msg.type === "call") {
    return <CallRecordBody msg={msg} onRedial={onRedial} />;
  }
  const inboundBurn = msg.burn && msg.direction === "in";
  const image = (msg.mime ?? "").startsWith("image/");
  if (inboundBurn && !open && msg.type !== "voice") {
    return <span className="chat-burn-label">{t("chatBurnCollapsed")}</span>;
  }
  if (msg.type === "voice") {
    if (inboundBurn && !open) {
      return <span className="chat-burn-label">{t("chatBurnCollapsed")}</span>;
    }
    return (
      <>
        <VoiceNote
          mime={msg.mime ?? ""}
          audio={msg.audio ?? ""}
          duration={msg.duration}
          direction={msg.direction === "out" ? "out" : "in"}
          sending={sending}
          onPlay={onVoicePlay}
          onEnded={() => {
            if (inboundBurn) {
              void onClose();
            }
          }}
          canPlayMime={canPlayMime}
          decodeVoice={decodeVoice}
        />
        {msg.burn && msg.direction === "out" ? <BurnBadge caps={caps} /> : null}
      </>
    );
  }
  if (msg.type === "text" && !inboundBurn) {
    return (
      <>
        <p>
          <MessageText text={msg.body ?? ""} query={query} />
        </p>
        {msg.burn && msg.direction === "out" ? <BurnBadge caps={caps} /> : null}
      </>
    );
  }
  if (inboundBurn && open) {
    return (
      <div className="chat-viewer">
        {msg.type === "text" ? (
          <p>
            <MessageText text={msg.body ?? ""} query={query} />
          </p>
        ) : null}
        {msg.type === "file" && image && msg.preview ? (
          <FileShot msg={msg} onOpen={onOpenFile} />
        ) : msg.type === "file" ? (
          <p className="chat-file-meta">
            <HighlightText text={msg.name ?? ""} query={query} /> · {formatBytes(msg.size ?? 0)}
          </p>
        ) : null}
      </div>
    );
  }
  if (msg.type === "file") {
    if (image && msg.preview) {
      return (
        <>
          <FileShot msg={msg} onOpen={onOpenFile} />
          {msg.burn && msg.direction === "out" ? <BurnBadge caps={caps} /> : null}
        </>
      );
    }
    return (
      <div className="chat-file">
        <p className="chat-file-meta">
          <HighlightText text={msg.name ?? ""} query={query} /> · {formatBytes(msg.size ?? 0)}
        </p>
        {msg.burn && msg.direction === "out" ? <BurnBadge caps={caps} /> : null}
      </div>
    );
  }
  return (
    <p>
      <HighlightText text={msg.body ?? ""} query={query} />
    </p>
  );
}

function CallRecordBody({ msg, onRedial }: { msg: ChatMessage; onRedial?: (mode: CallMode) => void }) {
  const { t } = useI18n();
  const mode = callRecordMode(msg);
  const outcome = callRecordOutcome(msg);
  const label = callModeLabel(mode, t);
  const text = callRecordText(msg, t);
  // Missed or cancelled incoming calls read red, like WeChat.
  const alert = msg.direction === "in" && (outcome === "missed" || outcome === "cancelled");
  const className = `chat-call-record ${msg.direction} ${outcome}${alert ? " alert" : ""}`;
  const icon = mode === "video" ? <VideoIcon /> : mode === "screen" ? <ScreenIcon /> : <PhoneIcon />;
  const body = (
    <>
      <span className="chat-call-record-icon" aria-hidden="true">
        {icon}
      </span>
      <span className="chat-call-record-text">{text}</span>
    </>
  );
  if (onRedial && mode) {
    return (
      <button
        type="button"
        className={className}
        data-outcome={outcome}
        title={`${label} · ${t("callRecAgain")}`}
        aria-label={`${label}: ${text}. ${t("callRecAgain")}`}
        onClick={() => onRedial(mode)}
      >
        {body}
      </button>
    );
  }
  return (
    <p className={className} data-outcome={outcome} title={label} aria-label={`${label}: ${text}`}>
      {body}
    </p>
  );
}

function IconButton({
  label,
  pressed,
  onClick,
  onPointerDown,
  onMouseDown,
  onPointerUp,
  onMouseUp,
  onPointerCancel,
  children,
}: {
  label: string;
  pressed?: boolean;
  onClick?: () => void;
  onPointerDown?: (e: PointerEvent<HTMLButtonElement>) => void;
  onMouseDown?: (e: ReactMouseEvent<HTMLButtonElement>) => void;
  onPointerUp?: () => void;
  onMouseUp?: () => void;
  onPointerCancel?: () => void;
  children: ReactNode;
}) {
  return (
    <button
      className="btn icon-btn"
      type="button"
      aria-label={label}
      title={label}
      aria-pressed={pressed}
      onClick={onClick}
      onPointerDown={onPointerDown}
      onMouseDown={onMouseDown}
      onPointerUp={onPointerUp}
      onMouseUp={onMouseUp}
      onPointerCancel={onPointerCancel}
    >
      {children}
    </button>
  );
}

function StrokeIcon({ d }: { d: string }) {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true">
      <path fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" d={d} />
    </svg>
  );
}

function LockIcon() {
  return <StrokeIcon d="M8 11V8a4 4 0 0 1 8 0v3M7 11h10v9H7z" />;
}

function ChevronIcon({ up = false }: { up?: boolean }) {
  return <StrokeIcon d={up ? "M6 14l6-6 6 6" : "M6 10l6 6 6-6"} />;
}

function HistoryIcon() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true">
      <path
        fill="none"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
        d="M6 6.5A2.5 2.5 0 0 1 8.5 4h7A2.5 2.5 0 0 1 18 6.5v6A2.5 2.5 0 0 1 15.5 15H11l-2.6 2.2c-.5.4-1.4 0-1.4-.7V15H8.5A2.5 2.5 0 0 1 6 12.5z"
      />
      <path fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" d="M9 8.5h6M9 11.5h4" />
    </svg>
  );
}

function FlameIcon({ filled = false }: { filled?: boolean }) {
  if (filled) {
    return (
      <svg viewBox="0 0 24 24" aria-hidden="true">
        <path
          fill="currentColor"
          d="M12 1.8c.4 2.8-.4 4.4-1.6 5.8 1-.4 1.8-1.2 2.2-2.2.8 1.5 3.2 3.1 3.2 6.2a5.8 5.8 0 0 1-11.6.4c0-2 .9-3.3 1.9-4.2.2 1.6 1.1 2.5 2.2 2.8C8.8 8.2 9.2 5.2 12 1.8z"
        />
      </svg>
    );
  }
  return <StrokeIcon d="M12 3s5 4.2 5 8.2A5 5 0 0 1 7 11.2C7 8.4 9.2 7 9.2 7S9.6 9 12 9c0-2.6 0-6 0-6z" />;
}

function BurnCountdown({ left }: { left: number | null }) {
  const { t } = useI18n();
  if (left == null) {
    return null;
  }
  return (
    <p className="chat-burn-count" role="timer" aria-live="polite" aria-label={fillCount(t("chatBurnCountdown"), left)}>
      <span className="chat-burn-count-num">{left}</span>
      <span className="chat-burn-count-unit">{t("chatBurnCountUnit")}</span>
    </p>
  );
}

function EyeIcon() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true">
      <path fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12z" />
      <circle cx="12" cy="12" r="3" fill="none" stroke="currentColor" strokeWidth="1.75" />
    </svg>
  );
}

function DownloadIcon() {
  return <StrokeIcon d="M12 4v11M8 11l4 4 4-4M5 20h14" />;
}

function RetryIcon() {
  return <StrokeIcon d="M20 12a8 8 0 1 1-2.2-5.5M20 4v5h-5" />;
}

function CheckIcon() {
  return <StrokeIcon d="M5 12.5 9.2 17 19 7" />;
}

function ClipIcon() {
  return <StrokeIcon d="M16.5 7.5 10 14a2.5 2.5 0 0 1-3.5-3.5l7-7a4 4 0 0 1 5.7 5.7l-7.2 7.2a5.5 5.5 0 0 1-7.8-7.8L12 2.5" />;
}

function MicIcon() {
  return <StrokeIcon d="M12 3a3 3 0 0 0-3 3v6a3 3 0 0 0 6 0V6a3 3 0 0 0-3-3zM6 11a6 6 0 0 0 12 0M12 17v4M9 21h6" />;
}

function PhoneIcon() {
  return <StrokeIcon d="M7 3h3l2 5-2.2 1.2a12 12 0 0 0 5 5L16 12l5 2v3a2 2 0 0 1-2 2A16 16 0 0 1 5 5a2 2 0 0 1 2-2z" />;
}

function VideoIcon() {
  return <StrokeIcon d="M3 8a2 2 0 0 1 2-2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8zM15 10.5 21 7v10l-6-3.5z" />;
}

function ScreenIcon() {
  return <StrokeIcon d="M3 5h18v12H3zM8 21h8M12 17v4" />;
}

function TrashIcon() {
  return <StrokeIcon d="M3 6h18M8 6V4h8v2M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6M10 11v6M14 11v6" />;
}

function CloseIcon() {
  return <StrokeIcon d="M6 6l12 12M18 6 6 18" />;
}

function ExpandIcon() {
  return <StrokeIcon d="M14 4h6v6M10 20H4v-6M20 4l-6.5 6.5M4 20l6.5-6.5" />;
}

function BurnBadge({ caps }: { caps: string[] }) {
  const { t } = useI18n();
  return (
    <div className="chat-actions">
      <p className="chat-badge">{caps.includes("burn") ? t("chatBurnRemoved") : t("chatBurnKept")}</p>
    </div>
  );
}
