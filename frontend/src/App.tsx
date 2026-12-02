import { useCallback, useEffect, useRef, useState } from "react";
import { WindowSetBackgroundColour, WindowSetDarkTheme, WindowSetLightTheme, WindowSetSystemDefaultTheme } from "../wailsjs/runtime/runtime";
import RemoteIncoming from "./components/RemoteIncoming";
import DerpSuggest from "./components/DerpSuggest";
import ScreenSharePopout from "./components/ScreenSharePopout";
import { useScreenDesk } from "./lib/screenDesk";
import Onboarding from "./components/Onboarding";
import { ToastProvider, useToasts } from "./components/toasts";
import ChatPage, { type ChatMessage } from "./pages/ChatPage";
import LobbyPage from "./pages/LobbyPage";
import MiaoPage from "./pages/MiaoPage";
import RemotePage from "./pages/RemotePage";
import ExportPage from "./pages/ExportPage";
import SettingsPage from "./pages/SettingsPage";
import type { SSHShell } from "./components/SSHDesk";
import TunnelPage from "./pages/TunnelPage";
import { readMappings, toPortMapping, writeMappings, type PortMappingRecord } from "./lib/portMappings";
import { defaultKeyName, keyNameForRegion } from "./lib/defaultKeyName";
import { filterAvailableKeys, occupiedKeyNames } from "./lib/occupiedKeys";
import { sameKeys, sameSessions } from "./lib/snapshot";
import { translate, useI18n, type MessageKey } from "./i18n";
import iconUrl from "./assets/icon.png";
import { abbrevPeerLabel, inboundAlertBody, inboundAlertTitle, isInboundAlert, readingOpenTranscript } from "./lib/chatNotify";
import { localizeChatError } from "./lib/chatText";
import { createLiveCall, type CallView, type LiveCall } from "./lib/liveCall";
import { openScreenWindow, type ScreenWindow } from "./lib/screenWindow";
import {
  MIAO_NOTIFY_WINDOW_MS,
  appInBackground,
  claimNotifySlot,
  readDesktopNotifications,
  writeDesktopNotifications,
} from "./lib/desktopNotify";
import { parseReceiveJob } from "./lib/miao";
import { NICKNAME_KEY, readNickname } from "./lib/nickname";
import { shouldAutoShowOnboarding, writeOnboardingSeen } from "./lib/onboarding";
import { ensureOsNotifications, focusAppWindow, sendOsNotification, type NotifyData } from "./lib/osNotify";
import { applyRemark, readRemarks, writeRemarks, type RemarkMap } from "./lib/remark";
import { readRoomNames, writeRoomNames } from "./lib/roomNames";
import { forgetRoomPin, orderWithPins, readRoomPins, renameRoomPin, toggleRoomPin, writeRoomPins } from "./lib/roomPins";
import { remarkIsShared, roomPrimaryLabel, roomTooltip } from "./lib/roomLabel";
import { applyRoomEvent, emptyRoom, type RoomSlice } from "./lib/roomState";
import {
  connectChatPeer,
  createKey,
  deleteKey,
  renameKey,
  discardChatMessage,
  getNetworkSettings,
  getUpdateStatus,
  hasWailsBindings,
  emptySSHDesk,
  getSSHDesk,
  listKeys,
  listSessions,
  openSSHShell,
  onNotifyOpen,
  onTailcatEvent,
  onTrayNavigate,
  onUpdateStatus,
  resendChatFile,
  removeSSHPeer,
  restartChatRoom,
  setChatRelay,
  saveChatFile,
  saveSSHPeer,
  sendChatFile,
  sendChatFileBytes,
  sendChatSignal,
  recordChatCall,
  sendChatText,
  sendChatVoice,
  setNetworkSettings,
  setSSHAllowAny,
  setSSHEnabled,
  setTrayUnread,
  startChatRoom,
  startForward,
  startPortServe,
  stopChatRoom,
  stopSession,
  writeSSHShell,
  type KeyInfo,
  type Session,
  type SSHDeskState,
  type TailcatEvent,
  type UpdateStatus,
} from "./lib/wails";

type Page = "miao" | "chat" | "tunnel" | "remote" | "export" | "settings";
type Theme = "system" | "light" | "dark";

const THEME_KEY = "tailcat-theme";
const SIDEBAR_KEY = "tailcat-sidebar";
type SidebarState = "open" | "hidden";

function readSidebar(): SidebarState {
  try {
    const stored = localStorage.getItem(SIDEBAR_KEY);
    if (stored === "hidden" || stored === "open") {
      return stored;
    }
  } catch {
    // Private mode still gets a default.
  }
  if (typeof window !== "undefined" && window.matchMedia?.("(max-width: 720px)").matches) {
    return "hidden";
  }
  return "open";
}

const CHAT_KINDS = new Set(["room-ready", "peer", "message", "transfer", "discard"]);
const TUNNEL_KINDS = new Set(["port_serve", "forward"]);

const NAV: Array<{ id: Exclude<Page, "settings" | "miao" | "remote">; labelKey: "navChat" | "navTunnel" }> = [
  { id: "chat", labelKey: "navChat" },
  { id: "tunnel", labelKey: "navTunnel" },
];

function applyTheme(theme: Theme): void {
  const root = document.documentElement;
  if (theme === "system") {
    root.removeAttribute("data-theme");
  } else {
    root.setAttribute("data-theme", theme);
  }
}

function paintWindowChrome(theme: Theme): void {
  const runtime = (window as unknown as { runtime?: { WindowSetLightTheme?: () => void } }).runtime;
  if (!runtime?.WindowSetLightTheme) {
    return;
  }
  const dark =
    theme === "dark" || (theme === "system" && window.matchMedia("(prefers-color-scheme: dark)").matches);
  try {
    if (theme === "system") {
      WindowSetSystemDefaultTheme();
    } else if (dark) {
      WindowSetDarkTheme();
    } else {
      WindowSetLightTheme();
    }
    if (dark) {
      WindowSetBackgroundColour(20, 18, 44, 255);
    } else {
      WindowSetBackgroundColour(231, 238, 252, 255);
    }
  } catch {
    // The browser preview has no window runtime.
  }
}

function readTheme(): Theme {
  const stored = localStorage.getItem(THEME_KEY);
  if (stored === "light" || stored === "dark" || stored === "system") {
    return stored;
  }
  return "system";
}

function AppShell() {
  const { t, locale } = useI18n();
  const { push } = useToasts();
  const pushRef = useRef(push);
  pushRef.current = push;
  const [page, setPageState] = useState<Page>("miao");
  const [guideOpen, setGuideOpen] = useState(() => shouldAutoShowOnboarding());
  const onGuideStep = useCallback((step: number) => {
    setPage(step >= 2 ? "miao" : "chat");
  }, []);
  const [theme, setTheme] = useState<Theme>(() => readTheme());
  const [sidebar, setSidebar] = useState<SidebarState>(() => readSidebar());

  function toggleSidebar(): void {
    setSidebar((current) => {
      const next = current === "open" ? "hidden" : "open";
      try {
        localStorage.setItem(SIDEBAR_KEY, next);
      } catch {
        // Ignore quota / private-mode failures.
      }
      return next;
    });
  }

  const [nickname, setNickname] = useState(() => readNickname());
  const [remarks, setRemarks] = useState<RemarkMap>(() => readRemarks());
  const [sessions, setSessions] = useState<Session[]>([]);
  const [keys, setKeys] = useState<KeyInfo[]>([]);
  const [region, setRegion] = useState("");
  const [derpMapURL, setDerpMapURL] = useState("");
  const [rooms, setRooms] = useState<Record<string, RoomSlice>>({});
  const [order, setOrder] = useState<string[]>([]);
  const [pins, setPins] = useState<string[]>(() => readRoomPins());
  const [roomNames, setRoomNames] = useState<Record<string, string>>(() => readRoomNames());
  const [renamingRoom, setRenamingRoom] = useState("");
  const [focus, setFocus] = useState("");
  const [lobby, setLobby] = useState(true);
  const [lobbyPeer, setLobbyPeer] = useState("");
  const [lobbyError, setLobbyError] = useState("");
  const [lobbyBusy, setLobbyBusy] = useState<"" | "temp" | "permanent" | "connect">("");
  const lobbyBusyRef = useRef<"" | "temp" | "permanent" | "connect">("");
  const [lobbyKey, setLobbyKey] = useState("");
  const [remoteKey, setRemoteKey] = useState("");
  const [lobbyKeyDraft, setLobbyKeyDraft] = useState(() => defaultKeyName());
  const [tunnelKeyDraft, setTunnelKeyDraft] = useState(() => defaultKeyName());

  const [closeAsk, setCloseAsk] = useState("");
  const [mappings, setMappings] = useState<PortMappingRecord[]>(() => readMappings());
  const [links, setLinks] = useState<Record<string, string>>({});
  const [tunnelBusy, setTunnelBusy] = useState(false);
  const [sshDesk, setSSHDesk] = useState<SSHDeskState>(() => emptySSHDesk());
  const [sshBusy, setSSHBusy] = useState(false);
  const [sshNote, setSSHNote] = useState("");
  const [shell, setShell] = useState<SSHShell | null>(null);
  const shellRef = useRef<SSHShell | null>(null);
  shellRef.current = shell;
  const shellBuf = useRef<Record<string, string>>({});
  const [liveSignal, setLiveSignal] = useState<{ seq: number; data: string } | null>(null);
  const [screenPopout, setScreenPopout] = useState(false);
  // Shared screen in a separate OS window (window.open). Falls back to the in-app popout.
  const [screenWin, setScreenWin] = useState(false);
  const screenWinRef = useRef<ScreenWindow | null>(null);
  const callRoomRef = useRef("");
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
  const callViewRef = useRef(callView);
  if (!callRef.current) {
    callRef.current = createLiveCall({
      send: (meta) => {
        const id = callRoomRef.current;
        if (!id) {
          throw new Error("no peer");
        }
        return sendChatSignal(id, JSON.stringify(meta));
      },
      onChange: (view) => {
        callViewRef.current = view;
        setCallView(view);
      },
      onRecord: (record) => {
        // Each side writes its own record; the call's room is still bound here.
        const id = callRoomRef.current;
        if (id) {
          void recordChatCall(id, record).catch(() => undefined);
        }
      },
    });
  }
  const roomsRef = useRef(rooms);
  const mappingsRef = useRef(mappings);
  const linksRef = useRef(links);
  const sessionsRef = useRef(sessions);
  const tunnelBusyRef = useRef(false);
  const autostartDidRef = useRef(false);
  const orderRef = useRef(order);
  const pinsRef = useRef(pins);
  const focusRef = useRef(focus);
  const lobbyRef = useRef(lobby);
  const pageRef = useRef(page);
  const pendingRef = useRef<TailcatEvent[]>([]);
  const localeRef = useRef(locale);
  const notifiedIds = useRef(new Set<string>());
  const unreadByRoom = useRef(new Map<string, Set<string>>());
  // First unread message per room, snapshotted when the room is read.
  const [newMarkers, setNewMarkers] = useState<Record<string, string>>({});
  const appliedChatErr = useRef<Record<string, string>>({});
  const appliedTunnelErr = useRef<Record<string, string>>({});
  const [notifyDenied, setNotifyDenied] = useState(false);
  const [desktopNotify, setDesktopNotify] = useState(() => readDesktopNotifications());
  const desktopNotifyRef = useRef(desktopNotify);
  desktopNotifyRef.current = desktopNotify;
  const [updateStatus, setUpdateStatus] = useState<UpdateStatus | null>(null);
  const [updateFocus, setUpdateFocus] = useState(0);
  mappingsRef.current = mappings;
  linksRef.current = links;
  sessionsRef.current = sessions;
  pageRef.current = page;
  localeRef.current = locale;
  const fallback = !hasWailsBindings();
  function setPage(next: Page): void {
    if (next !== "chat") {
      setLiveSignal(null);
    }
    pageRef.current = next;
    setPageState(next);
    setUpdateFocus(0);
  }

  function openUpdateSettings(): void {
    setLiveSignal(null);
    pageRef.current = "settings";
    setPageState("settings");
    setUpdateFocus((n) => n + 1);
  }

  function commitRooms(next: Record<string, RoomSlice>): void {
    roomsRef.current = next;
    setRooms(next);
  }

  function commitOrder(next: string[]): void {
    orderRef.current = next;
    setOrder(next);
  }

  function commitPins(next: string[]): void {
    pinsRef.current = next;
    setPins(next);
    writeRoomPins(next);
  }

  function commitFocus(id: string): void {
    focusRef.current = id;
    setFocus(id);
  }

  function commitLobby(open: boolean): void {
    lobbyRef.current = open;
    setLobby(open);
  }

  function showError(err: unknown): string {
    const message = err instanceof Error ? err.message : String(err);
    return localizeChatError(message, t) || message;
  }

  function pushError(message: string): void {
    const text = message.trim();
    if (text) {
      pushRef.current(text);
    }
  }

  function drain(id: string): TailcatEvent[] {
    const queued = pendingRef.current.filter((ev) => ev.SessionID === id);
    pendingRef.current = pendingRef.current.filter((ev) => ev.SessionID !== id);
    return queued;
  }

  function tr(key: MessageKey): string {
    return translate(localeRef.current, key);
  }

  function setDesktopNotifications(enabled: boolean): void {
    writeDesktopNotifications(enabled);
    desktopNotifyRef.current = enabled;
    setDesktopNotify(enabled);
    if (enabled) {
      void ensureOsNotifications();
    }
  }

  function deliverNotification(options: { id: string; title: string; body?: string; data?: NotifyData }): void {
    if (!desktopNotifyRef.current) {
      return;
    }
    void sendOsNotification(options).then((result) => {
      if (result === "denied") {
        setNotifyDenied(true);
      }
    });
  }

  function notePeerJoined(prev: RoomSlice, next: RoomSlice): void {
    const addr = next.peer.trim();
    if (!addr || addr === prev.peer.trim()) {
      return;
    }
    if (!claimNotifySlot(`peer:${next.id}:${addr}`)) {
      return;
    }
    if (!appInBackground(document)) {
      return;
    }
    deliverNotification({
      id: `peer:${next.id}:${addr}`,
      title: tr("productName"),
      body: tr("notifyPeerJoined").replace("{peer}", abbrevPeerLabel(addr)),
      data: { page: "chat", room: next.id },
    });
  }

  function noteMiao(ev: TailcatEvent): void {
    if (!ev.Data) {
      return;
    }
    const job = parseReceiveJob(ev.Data);
    if (!job) {
      return;
    }
    const name = job.files?.map((file) => file.name.trim()).find(Boolean) || tr("notifyFileFallback");
    if (job.status === "connecting" || job.status === "queued" || job.status === "downloading") {
      if (!claimNotifySlot(`miao-start:${job.id}`, Date.now(), MIAO_NOTIFY_WINDOW_MS)) {
        return;
      }
      if (!appInBackground(document)) {
        return;
      }
      deliverNotification({
        id: `miao-start:${job.id}`,
        title: tr("productName"),
        body: tr("notifyMiaoStarted").replace("{name}", name),
        data: { page: "miao" },
      });
      return;
    }
    if (job.status !== "done") {
      return;
    }
    if (!claimNotifySlot(`miao-done:${job.id}`, Date.now(), MIAO_NOTIFY_WINDOW_MS)) {
      return;
    }
    if (!appInBackground(document)) {
      return;
    }
    deliverNotification({
      id: `miao-done:${job.id}`,
      title: tr("productName"),
      body: tr("notifyMiaoDone").replace("{name}", name),
      data: { page: "miao" },
    });
  }

  function syncTrayUnread(): void {
    let n = 0;
    for (const ids of unreadByRoom.current.values()) {
      n += ids.size;
    }
    void setTrayUnread(n > 0);
  }

  function clearVisibleUnread(): void {
    const id = focusRef.current;
    const viewing = pageRef.current === "chat" && !lobbyRef.current && focusRef.current === id;
    if (!id || !readingOpenTranscript(document, viewing)) {
      return;
    }
    const ids = unreadByRoom.current.get(id);
    if (!ids || !unreadByRoom.current.delete(id)) {
      return;
    }
    const first = ids.values().next().value;
    if (first) {
      setNewMarkers((prev) => ({ ...prev, [id]: first }));
    }
    syncTrayUnread();
  }

  function noteInbound(room: RoomSlice, ev: TailcatEvent): void {
    if (ev.Kind !== "message" || !ev.Data) {
      return;
    }
    let msg: ChatMessage;
    try {
      msg = JSON.parse(ev.Data) as ChatMessage;
    } catch {
      return;
    }
    if (!msg.id || !isInboundAlert(msg) || notifiedIds.current.has(msg.id)) {
      return;
    }
    notifiedIds.current.add(msg.id);
    const viewingThisRoom =
      pageRef.current === "chat" && !lobbyRef.current && focusRef.current === room.id;
    if (readingOpenTranscript(document, viewingThisRoom)) {
      return;
    }
    const ids = unreadByRoom.current.get(room.id) ?? new Set<string>();
    ids.add(msg.id);
    unreadByRoom.current.set(room.id, ids);
    syncTrayUnread();
    deliverNotification({
      id: msg.id,
      title: inboundAlertTitle(room.peer, tr("productName")),
      body: inboundAlertBody(msg, tr),
      data: { page: "chat", room: room.id },
    });
  }

  function adoptRoom(sess: Session, peerDraft: string, keyName = ""): void {
    let room = emptyRoom(sess.ID, peerDraft);
    room.keyName = keyName;
    room.address = sess.Address || "";
    room.error = sess.Err ? showError(sess.Err) : "";
    const queued = drain(sess.ID);
    for (const ev of queued) {
      room = applyRoomEvent(room, ev);
    }
    commitRooms({ ...roomsRef.current, [sess.ID]: room });
    commitOrder([sess.ID, ...orderRef.current.filter((item) => item !== sess.ID)]);
    commitFocus(sess.ID);
    commitLobby(false);
    for (const ev of queued) {
      noteInbound(room, ev);
    }
    setLiveSignal(null);
    if (room.error) {
      pushError(room.error);
    }
  }

  function openLobby(): void {
    setPage("chat");
    commitLobby(true);
    setLiveSignal(null);
  }

  function selectRoom(id: string): void {
    setPage("chat");
    commitLobby(false);
    commitFocus(id);
    setLiveSignal(null);
  }

  function openChat(): void {
    setPage("chat");
    setLiveSignal(null);
    if (orderRef.current.length === 0) {
      commitLobby(true);
      return;
    }
    commitLobby(false);
    let id = focusRef.current;
    if (!id || !roomsRef.current[id]) {
      id = orderRef.current[0];
      commitFocus(id);
    }
  }

  const refresh = useCallback(async () => {
    try {
      const nextSessions = await listSessions();
      const nextKeys = await listKeys();
      const net = await getNetworkSettings();
      setSessions((prev) => (sameSessions(prev, nextSessions) ? prev : nextSessions));
      setKeys((prev) => (sameKeys(prev, nextKeys) ? prev : nextKeys));
      setRegion((prev) => (prev === net.Region ? prev : net.Region));
      setDerpMapURL((prev) => (prev === net.DERPMapURL ? prev : net.DERPMapURL));
    } catch {
      // Session refresh keeps the last good snapshot.
    }
  }, []);

  const refreshSSH = useCallback(async () => {
    try {
      setSSHDesk(await getSSHDesk());
    } catch {
      // Keep the last SSH desk snapshot.
    }
  }, []);

  useEffect(() => {
    if (page === "tunnel") {
      void refreshSSH();
    }
  }, [page, refreshSSH]);

  async function withSSH(action: () => Promise<SSHDeskState>): Promise<void> {
    setSSHBusy(true);
    setSSHNote("");
    try {
      setSSHDesk(await action());
    } catch (err) {
      pushError(showError(err));
    } finally {
      setSSHBusy(false);
    }
  }

  async function openShell(addr: string, system: boolean): Promise<void> {
    setSSHBusy(true);
    setSSHNote("");
    try {
      const sess = await openSSHShell(addr, system);
      await refreshSSH();
      const errText = (sess.Err || "").trim();
      if (errText) {
        pushError(showError(errText));
        return;
      }
      if (system) {
        shellRef.current = null;
        setShell(null);
        setSSHNote(t("sshOpenedTerminal"));
        setPage("tunnel");
        return;
      }
      const output = shellBuf.current[sess.ID] || sess.Progress || "";
      shellBuf.current[sess.ID] = output;
      const next = { id: sess.ID, address: addr, output };
      shellRef.current = next;
      setShell(next);
      setPage("tunnel");
    } catch (err) {
      pushError(showError(err));
    } finally {
      setSSHBusy(false);
    }
  }

  const mainRef = useRef<HTMLElement>(null);

  useEffect(() => {
    applyTheme(theme);
    localStorage.setItem(THEME_KEY, theme);
    paintWindowChrome(theme);
    if (theme !== "system") {
      return;
    }
    const media = window.matchMedia("(prefers-color-scheme: dark)");
    const onChange = () => paintWindowChrome("system");
    media.addEventListener("change", onChange);
    return () => media.removeEventListener("change", onChange);
  }, [theme]);

  useEffect(() => {
    localStorage.setItem(NICKNAME_KEY, nickname);
  }, [nickname]);

  useEffect(() => {
    writeRemarks(remarks);
  }, [remarks]);

  useEffect(() => {
    writeMappings(mappings);
  }, [mappings]);

  useEffect(() => {
    if (autostartDidRef.current) {
      return;
    }
    autostartDidRef.current = true;
    const targets = mappingsRef.current.filter((item) => item.mode === "serve" && item.autostart);
    if (targets.length === 0) {
      return;
    }
    void (async () => {
      for (const mapping of targets) {
        try {
          await startMappingCore(mapping.id);
          await refresh();
        } catch (err) {
          pushError(err instanceof Error ? err.message : String(err));
        }
      }
    })();
  }, []);

  useEffect(() => {
    const occupied = occupiedKeyNames({ mappings, remoteKey });
    if (lobbyKey && occupied.has(lobbyKey)) {
      setLobbyKey("");
    }
  }, [mappings, lobbyKey, remoteKey]);

  useEffect(() => {
    const node = mainRef.current;
    if (!node) {
      return;
    }
    if (page === "settings" && updateFocus > 0) {
      try {
        document.getElementById("settings-update")?.scrollIntoView({ block: "center" });
      } catch {
        // The in-browser test DOM may not implement scrolling.
      }
      return;
    }
    node.scrollTop = 0;
  }, [page, updateFocus]);

  useEffect(() => {
    let revision = 0;
    const off = onUpdateStatus((status) => {
      revision += 1;
      setUpdateStatus(status);
    });
    const ticket = revision;
    void getUpdateStatus().then((status) => {
      if (revision === ticket) {
        setUpdateStatus(status);
      }
    });
    return off;
  }, []);

  useEffect(() => {
    return onTrayNavigate((next) => {
      if (next === "chat") {
        openChat();
      } else if (next === "tunnel" || next === "settings") {
        setPage(next);
      }
    });
  }, []);

  useEffect(() => {
    if (readDesktopNotifications()) {
      void ensureOsNotifications();
    }
  }, []);

  useEffect(() => {
    clearVisibleUnread();
    const onFocus = () => clearVisibleUnread();
    window.addEventListener("focus", onFocus);
    document.addEventListener("visibilitychange", onFocus);
    return () => {
      window.removeEventListener("focus", onFocus);
      document.removeEventListener("visibilitychange", onFocus);
    };
  }, [page, focus, lobby]);

  useEffect(() => {
    return onNotifyOpen((target) => {
      focusAppWindow();
      if (target.page === "miao") {
        setPage("miao");
        return;
      }
      setPage("chat");
      const room = target.room.trim();
      if (room && roomsRef.current[room]) {
        commitLobby(false);
        commitFocus(room);
        return;
      }
      openChat();
    });
  }, []);

  useEffect(() => {
    void refresh();
    const off = onTailcatEvent((ev) => {
      const id = ev.SessionID;
      if (ev.Kind === "data" && id && ev.Data) {
        const prev = shellBuf.current[id] ?? "";
        const nextOut = (prev + ev.Data).slice(-20000);
        shellBuf.current[id] = nextOut;
        const open = shellRef.current;
        if (open && open.id === id) {
          const nextShell = { ...open, output: nextOut };
          shellRef.current = nextShell;
          setShell(nextShell);
        }
      }
      if (ev.Kind === "signal") {
        if (ev.Data && id) {
          const viewing = pageRef.current === "chat" && !lobbyRef.current && focusRef.current === id;
          const owned = callRoomRef.current === id && callViewRef.current.phase !== "idle";
          if (viewing || owned) {
            if (viewing) {
              callRoomRef.current = id;
            }
            const data = ev.Data;
            setLiveSignal((prev) => ({ seq: (prev?.seq ?? 0) + 1, data }));
          }
        }
        void refresh();
        return;
      }
      if (ev.Kind === "miao-receive") {
        noteMiao(ev);
        void refresh();
        return;
      }
      if (!id || !roomsRef.current[id]) {
        if (id && CHAT_KINDS.has(ev.Kind)) {
          pendingRef.current.push(ev);
        }
        void refresh();
        return;
      }
      const prev = roomsRef.current[id];
      const room = applyRoomEvent(prev, ev);
      commitRooms({ ...roomsRef.current, [id]: room });
      notePeerJoined(prev, room);
      noteInbound(room, ev);
      void refresh();
    });
    const timer = window.setInterval(() => {
      void refresh();
    }, 2000);
    return () => {
      off();
      window.clearInterval(timer);
    };
  }, [refresh]);

  useEffect(() => {
    const prevChat = appliedChatErr.current;
    const prevTunnel = appliedTunnelErr.current;
    const nextChat: Record<string, string> = {};
    const nextTunnel: Record<string, string> = {};
    const roomsNow = roomsRef.current;
    let changed = false;
    const nextRooms = { ...roomsNow };
    for (const sess of sessions) {
      const raw = (sess.Err || "").trim();
      if (sess.Kind === "chat") {
        if (!raw) {
          continue;
        }
        const room = nextRooms[sess.ID];
        if (!room) {
          continue;
        }
        nextChat[sess.ID] = raw;
        if (prevChat[sess.ID] === raw) {
          continue;
        }
        const message = localizeChatError(raw, (key) => translate(localeRef.current, key)) || raw;
        if (room.error !== message) {
          nextRooms[sess.ID] = { ...room, error: message };
          changed = true;
          pushRef.current(message);
        }
        continue;
      }
      if (!TUNNEL_KINDS.has(sess.Kind) || !raw) {
        continue;
      }
      nextTunnel[sess.ID] = raw;
      if (prevTunnel[sess.ID] !== raw) {
        pushRef.current(raw);
      }
    }
    appliedChatErr.current = nextChat;
    appliedTunnelErr.current = nextTunnel;
    if (changed) {
      roomsRef.current = nextRooms;
      setRooms(nextRooms);
    }
  }, [sessions]);

  function claimLobby(action: "temp" | "permanent" | "connect"): boolean {
    if (lobbyBusyRef.current) {
      return false;
    }
    lobbyBusyRef.current = action;
    setLobbyBusy(action);
    setLobbyError("");
    return true;
  }

  function releaseLobby(): void {
    lobbyBusyRef.current = "";
    setLobbyBusy("");
  }

  async function createTemporary(): Promise<void> {
    if (!claimLobby("temp")) {
      return;
    }
    const draft = lobbyPeer;
    try {
      const sess = await startChatRoom("");
      adoptRoom(sess, draft, "");
      setLobbyPeer("");
      setPage("chat");
    } catch (err) {
      pushError(showError(err));
    } finally {
      releaseLobby();
    }
  }

  async function createPermanent(): Promise<void> {
    if (lobbyBusyRef.current) {
      return;
    }
    const name = lobbyKey.trim();
    if (!name) {
      setLobbyError(t("lobbyKeyRequired"));
      return;
    }
    if (!claimLobby("permanent")) {
      return;
    }
    const draft = lobbyPeer;
    try {
      const sess = await startChatRoom(name);
      adoptRoom(sess, draft, name);
      setLobbyPeer("");
      setPage("chat");
    } catch (err) {
      pushError(showError(err));
    } finally {
      releaseLobby();
    }
  }

  async function saveLobbyKey(): Promise<void> {
    const name = keyNameForRegion(lobbyKeyDraft, region, locale);
    setLobbyError("");
    try {
      await createKey(name, false, region);
      setLobbyKey(name);
      setLobbyKeyDraft(defaultKeyName());
      const next = await listKeys();
      setKeys((prev) => (sameKeys(prev, next) ? prev : next));
    } catch (err) {
      pushError(showError(err));
    }
  }

  async function saveTunnelKey(): Promise<void> {
    const name = keyNameForRegion(tunnelKeyDraft, region, locale);
    try {
      await createKey(name, false, region);
      setTunnelKeyDraft(defaultKeyName());
      const next = await listKeys();
      setKeys((prev) => (sameKeys(prev, next) ? prev : next));
    } catch (err) {
      pushError(showError(err));
    }
  }

  function roomHasUserMessage(room: RoomSlice | undefined): boolean {
    return Boolean(room?.messages.some((msg) => msg.direction === "in" || msg.direction === "out"));
  }

  function requestCloseRoom(id: string): void {
    const room = roomsRef.current[id];
    if (!room) {
      return;
    }
    if (!roomHasUserMessage(room)) {
      void closeRoom(id);
      return;
    }
    setCloseAsk(id);
  }

  async function closeRoom(id: string): Promise<void> {
    setCloseAsk((current) => (current === id ? "" : current));
    try {
      await stopChatRoom(id);
    } catch (err) {
      const message = showError(err);
      const current = roomsRef.current[id];
      if (current && current.error !== message) {
        commitRooms({ ...roomsRef.current, [id]: { ...current, error: message } });
      }
      pushError(message);
      return;
    }
    pendingRef.current = pendingRef.current.filter((ev) => ev.SessionID !== id);
    const next = { ...roomsRef.current };
    delete next[id];
    commitRooms(next);
    const remaining = orderRef.current.filter((item) => item !== id && next[item]);
    commitOrder(remaining);
    commitPins(forgetRoomPin(pinsRef.current, id));
    if (focusRef.current === id) {
      if (remaining.length === 0) {
        commitFocus("");
        commitLobby(true);
      } else {
        const nextID = remaining[0];
        commitFocus(nextID);
      }
    }
    setLiveSignal(null);
  }

  async function connectLobby(): Promise<void> {
    if (lobbyBusyRef.current) {
      return;
    }
    const addr = lobbyPeer.trim();
    if (!addr.startsWith("tc")) {
      setLobbyError(t("chatAddrError"));
      return;
    }
    if (!claimLobby("connect")) {
      return;
    }
    const draft = lobbyPeer;
    try {
      const sess = await startChatRoom("");
      adoptRoom(sess, draft, "");
      setLobbyPeer("");
      setPage("chat");
      try {
        await connectChatPeer(sess.ID, addr);
      } catch (err) {
        const message = showError(err);
        const current = roomsRef.current[sess.ID];
        if (current && current.error !== message) {
          commitRooms({ ...roomsRef.current, [sess.ID]: { ...current, error: message } });
        }
        pushError(message);
      }
    } catch (err) {
      pushError(showError(err));
    } finally {
      releaseLobby();
    }
  }

  async function runTunnel(action: () => Promise<unknown>): Promise<void> {
    if (tunnelBusyRef.current) {
      return;
    }
    tunnelBusyRef.current = true;
    setTunnelBusy(true);
    try {
      await action();
      await refresh();
    } catch (err) {
      pushError(err instanceof Error ? err.message : String(err));
    } finally {
      tunnelBusyRef.current = false;
      setTunnelBusy(false);
    }
  }

  function addMapping(record: PortMappingRecord): void {
    const next = [record, ...mappingsRef.current.filter((item) => item.id !== record.id)];
    mappingsRef.current = next;
    setMappings(next);
  }

  function setMappingAutostart(id: string, enabled: boolean): void {
    const next = mappingsRef.current.map((item) =>
      item.id === id && item.mode === "serve" ? { ...item, autostart: enabled } : item,
    );
    mappingsRef.current = next;
    setMappings(next);
  }

  function setMappingAccessLog(id: string, enabled: boolean): void {
    const next = mappingsRef.current.map((item) =>
      item.id === id && item.mode === "serve" ? { ...item, accessLog: enabled } : item,
    );
    mappingsRef.current = next;
    setMappings(next);
  }

  async function startMappingCore(id: string): Promise<void> {
    const mapping = mappingsRef.current.find((item) => item.id === id);
    if (!mapping) {
      return;
    }
    const existingID = linksRef.current[id];
    if (existingID) {
      const existing = sessionsRef.current.find((item) => item.ID === existingID);
      if (existing && (existing.Status === "running" || existing.Status === "starting")) {
        return;
      }
      const cleared = { ...linksRef.current };
      delete cleared[id];
      linksRef.current = cleared;
      setLinks(cleared);
    }
    const port = toPortMapping(mapping);
    const started =
      mapping.mode === "serve"
        ? await startPortServe([port], mapping.keyName)
        : await startForward(mapping.peer, [port], mapping.openBrowser);
    const next = { ...linksRef.current, [id]: started.ID };
    linksRef.current = next;
    setLinks(next);
  }

  async function startMapping(id: string): Promise<void> {
    await runTunnel(() => startMappingCore(id));
  }

  async function stopMapping(id: string): Promise<void> {
    const sessionID = linksRef.current[id];
    if (!sessionID) {
      return;
    }
    await runTunnel(async () => {
      try {
        await stopSession(sessionID);
      } catch (err) {
        const message = err instanceof Error ? err.message : String(err);
        if (!/unknown session/i.test(message)) {
          throw err;
        }
      }
      // Drop the mapping→session link so Start can create a new session.
      // Leaving it behind made the next Start a silent no-op.
      const next = { ...linksRef.current };
      delete next[id];
      linksRef.current = next;
      setLinks(next);
    });
  }

  async function deleteMapping(id: string): Promise<void> {
    const sessionID = linksRef.current[id];
    await runTunnel(async () => {
      if (sessionID) {
        try {
          await stopSession(sessionID);
        } catch (err) {
          const message = err instanceof Error ? err.message : String(err);
          if (!/unknown session/i.test(message)) {
            throw err;
          }
        }
      }
      const nextLinks = { ...linksRef.current };
      delete nextLinks[id];
      linksRef.current = nextLinks;
      setLinks(nextLinks);
      const next = mappingsRef.current.filter((item) => item.id !== id);
      mappingsRef.current = next;
      setMappings(next);
    });
  }

  async function run(action: () => Promise<unknown>): Promise<void> {
    try {
      await action();
      await refresh();
    } catch (err) {
      pushError(showError(err));
    }
  }

  function rememberRoomName(address: string, name: string): void {
    const key = address.trim();
    if (!key) {
      return;
    }
    setRoomNames((prev) => {
      const next = { ...prev };
      if (!name.trim()) {
        delete next[key];
      } else {
        next[key] = name;
      }
      writeRoomNames(next);
      return next;
    });
  }

  function moveRoomName(from: string, to: string): void {
    const oldKey = from.trim();
    const newKey = to.trim();
    if (!oldKey || !newKey || oldKey === newKey) {
      return;
    }
    setRoomNames((prev) => {
      const name = prev[oldKey];
      if (!name) {
        return prev;
      }
      const next = { ...prev, [newKey]: name };
      delete next[oldKey];
      writeRoomNames(next);
      return next;
    });
  }

  async function commitRestart(id: string, keyName: string, sess: Session, patch: Partial<RoomSlice>): Promise<void> {
    const prev = roomsRef.current[id];
    // The room was closed while restart was in flight. Do not put it back.
    if (!prev) {
      if (sess.ID && sess.ID !== id) {
        void stopChatRoom(sess.ID);
      }
      return;
    }
    // A new session id must not overwrite a different room's slice.
    if (sess.ID !== id && roomsRef.current[sess.ID]) {
      return;
    }
    const address = sess.Address || prev.address;
    moveRoomName(prev.address, address);
    let room: RoomSlice = {
      ...prev,
      ...patch,
      id: sess.ID,
      keyName,
      address,
      peer: "",
      caps: [],
      messages: prev.messages.slice(),
      transfers: prev.transfers.slice(),
      error: sess.Err ? showError(sess.Err) : "",
    };
    for (const ev of drain(sess.ID)) {
      room = applyRoomEvent(room, ev);
    }
    const next = { ...roomsRef.current };
    if (sess.ID !== id) {
      delete next[id];
    }
    next[sess.ID] = room;
    commitRooms(next);
    commitOrder(orderRef.current.map((item) => (item === id ? sess.ID : item)));
    if (sess.ID !== id) {
      commitPins(renameRoomPin(pinsRef.current, id, sess.ID));
    }
    // Only move focus when the user is still on the room that was restarted.
    if (focusRef.current === id) {
      commitFocus(sess.ID);
      if (!lobbyRef.current) {
        commitLobby(false);
      }
    }
    if (room.error) {
      pushError(room.error);
    }
  }

  async function onRestart(keyName: string): Promise<void> {
    const id = focusRef.current;
    if (!id || lobbyRef.current || !roomsRef.current[id]) {
      return;
    }
    setLiveSignal(null);
    try {
      const sess = await restartChatRoom(id, keyName);
      await commitRestart(id, keyName, sess, {});
    } catch (err) {
      const message = showError(err);
      const current = roomsRef.current[id];
      if (!current) {
        pushError(message);
        return;
      }
      if (current.error !== message) {
        commitRooms({ ...roomsRef.current, [id]: { ...current, error: message } });
      }
      pushError(message);
    }
  }

  async function onSetRelay(token: string): Promise<void> {
    const id = focusRef.current;
    const current = id ? roomsRef.current[id] : undefined;
    if (!id || !current || lobbyRef.current || current.relay === token) {
      return;
    }
    setLiveSignal(null);
    try {
      const sess = await setChatRelay(id, token);
      await commitRestart(id, current.keyName, sess, { relay: token });
    } catch (err) {
      const message = showError(err);
      const latest = roomsRef.current[id];
      if (!latest) {
        pushError(message);
        return;
      }
      if (latest.error !== message) {
        commitRooms({ ...roomsRef.current, [id]: { ...latest, error: message } });
      }
      pushError(message);
    }
  }

  function rememberDraft(draft: { peer: string; composer: string; burn: boolean }): void {
    const id = focusRef.current;
    const current = roomsRef.current[id];
    if (!current) {
      return;
    }
    if (current.peerDraft === draft.peer && current.composer === draft.composer && current.burn === draft.burn) {
      return;
    }
    commitRooms({
      ...roomsRef.current,
      [id]: { ...current, peerDraft: draft.peer, composer: draft.composer, burn: draft.burn },
    });
  }

  useEffect(() => {
    if (!liveSignal) {
      return;
    }
    void callRef.current?.receive(liveSignal.data);
  }, [liveSignal]);

  useEffect(() => {
    // Leaving chat (tunnel, settings, lobby) must not hang up. A different room still does.
    if (callView.phase === "idle" || !focus || page !== "chat" || lobby) {
      return;
    }
    if (focus !== callRoomRef.current) {
      void callRef.current?.hangup();
    }
  }, [callView.phase, focus, page, lobby]);

  const chatRoom = !lobby && focus && rooms[focus] ? rooms[focus] : undefined;
  const showLobby = page === "chat" && !chatRoom;
  const hostingChat = page === "chat" && Boolean(chatRoom);
  const deskFrame = useScreenDesk().frame;
  const screenRemote = callView.mode === "screen" && (deskFrame != null || hasVideoTrack(callView.remoteStream));
  useEffect(() => {
    // The popout opens only from the expand icon on the shared screen; close it when the share ends.
    if (!screenRemote) {
      setScreenPopout(false);
    }
    const open = screenWinRef.current;
    if (open && (!screenRemote || open.stream !== callView.remoteStream)) {
      open.close();
      screenWinRef.current = null;
      setScreenWin(false);
    }
  }, [screenRemote, callView.remoteStream]);

  useEffect(() => () => screenWinRef.current?.close(), []);

  function openSharedScreen(): void {
    const stream = callViewRef.current.remoteStream;
    if (screenWinRef.current) {
      return;
    }
    const opened = stream
      ? openScreenWindow(stream, {
          title: `Tailcat Box · ${t("chatScreenPopoutTitle")}`,
          onClosed: () => {
            screenWinRef.current = null;
            setScreenWin(false);
          },
        })
      : null;
    if (opened) {
      screenWinRef.current = opened;
      setScreenWin(true);
      return;
    }
    setScreenPopout(true);
  }

  return (
    <div className="shell" data-sidebar={sidebar}>
      <aside className="glass sidebar">
        <button
          type="button"
          className="sidebar-toggle"
          aria-label={t("hideSidebar")}
          aria-expanded="true"
          aria-controls="tailcat-sidebar-nav"
          onClick={toggleSidebar}
        >
          <SidebarIcon />
        </button>
        <div className="brand">
          <div className="brand-logo-row">
            <img className="brand-mark" src={iconUrl} alt="" />
            {showUpdateBadge(updateStatus) ? (
              <button type="button" className="update-new" onClick={openUpdateSettings} aria-label={t("updateNewBadge")}>
                {t("updateNew")}
              </button>
            ) : null}
          </div>
          <div>
            <h1>{t("productName")}</h1>
            <p>{t("brandTagline")}</p>
          </div>
        </div>
        <nav className="nav" id="tailcat-sidebar-nav">
          <button
            type="button"
            className={`nav-btn ${page === "miao" ? "active" : ""}`}
            onClick={() => setPage("miao")}
          >
            <NavGlyph name="miao" />
            <span className="nav-label">{t("navMiao")}</span>
          </button>
          <button
            type="button"
            className={`nav-btn ${page === "remote" ? "active" : ""}`}
            onClick={() => setPage("remote")}
          >
            <NavGlyph name="remote" />
            <span className="nav-label">{t("navRemote")}</span>
          </button>
          {NAV.map((item) =>
            item.id !== "chat" ? (
              <button
                key={item.id}
                type="button"
                className={`nav-btn ${page === item.id ? "active" : ""}`}
                onClick={() => setPage(item.id)}
              >
                <NavGlyph name={item.id} />
                <span className="nav-label">{t(item.labelKey)}</span>
              </button>
            ) : (
              <span key={item.id} className="nav-chat">
                <button
                  type="button"
                  className={`nav-btn ${page === "chat" ? "active" : ""}`}
                  data-guide="chat"
                  onClick={openChat}
                >
                  <NavGlyph name="chat" />
                  <span className="nav-label">{t("navChat")}</span>
                </button>
                <div className="nav-rooms">
                  <button
                    type="button"
                    className={`nav-btn nav-child nav-new${showLobby ? " open" : ""}`}
                    data-guide="new-room"
                    onClick={openLobby}
                  >
                    {t("navNewRoom")}
                  </button>
                  <div className="nav-room-list">
                    {orderWithPins(order, pins).map((id) => {
                      const room = rooms[id];
                      if (!room) {
                        return null;
                      }
                      const peers = order.map((roomID) => rooms[roomID]?.peer ?? "");
                      const label = roomPrimaryLabel(
                        room.address,
                        t("roomStarting"),
                        room.peer,
                        remarks,
                        remarkIsShared(room.peer, peers, remarks),
                        roomNames[room.address] ?? "",
                      );
                      const selected = page === "chat" && !showLobby && focus === id;
                      const pinned = pins.includes(id);
                      return (
                        <div key={id} className={`nav-room-row has-pin${pinned ? " is-pinned" : ""}`}>
                          {renamingRoom === id ? (
                            <input
                              className="nav-room-rename"
                              aria-label={t("chatRoomName")}
                              defaultValue={roomNames[room.address] ?? ""}
                              placeholder={label}
                              autoFocus
                              onClick={(event) => event.stopPropagation()}
                              onKeyDown={(event) => {
                                if (event.key === "Enter") {
                                  rememberRoomName(room.address, event.currentTarget.value);
                                  setRenamingRoom("");
                                } else if (event.key === "Escape") {
                                  event.currentTarget.dataset.skip = "1";
                                  setRenamingRoom("");
                                }
                              }}
                              onBlur={(event) => {
                                if (event.currentTarget.dataset.skip !== "1") {
                                  rememberRoomName(room.address, event.currentTarget.value);
                                }
                                setRenamingRoom("");
                              }}
                            />
                          ) : (
                          <button
                            type="button"
                            className={`nav-btn nav-child ${selected ? "active" : ""}`}
                            title={roomTooltip(room.address, room.keyName)}
                            onClick={() => selectRoom(id)}
                          >
                            <span className="nav-room-label">
                              <span
                                className="nav-room-primary"
                                onClick={(event) => {
                                  event.stopPropagation();
                                  event.preventDefault();
                                  selectRoom(id);
                                  setRenamingRoom(id);
                                }}
                              >
                                {label}
                              </span>
                              {room.keyName ? <span className="nav-room-key">{room.keyName}</span> : null}
                            </span>
                          </button>
                          )}
                          <button
                            type="button"
                            className={`nav-room-pin${pinned ? " on" : ""}`}
                            aria-pressed={pinned}
                            aria-label={`${pinned ? t("roomUnpin") : t("roomPin")} ${label}`}
                            onClick={() => commitPins(toggleRoomPin(pinsRef.current, id))}
                          >
                            <RoomPinIcon />
                          </button>
                          <button
                            type="button"
                            className="nav-room-close"
                            aria-label={`${t("roomClose")} ${label}`}
                            onClick={() => requestCloseRoom(id)}
                          >
                            <RoomCloseIcon />
                          </button>
                        </div>
                      );
                    })}
                  </div>
                </div>
              </span>
            ),
          )}
        </nav>
        <div className="sidebar-footer">
          <button
            type="button"
            className={`nav-btn ${page === "export" ? "active" : ""}`}
            onClick={() => setPage("export")}
          >
            <NavGlyph name="export" />
            <span className="nav-label">{t("navExport")}</span>
          </button>
          <button
            type="button"
            className={`nav-btn ${page === "settings" ? "active" : ""}`}
            onClick={() => setPage("settings")}
          >
            <NavGlyph name="settings" />
            <span className="nav-label">{t("navSettings")}</span>
          </button>
          {fallback ? <div className="fallback-chip">{t("fallbackChip")}</div> : null}
        </div>
      </aside>
      <main ref={mainRef} className={`glass main${page === "remote" ? " is-remote" : ""}`}>
        {sidebar === "hidden" ? (
          <button
            type="button"
            className="sidebar-toggle sidebar-toggle-float"
            aria-label={t("showSidebar")}
            aria-expanded="false"
            onClick={toggleSidebar}
          >
            <SidebarIcon />
          </button>
        ) : null}
        {page === "miao" ? (
          <MiaoPage />
        ) : page === "chat" ? (
          showLobby || !chatRoom ? (
            <LobbyPage
              peer={lobbyPeer}
              error={lobbyError}
              keys={filterAvailableKeys(
                keys.map((key) => ({ name: key.Name, source: key.Source })),
                occupiedKeyNames({ mappings, remoteKey }),
              )}
              keyName={lobbyKey}
              keyDraft={lobbyKeyDraft}
              onPeer={(value) => {
                setLobbyPeer(value);
                setLobbyError("");
              }}
              onKey={setLobbyKey}
              onKeyDraft={setLobbyKeyDraft}
              onCreate={() => void createTemporary()}
              onCreatePermanent={() => void createPermanent()}
              onSaveKey={() => void saveLobbyKey()}
              onConnect={() => void connectLobby()}
              busy={lobbyBusy}
            />
          ) : (
            <ChatPage
              key={chatRoom.id}
              address={chatRoom.address}
              onSSH={(addr) => void openShell(addr, false)}
              peer={chatRoom.peer}
              caps={chatRoom.caps}
              messages={chatRoom.messages}
              newMarkerId={newMarkers[chatRoom.id] ?? ""}
              transfers={chatRoom.transfers}
              roomError={chatRoom.error}
              initialPeerDraft={chatRoom.peerDraft}
              initialComposer={chatRoom.composer}
              initialBurn={chatRoom.burn}
              onRoomDraft={rememberDraft}
              nickname={nickname}
              remarks={remarks}
              onRemark={(address, raw, commit) => {
                setRemarks((prev) => applyRemark(prev, address, raw, commit));
              }}
              relay={chatRoom.relay}
              onRelay={(token) => void onSetRelay(token)}
              roomName={roomNames[chatRoom.address] ?? ""}
              onRoomName={(name) => rememberRoomName(chatRoom.address, name)}
              onConnect={(addr) => connectChatPeer(chatRoom.id, addr)}
              onSend={(body, burn, ttl) => sendChatText(chatRoom.id, body, burn, ttl)}
              onSendVoice={(mime, duration, audio, burn, ttl) =>
                sendChatVoice(chatRoom.id, mime, duration, audio, burn, ttl)
              }
              onSendSignal={(meta) => sendChatSignal(chatRoom.id, meta)}
              shellCall={callRef.current ?? undefined}
              shellView={callView}
              shellScreenOpen={screenPopout || screenWin}
              onShellScreenPopout={openSharedScreen}
              onBindCall={async () => {
                if (callViewRef.current.phase !== "idle" && callRoomRef.current && callRoomRef.current !== chatRoom.id) {
                  await callRef.current?.hangup();
                }
                callRoomRef.current = chatRoom.id;
              }}
              onSendPath={(path, burn, ttl) => sendChatFile(chatRoom.id, path, burn, ttl)}
              onSendBrowserFile={(file, burn, ttl) => sendChatFileBytes(chatRoom.id, file, burn, ttl)}
              onDiscard={(messageID) => discardChatMessage(chatRoom.id, messageID)}
              onResend={(messageID) => resendChatFile(chatRoom.id, messageID)}
              onSave={(messageID) => saveChatFile(chatRoom.id, messageID)}
              onRetry={() => onRestart(chatRoom.keyName)}
              notifyNote={notifyDenied ? t("chatNotifyDenied") : ""}
            />
          )
        ) : page === "remote" ? null : page === "tunnel" ? (
          <TunnelPage
            mappings={mappings}
            sessions={sessions}
            links={links}
            busy={tunnelBusy}
            keys={filterAvailableKeys(
              keys.map((key) => ({ name: key.Name, source: key.Source })),
              occupiedKeyNames({ rooms: Object.values(rooms), remoteKey }),
            )}
            keyDraft={tunnelKeyDraft}
            onKeyDraft={setTunnelKeyDraft}
            onSaveKey={() => void saveTunnelKey()}
            ssh={{
              desk: sshDesk,
              busy: sshBusy,
              note: sshNote,
              shell,
              onToggle: (enabled) => void withSSH(() => setSSHEnabled(enabled)),
              onAllowAny: (allow) => void withSSH(() => setSSHAllowAny(allow, allow)),
              onAddPeer: (name, address) => void withSSH(() => saveSSHPeer(name, address)),
              onRemovePeer: (address) => void withSSH(() => removeSSHPeer(address)),
              onShell: (address, system) => void openShell(address, system),
              onShellInput: (data) => {
                const current = shellRef.current;
                if (current) {
                  void writeSSHShell(current.id, data);
                }
              },
              onShellClose: () => {
                const current = shellRef.current;
                shellRef.current = null;
                setShell(null);
                if (current) {
                  void stopSession(current.id);
                }
              },
            }}
            onAdd={addMapping}
            onStart={(id) => void startMapping(id)}
            onStop={(id) => void stopMapping(id)}
            onDelete={(id) => void deleteMapping(id)}
            onAutostart={setMappingAutostart}
            onAccessLog={setMappingAccessLog}
          />
        ) : page === "export" ? (
          <ExportPage />
        ) : (
          <SettingsPage
            highlightUpdate={updateFocus > 0}
            theme={theme}
            onTheme={setTheme}
            nickname={nickname}
            onNickname={setNickname}
            keys={keys}
            busy={false}
            error=""
            region={region}
            derpMapURL={derpMapURL}
            onCreate={(name, client, keyRegion) => run(() => createKey(name, client, keyRegion))}
            onDelete={(name) => run(() => deleteKey(name))}
            onRename={(oldName, newName) => run(() => renameKey(oldName, newName))}
            onSaveNetwork={(nextRegion, nextDERP) => run(() => setNetworkSettings(nextRegion, nextDERP))}
            desktopNotifications={desktopNotify}
            onDesktopNotifications={setDesktopNotifications}
            onShowGuide={() => setGuideOpen(true)}
          />
        )}
        <div className="remote-slot" hidden={page !== "remote"}>
          <RemotePage
            occupied={occupiedKeyNames({ rooms: Object.values(rooms), mappings })}
            onHoldKey={setRemoteKey}
          />
        </div>
      </main>
      <RemoteIncoming />
      <DerpSuggest />
      {closeAsk ? (
        <div className="modal-backdrop" role="presentation" onClick={() => setCloseAsk("")}>
          <div
            className="glass modal modal-compact"
            role="dialog"
            aria-modal="true"
            aria-labelledby="room-close-title"
            aria-describedby="room-close-body"
            onClick={(ev) => ev.stopPropagation()}
          >
            <h3 id="room-close-title">{t("roomCloseTitle")}</h3>
            <p id="room-close-body">{t("roomCloseConfirm")}</p>
            <div className="row">
              <button className="btn btn-ghost" type="button" onClick={() => setCloseAsk("")}>
                {t("cancel")}
              </button>
              <button className="btn btn-danger" type="button" onClick={() => void closeRoom(closeAsk)}>
                {t("roomClose")}
              </button>
            </div>
          </div>
        </div>
      ) : null}
      {screenPopout && (callView.remoteStream || deskFrame) ? (
        <ScreenSharePopout
          stream={callView.remoteStream}
          onClose={() => setScreenPopout(false)}
        />
      ) : null}
      <ShellCallAudio stream={shellAudioStream(callView, hostingChat, screenPopout, screenWin)} />
      <Onboarding
        open={guideOpen}
        onStep={onGuideStep}
        onSkip={() => setGuideOpen(false)}
        onDismiss={() => {
          writeOnboardingSeen();
          setGuideOpen(false);
        }}
      />
    </div>
  );
}

export default function App() {
  return (
    <ToastProvider>
      <AppShell />
    </ToastProvider>
  );
}

function hasVideoTrack(stream: MediaStream | null): boolean {
  return Boolean(stream && stream.getVideoTracks().length > 0);
}

// Voice and video audio always plays here so it keeps going on any page; the chat preview stays muted.
// Screen share audio plays here only when neither the chat preview nor the in-app popout plays it.
// The OS window's video is muted and the chat preview mutes while it is open, so audio stays here.
function shellAudioStream(
  view: CallView,
  hostingChat: boolean,
  screenPopout: boolean,
  screenWin: boolean,
): MediaStream | null {
  if (view.mode === "voice" || view.mode === "video") {
    return view.remoteStream;
  }
  if (view.mode === "screen" && !screenPopout && (!hostingChat || screenWin)) {
    return view.remoteStream;
  }
  return null;
}

function ShellCallAudio({ stream }: { stream: MediaStream | null }) {
  const ref = useRef<HTMLAudioElement>(null);
  useEffect(() => {
    const el = ref.current;
    if (!el) {
      return;
    }
    try {
      el.srcObject = stream;
    } catch {
      // Test doubles are not DOM media streams.
    }
  }, [stream]);
  return <audio ref={ref} className="shell-call-audio" autoPlay />;
}

function RoomPinIcon() {
  return (
    <svg className="nav-room-close-icon" viewBox="0 0 24 24" aria-hidden="true">
      <path
        fill="none"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
        d="M8 4.5h8l-1.2 6.2 2.7 2.3H6.5l2.7-2.3L8 4.5zM12 13v6.5"
      />
    </svg>
  );
}

function RoomCloseIcon() {
  return (
    <svg className="nav-room-close-icon" viewBox="0 0 24 24" aria-hidden="true">
      <path fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" d="M6 6l12 12M18 6 6 18" />
    </svg>
  );
}

function showUpdateBadge(status: UpdateStatus | null): boolean {
  if (!status?.UpdateAvailable) {
    return false;
  }
  return status.Status !== "error" && status.Status !== "unsupported";
}

function SidebarIcon() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true">
      <path
        fill="none"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
        d="M5 5.5h14A1.5 1.5 0 0 1 20.5 7v10A1.5 1.5 0 0 1 19 18.5H5A1.5 1.5 0 0 1 3.5 17V7A1.5 1.5 0 0 1 5 5.5zM9.5 5.5v13"
      />
    </svg>
  );
}

function NavGlyph({ name }: { name: "miao" | "chat" | "tunnel" | "remote" | "export" | "settings" }) {
  const d =
    name === "miao"
      ? "M7 4.5h10a2 2 0 0 1 2 2v11a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2v-11a2 2 0 0 1 2-2zM12 8v5.5M9.6 11.2 12 13.6l2.4-2.4"
      : name === "chat"
      ? "M5 6.5A2.5 2.5 0 0 1 7.5 4h9A2.5 2.5 0 0 1 19 6.5v6A2.5 2.5 0 0 1 16.5 15H9l-3.5 3V6.5z"
      : name === "tunnel"
        ? "M9 8H7a4 4 0 0 0 0 8h2M15 8h2a4 4 0 0 1 0 8h-2M8 12h8"
        : name === "remote"
          ? "M4.5 6h15a1 1 0 0 1 1 1v8.5a1 1 0 0 1-1 1h-15a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1zM8 19.5h8M12 16.5v3M14 9.2l2.1 2.1L14 13.4"
          : name === "export"
            ? "M12 3.5v8M9 8.5 12 11.5 15 8.5M6 13.5h12a1.5 1.5 0 0 1 1.5 1.5v4A1.5 1.5 0 0 1 18 20.5H6A1.5 1.5 0 0 1 4.5 19v-4A1.5 1.5 0 0 1 6 13.5z"
            : "M12 15.2a3.2 3.2 0 1 0 0-6.4 3.2 3.2 0 0 0 0 6.4zM12 3.5v2.1M12 18.4v2.1M4.8 6.2l1.5 1.5M17.7 16.3l1.5 1.5M3.5 12h2.1M18.4 12h2.1M4.8 17.8l1.5-1.5M17.7 7.7l1.5-1.5";
  return (
    <svg className="nav-glyph" viewBox="0 0 24 24" aria-hidden="true">
      <path fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" d={d} />
    </svg>
  );
}
