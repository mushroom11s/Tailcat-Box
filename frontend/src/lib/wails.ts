import {
  CheckForUpdate as bindCheckForUpdate,
  ConnectChatPeer as bindConnectChatPeer,
  CreateKey as bindCreateKey,
  DecodeChatVoice as bindDecodeChatVoice,
  DeleteKey as bindDeleteKey,
  RenameKey as bindRenameKey,
  CancelMiaoReceive as bindCancelMiaoReceive,
  DiscardMiaoReceive as bindDiscardMiaoReceive,
  EndMiaoShare as bindEndMiaoShare,
  DiscardChatMessage as bindDiscardChatMessage,
  DownloadUpdate as bindDownloadUpdate,
  DialPipe as bindDialPipe,
  GetMiaoChunkStreams as bindGetMiaoChunkStreams,
  GetNetworkSettings as bindGetNetworkSettings,
  ListKeys as bindListKeys,
  ListSessions as bindListSessions,
  ParseAddr as bindParseAddr,
  ResolveAddr as bindResolveAddr,
  RevealDownloadedUpdate as bindRevealDownloadedUpdate,
  RevealPath as bindRevealPath,
  StartBrowse as bindStartBrowse,
  StartForward as bindStartForward,
  StartPing as bindStartPing,
  StartPipeServe as bindStartPipeServe,
  StartPortServe as bindStartPortServe,
  StartRecv as bindStartRecv,
  ResendChatFile as bindResendChatFile,
  RestartChatRoom as bindRestartChatRoom,
  SetChatRelay as bindSetChatRelay,
  SaveChatFile as bindSaveChatFile,
  CaptureDesk as bindCaptureDesk,
  SendChatFile as bindSendChatFile,
  SendChatFileBytes as bindSendChatFileBytes,
  SendChatSignal as bindSendChatSignal,
  RecordChatCall as bindRecordChatCall,
  SendChatText as bindSendChatText,
  SendChatVoice as bindSendChatVoice,
  StartChatRoom as bindStartChatRoom,
  StartCopy as bindStartCopy,
  StartFilesServe as bindStartFilesServe,
  SetMiaoChunkStreams as bindSetMiaoChunkStreams,
  SetMiaoReceiveDest as bindSetMiaoReceiveDest,
  StartMiaoReceive as bindStartMiaoReceive,
  StartMiaoShare as bindStartMiaoShare,
  ListMiaoReceives as bindListMiaoReceives,
  ListRemote as bindListRemote,
  SelectDirectory as bindSelectDirectory,
  SelectFiles as bindSelectFiles,
  SetNetworkSettings as bindSetNetworkSettings,
  StartSSHServe as bindStartSSHServe,
  StartSSHClient as bindStartSSHClient,
  GetSSHDesk as bindGetSSHDesk,
  SetSSHEnabled as bindSetSSHEnabled,
  SetSSHAllowAny as bindSetSSHAllowAny,
  SaveSSHPeer as bindSaveSSHPeer,
  RemoveSSHPeer as bindRemoveSSHPeer,
  OpenSSHShell as bindOpenSSHShell,
  WriteSSHShell as bindWriteSSHShell,
  StartSOCKS as bindStartSOCKS,
  StartExitNode as bindStartExitNode,
  StartExec as bindStartExec,
  StopChatRoom as bindStopChatRoom,
  StopSession as bindStopSession,
  TailcatVersion as bindTailcatVersion,
  GetClientInfo as bindGetClientInfo,
  GetSystemInfo as bindGetSystemInfo,
  GetUpdateStatus as bindGetUpdateStatus,
  JoinMiaoShare as bindJoinMiaoShare,
  MiaoShareStatus as bindMiaoShareStatus,
  SetLaunchAtLogin as bindSetLaunchAtLogin,
  SetReceiveBetaUpdates as bindSetReceiveBetaUpdates,
  SetTrayUnread as bindSetTrayUnread,
  SetUILocale as bindSetUILocale,
} from "../../wailsjs/go/main/App";
import { BrowserOpenURL, EventsOn } from "../../wailsjs/runtime/runtime";
import { adapter, main, session, store } from "../../wailsjs/go/models";
import { createBrowserHub } from "./chatBrowser";
import { browserCancelReceive, browserDiscardReceive, browserEndMiao, browserJoinMiao, browserListMiao, browserListReceives, browserSetReceiveDest, browserStartMiao, browserStartReceive, setMiaoBrowserEmit } from "./miaoBrowser";
import { parseReceiveJob, parseShare, type MiaoFileInput, type MiaoReceipt, type MiaoShare, type ReceiveJob } from "./miao";

export type Session = {
  ID: string;
  Kind: string;
  Status: string;
	Address: string;
	CreatedAt: string;
	Err: string;
	Progress: string;
	Dangerous: boolean;
	Log?: string[];
};

export type TailcatEvent = {
  SessionID: string;
  Kind: "ready" | "data" | "error" | "closed" | string;
  Address?: string;
  Data?: string;
  Err?: string;
};

export type PortMapping = {
  LocalPort: number;
  RemoteHost: string;
  RemotePort: number;
  Socket?: string;
  AccessLog?: boolean;
};

export type KeyInfo = {
  Name: string;
  Path: string;
  Client: boolean;
  Address: string;
  Source: string;
  Region: string;
};

export type NetworkSettings = {
  Region: string;
  DERPMapURL: string;
};

export type FileEntry = {
  Name: string;
  IsDir: boolean;
  Size: number;
  Mode: string;
  ModTime: string;
};

export type ClientInfo = {
  StartedAt: string;
  AppVersion: string;
  TailcatVersion: string;
  LastUpdateCheck: string;
};

export type UpdateStatus = {
  CurrentVersion: string;
  LatestVersion: string;
  LatestTag: string;
  UpdateAvailable: boolean;
  Notes: string;
  ReleaseURL: string;
  AssetName: string;
  DownloadURL: string;
  LastChecked: string;
  Status: string;
  Error: string;
  DownloadedPath: string;
  ProgressPercent: number;
  Platform: string;
};

export type UpdateProgress = {
  Received: number;
  Total: number;
  Percent: number;
};

export type SystemInfo = {
  OSVersion: string;
  LaunchAtLogin: boolean;
  LaunchAtLoginSupported: boolean;
  ReceiveBetaUpdates: boolean;
  NetworkOnline: boolean;
  NetworkSummary: string;
};

const TAILCAT_EVENT = "tailcat:event";
export const TRAY_NAVIGATE_EVENT = "tailcat:navigate";
export const NOTIFY_OPEN_EVENT = "tailcat:notify-open";

export type NotifyOpen = {
  page: "chat" | "miao";
  room: string;
};
export const UPDATE_EVENT = "tailcat:update";
export const UPDATE_PROGRESS_EVENT = "tailcat:update-progress";

type GoWindow = Window & {
  go?: { main?: { App?: { StartChatRoom?: unknown; CaptureDesk?: (maxW: number, maxH: number) => Promise<string> } } };
  runtime?: unknown;
};

function goWindow(): GoWindow {
  return window as GoWindow;
}

export function hasWailsBindings(): boolean {
  return typeof window !== "undefined" && typeof goWindow().go?.main?.App?.StartChatRoom === "function";
}

function asSession(s: session.Session): Session {
  const created =
    typeof s.CreatedAt === "string"
      ? s.CreatedAt
      : s.CreatedAt != null
        ? String(s.CreatedAt)
        : "";
  return {
    ID: s.ID,
    Kind: s.Kind,
    Status: s.Status,
    Address: s.Address ?? "",
    CreatedAt: created,
    Err: s.Err ?? "",
    Progress: s.Progress ?? "",
    Dangerous: Boolean(s.Dangerous),
    Log: Array.isArray(s.Log) ? s.Log : [],
  };
}

function asKey(k: store.KeyInfo): KeyInfo {
  return {
    Name: k.Name,
    Path: k.Path ?? "",
    Client: Boolean(k.Client),
    Address: k.Address ?? "",
    Source: k.Source ?? "",
    Region: k.Region ?? "",
  };
}

function toMapping(m: PortMapping): adapter.PortMapping {
  return adapter.PortMapping.createFrom({
    LocalPort: m.LocalPort,
    RemoteHost: m.RemoteHost,
    RemotePort: m.RemotePort,
    Socket: m.Socket ?? "",
    AccessLog: Boolean(m.AccessLog),
  });
}

type FakeState = {
  sessions: Session[];
  keys: KeyInfo[];
  listeners: Array<(ev: TailcatEvent) => void>;
  navListeners: Array<(page: string) => void>;
  notifyOpenListeners: Array<(target: NotifyOpen) => void>;
  updateListeners: Array<(status: UpdateStatus) => void>;
  progressListeners: Array<(progress: UpdateProgress) => void>;
  serveStops: Map<string, () => void>;
  ports: Map<string, string>;
  portKeys: Map<string, string>;
  files: Map<string, string>;
  peers: Map<string, string>;
  startedAt: string;
  lastUpdateCheck: string;
  launchAtLogin: boolean;
  receiveBetaUpdates: boolean;
  miaoChunkStreams: number;
  update: UpdateStatus;
  updateChecks: number;
  updateDownload: Promise<UpdateStatus> | null;
  updateDownloadTimer: ReturnType<typeof setInterval> | null;
};

function emptyUpdateStatus(): UpdateStatus {
  return {
    CurrentVersion: "0.1.0-dev",
    LatestVersion: "",
    LatestTag: "",
    UpdateAvailable: false,
    Notes: "",
    ReleaseURL: "",
    AssetName: "",
    DownloadURL: "",
    LastChecked: "",
    Status: "",
    Error: "",
    DownloadedPath: "",
    ProgressPercent: 0,
    Platform: "linux",
  };
}

const fake: FakeState = {
  sessions: [],
  keys: [],
  listeners: [],
  navListeners: [],
  notifyOpenListeners: [],
  updateListeners: [],
  progressListeners: [],
  serveStops: new Map(),
  ports: new Map(),
  portKeys: new Map(),
  files: new Map(),
  peers: new Map(),
  startedAt: new Date().toISOString(),
  lastUpdateCheck: "",
  launchAtLogin: false,
  receiveBetaUpdates: false,
  miaoChunkStreams: 4,
  update: emptyUpdateStatus(),
  updateChecks: 0,
  updateDownload: null,
  updateDownloadTimer: null,
};

function newID(): string {
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

function emitFake(ev: TailcatEvent): void {
  if (ev.Kind === "data" && ev.Data) {
    const current = fake.sessions.find((s) => s.ID === ev.SessionID);
    if (current) {
      current.Progress = ev.Data;
    }
  }
  for (const listener of fake.listeners) {
    listener(ev);
  }
}

function upsertFake(sess: Session): void {
  const idx = fake.sessions.findIndex((s) => s.ID === sess.ID);
  if (idx >= 0) {
    fake.sessions[idx] = sess;
  } else {
    fake.sessions.push(sess);
  }
}

function newSess(kind: string, address = ""): Session {
  const sess: Session = {
    ID: newID(),
    Kind: kind,
    Status: "starting",
    Address: address,
    CreatedAt: new Date().toISOString(),
    Err: "",
    Progress: "",
    Dangerous: false,
  };
  upsertFake(sess);
  return sess;
}

function later(fn: () => void): number {
  return window.setTimeout(fn, 10);
}

async function fakeStartPipeServe(): Promise<Session> {
  const sess = newSess("pipe_serve");
  const timer = later(() => {
    const current = fake.sessions.find((s) => s.ID === sess.ID);
    if (!current || current.Status === "stopped") {
      return;
    }
    current.Status = "running";
    current.Address = "tc:fake-" + current.ID;
    emitFake({ SessionID: current.ID, Kind: "ready", Address: current.Address });
  });
  fake.serveStops.set(sess.ID, () => window.clearTimeout(timer));
  return { ...sess };
}

async function fakeDialPipe(addr: string, payload: string): Promise<Session> {
  const sess = newSess("pipe_dial", addr);
  later(() => {
    const current = fake.sessions.find((s) => s.ID === sess.ID);
    if (!current) {
      return;
    }
    if (!addr.startsWith("tc:fake-")) {
      current.Status = "error";
      current.Err = "invalid address";
      emitFake({ SessionID: current.ID, Kind: "error", Err: current.Err });
      return;
    }
    emitFake({ SessionID: current.ID, Kind: "data", Data: "echo:" + payload });
    current.Status = "stopped";
    emitFake({ SessionID: current.ID, Kind: "closed" });
  });
  return { ...sess };
}

function keepRunning(sess: Session, address: string): void {
  const timer = later(() => {
    const current = fake.sessions.find((s) => s.ID === sess.ID);
    if (!current || current.Status === "stopped") {
      return;
    }
    current.Status = "running";
    current.Address = address;
    emitFake({ SessionID: current.ID, Kind: "ready", Address: address, Data: address });
  });
  fake.serveStops.set(sess.ID, () => window.clearTimeout(timer));
}

async function fakeStartPortServe(keyName = ""): Promise<Session> {
  const sess = newSess("port_serve");
  const name = keyName.trim();
  if (name) {
    if ([...browserRooms.values()].some((room) => room.keyName === name)) {
      throw new Error("That key is already listening in a chat room.");
    }
    if ([...fake.portKeys.values()].some((used) => used === name)) {
      throw new Error("That key is already listening on a port serve.");
    }
  }
  const addr = name ? `tc:fake-port-key-${name}` : "tc:fake-port-" + sess.ID;
  if (name) {
    fake.portKeys.set(sess.ID, name);
  }
  fake.ports.set(sess.ID, addr);
  keepRunning(sess, addr);
  return { ...sess };
}

async function fakeStartForward(addr: string, mappings: PortMapping[], openBrowser = false): Promise<Session> {
  const sess = newSess("forward", addr);
  later(() => {
    const current = fake.sessions.find((s) => s.ID === sess.ID);
    if (!current) {
      return;
    }
    if (!addr.startsWith("tc:fake-port-")) {
      current.Status = "error";
      current.Err = "unknown fake serve";
      emitFake({ SessionID: current.ID, Kind: "error", Err: current.Err });
      return;
    }
    const port = mappings[0]?.LocalPort || 0;
    const listen = port ? `127.0.0.1:${port}` : "127.0.0.1:0";
    current.Status = "running";
    current.Address = openBrowser ? `http://${listen}/` : listen;
    emitFake({ SessionID: current.ID, Kind: "ready", Address: current.Address, Data: current.Address });
  });
  fake.serveStops.set(sess.ID, () => undefined);
  return { ...sess };
}

async function fakeStartBrowse(addr: string): Promise<Session> {
  const sess = newSess("browse", addr);
  later(() => {
    const current = fake.sessions.find((s) => s.ID === sess.ID);
    if (!current) {
      return;
    }
    if (!addr.startsWith("tc:fake-port-")) {
      current.Status = "error";
      current.Err = "unknown fake serve";
      emitFake({ SessionID: current.ID, Kind: "error", Err: current.Err });
      return;
    }
    const url = "http://127.0.0.1:18080/";
    current.Status = "running";
    current.Address = url;
    emitFake({ SessionID: current.ID, Kind: "ready", Address: url, Data: url });
  });
  fake.serveStops.set(sess.ID, () => undefined);
  return { ...sess };
}

async function fakeStartPing(addr: string): Promise<Session> {
  const sess = newSess("ping", addr);
  later(() => {
    const current = fake.sessions.find((s) => s.ID === sess.ID);
    if (!current) {
      return;
    }
    emitFake({ SessionID: current.ID, Kind: "data", Data: "pong in 12ms via DERP(nyc)" });
    emitFake({ SessionID: current.ID, Kind: "data", Data: "pong in 4ms via direct" });
    current.Status = "stopped";
    emitFake({ SessionID: current.ID, Kind: "closed" });
  });
  return { ...sess };
}

async function fakeStopSession(id: string): Promise<void> {
  const stop = fake.serveStops.get(id);
  if (stop) {
    stop();
    fake.serveStops.delete(id);
  }
  fake.portKeys.delete(id);
  fake.ports.delete(id);
  const current = fake.sessions.find((s) => s.ID === id);
  if (!current) {
    throw new Error("unknown session " + id);
  }
  current.Status = "stopped";
  emitFake({ SessionID: id, Kind: "closed" });
}

async function fakeListSessions(): Promise<Session[]> {
  return fake.sessions
    .slice()
    .sort((a, b) => {
      if (a.CreatedAt !== b.CreatedAt) {
        return a.CreatedAt < b.CreatedAt ? -1 : 1;
      }
      return a.ID < b.ID ? -1 : a.ID > b.ID ? 1 : 0;
    })
    .map((s) => ({ ...s }));
}

async function fakeParseAddr(raw: string): Promise<string> {
  if (!raw.trim()) {
    throw new Error("address is required");
  }
  return JSON.stringify({ fake: true, addr: raw.trim() });
}

async function fakeResolveAddr(raw: string): Promise<string> {
  if (!raw.trim()) {
    throw new Error("address is required");
  }
  return "tc:fake-resolved";
}

async function fakeListKeys(): Promise<KeyInfo[]> {
  return fake.keys
    .slice()
    .sort((a, b) => {
      if (a.Source !== b.Source) {
        return a.Source < b.Source ? -1 : 1;
      }
      return a.Name < b.Name ? -1 : a.Name > b.Name ? 1 : 0;
    })
    .map((k) => ({ ...k }));
}

async function fakeCreateKey(name: string, client: boolean, region: string): Promise<string> {
  if (!name.trim() || name.includes("/") || name.includes("..")) {
    throw new Error("invalid key name");
  }
  if (fake.keys.some((k) => k.Name === name)) {
    throw new Error("key already exists");
  }
  const address = client ? "nodekey:" + name : "tc:local-" + name;
  fake.keys.push({
    Name: name,
    Path: name + ".private.json",
    Client: client,
    Address: address,
    Source: "app",
    Region: region,
  });
  browserKeyJSON.set(
    name,
    JSON.stringify({ Name: name, Client: client, Region: region, Address: address, PrivateKey: { fake: name } }),
  );
  void region;
  return address;
}

async function fakeDeleteKey(name: string): Promise<void> {
  const idx = fake.keys.findIndex((k) => k.Name === name);
  if (idx < 0) {
    throw new Error("unknown key " + name);
  }
  fake.keys.splice(idx, 1);
}

async function fakeStartRecv(inboxDir: string): Promise<Session> {
  if (!inboxDir.trim()) {
    throw new Error("inbox directory is required");
  }
  const sess = newSess("recv");
  const addr = "tc:fake-recv-" + sess.ID;
  fake.files.set(sess.ID, addr);
  const timer = later(() => {
    const current = fake.sessions.find((s) => s.ID === sess.ID);
    if (!current || current.Status === "stopped") {
      return;
    }
    current.Status = "running";
    current.Address = addr;
    emitFake({ SessionID: current.ID, Kind: "ready", Address: addr });
    window.setTimeout(() => {
      const live = fake.sessions.find((s) => s.ID === sess.ID);
      if (!live || live.Status === "stopped") {
        return;
      }
      emitFake({ SessionID: live.ID, Kind: "data", Data: "received drop.txt" });
    }, 10);
  });
  fake.serveStops.set(sess.ID, () => window.clearTimeout(timer));
  return { ...sess };
}

async function fakeStartFilesServe(rootDir: string): Promise<Session> {
  if (!rootDir.trim()) {
    throw new Error("directory is required");
  }
  const sess = newSess("files_serve");
  const addr = "tc:fake-files-" + sess.ID;
  fake.files.set(sess.ID, addr);
  keepRunning(sess, addr);
  return { ...sess };
}

function knownFakeFiles(addr: string): boolean {
  return [...fake.files.values()].includes(addr);
}

async function fakeStartCopy(addr: string, localPaths: string[], remotePath: string): Promise<Session> {
  const sess = newSess("copy", addr);
  later(() => {
    const current = fake.sessions.find((s) => s.ID === sess.ID);
    if (!current) {
      return;
    }
    if (!knownFakeFiles(addr)) {
      current.Status = "error";
      current.Err = "unknown fake files serve";
      emitFake({ SessionID: current.ID, Kind: "error", Err: current.Err });
      return;
    }
    if (localPaths.length === 0) {
      current.Status = "error";
      current.Err = "at least one local path is required";
      emitFake({ SessionID: current.ID, Kind: "error", Err: current.Err });
      return;
    }
    current.Status = "running";
    emitFake({
      SessionID: current.ID,
      Kind: "data",
      Data: `copied ${localPaths.length}/${localPaths.length} to ${remotePath || "."}`,
    });
    current.Status = "stopped";
    emitFake({ SessionID: current.ID, Kind: "closed" });
  });
  return { ...sess };
}

async function fakeListRemote(addr: string): Promise<FileEntry[]> {
  if (!knownFakeFiles(addr)) {
    throw new Error("unknown fake files serve");
  }
  return [
    { Name: "hello.txt", IsDir: false, Size: 12, Mode: "-rw-r--r--", ModTime: "1970-01-01T00:00:00Z" },
    { Name: "photos", IsDir: true, Size: 0, Mode: "drwxr-xr-x", ModTime: "1970-01-01T00:00:00Z" },
  ];
}

async function fakeStartSSHServe(noAuth: boolean, authorizedKeys: string): Promise<Session> {
  if (!noAuth && !authorizedKeys.trim()) {
    throw new Error("authorized keys are required for keyed SSH (or use no-auth with confirmation)");
  }
  const sess = newSess("ssh_serve");
  sess.Dangerous = noAuth;
  upsertFake(sess);
  const addr = noAuth ? "tc:fake-noauth-ssh-" + sess.ID : "tc:fake-ssh-" + sess.ID;
  fake.peers.set(sess.ID, addr);
  keepRunning(sess, addr);
  return { ...sess };
}

async function fakeStartSSHClient(addr: string, command: string, user: string): Promise<Session> {
  const sess = newSess("ssh_client", addr);
  later(() => {
    const current = fake.sessions.find((s) => s.ID === sess.ID);
    if (!current) {
      return;
    }
    if (![...fake.peers.values()].includes(addr) || (!addr.startsWith("tc:fake-ssh-") && !addr.startsWith("tc:fake-noauth-ssh-"))) {
      current.Status = "error";
      current.Err = "unknown fake ssh serve";
      emitFake({ SessionID: current.ID, Kind: "error", Err: current.Err });
      return;
    }
    const cmd = command.trim() || "whoami";
    emitFake({ SessionID: current.ID, Kind: "data", Data: `ssh ${user || "tailcat"}@${addr}: ${cmd}` });
    current.Status = "stopped";
    emitFake({ SessionID: current.ID, Kind: "closed" });
  });
  return { ...sess };
}

async function fakeStartExitNode(): Promise<Session> {
  const sess = newSess("exit_node");
  const addr = "tc:fake-exit-" + sess.ID;
  fake.peers.set(sess.ID, addr);
  keepRunning(sess, addr);
  return { ...sess };
}

async function fakeStartSOCKS(addr: string, listen: string): Promise<Session> {
  const sess = newSess("socks", addr);
  later(() => {
    const current = fake.sessions.find((s) => s.ID === sess.ID);
    if (!current) {
      return;
    }
    if (
      ![...fake.peers.values()].includes(addr) &&
      !addr.startsWith("tc:fake-port-") &&
      !addr.startsWith("tc:fake-exit-")
    ) {
      current.Status = "error";
      current.Err = "unknown fake serve";
      emitFake({ SessionID: current.ID, Kind: "error", Err: current.Err });
      return;
    }
    current.Status = "running";
    current.Address = listen.trim() && !listen.endsWith(":0") ? `socks5h://${listen}` : "socks5h://127.0.0.1:1080";
    emitFake({ SessionID: current.ID, Kind: "ready", Address: current.Address, Data: current.Address });
  });
  fake.serveStops.set(sess.ID, () => undefined);
  return { ...sess };
}

async function fakeStartExec(command: string): Promise<Session> {
  if (!command.trim()) {
    throw new Error("command is required");
  }
  const sess = newSess("exec");
  const addr = "tc:fake-exec-" + sess.ID;
  fake.peers.set(sess.ID, addr);
  keepRunning(sess, addr);
  return { ...sess };
}

function asFileEntry(e: adapter.FileEntry): FileEntry {
  const mod =
    typeof e.ModTime === "string"
      ? e.ModTime
      : e.ModTime != null
        ? String(e.ModTime)
        : "";
  return {
    Name: e.Name,
    IsDir: Boolean(e.IsDir),
    Size: e.Size ?? 0,
    Mode: e.Mode ?? "",
    ModTime: mod,
  };
}

export async function startChatRoom(keyName = ""): Promise<Session> {
  if (hasWailsBindings()) {
    return asSession(await bindStartChatRoom(keyName));
  }
  return fakeStartChatRoom(keyName);
}

export async function connectChatPeer(roomID: string, addr: string): Promise<void> {
  if (hasWailsBindings()) {
    await bindConnectChatPeer(roomID, addr);
    return;
  }
  await fakeConnectChatPeer(roomID, addr);
}

function bytesToBase64(bytes: Uint8Array): string {
  let binary = "";
  const chunk = 0x8000;
  for (let i = 0; i < bytes.length; i += chunk) {
    binary += String.fromCharCode(...bytes.subarray(i, i + chunk));
  }
  return btoa(binary);
}

export async function sendChatVoice(
  roomID: string,
  mime: string,
  durationSec: number,
  audio: Uint8Array,
  burn = false,
  ttlSec = 0,
): Promise<void> {
  if (hasWailsBindings()) {
    await bindSendChatVoice(roomID, mime, durationSec, bytesToBase64(audio), burn, ttlSec);
    return;
  }
  await requireRoom(roomID).hub.sendVoice(mime, durationSec, audio, burn, ttlSec);
}

export async function decodeChatVoice(mime: string, audioBase64: string): Promise<string> {
  if (hasWailsBindings()) {
    return (await bindDecodeChatVoice(mime, audioBase64)) ?? "";
  }
  if (mime.includes("wav")) {
    return audioBase64;
  }
  throw new Error("Cannot play this voice message.");
}

export async function sendChatSignal(roomID: string, metaJSON: string): Promise<void> {
  if (hasWailsBindings()) {
    await bindSendChatSignal(roomID, metaJSON);
    return;
  }
  requireRoom(roomID).hub.sendSignal(metaJSON);
}

// recordChatCall adds this side's call record to the room transcript. Local only.
export async function recordChatCall(
  roomID: string,
  record: { mode: string; outcome: string; outgoing: boolean; durationSec: number },
): Promise<void> {
  if (hasWailsBindings()) {
    await bindRecordChatCall(roomID, record.mode, record.outcome, record.outgoing, record.durationSec);
    return;
  }
  requireRoom(roomID).hub.recordCall(record.mode, record.outcome, record.outgoing, record.durationSec);
}

export async function sendChatText(roomID: string, body: string, burn = false, ttlSec = 0): Promise<void> {
  if (hasWailsBindings()) {
    await bindSendChatText(roomID, body, burn, ttlSec);
    return;
  }
  await requireRoom(roomID).hub.sendText(body, burn, ttlSec);
}

export async function sendChatFile(roomID: string, path: string, burn = false, ttlSec = 0): Promise<string> {
  if (hasWailsBindings()) {
    return (await bindSendChatFile(roomID, path, burn, ttlSec)) ?? "";
  }
  throw new Error("file picker requires a running window");
}

export async function captureDesk(maxW: number, maxH: number): Promise<string> {
  if (!hasWailsBindings() || typeof goWindow().go?.main?.App?.CaptureDesk !== "function") {
    throw new Error("Screen sharing is unavailable on this system.");
  }
  return (await bindCaptureDesk(maxW, maxH)) ?? "";
}

export async function sendChatFileBytes(roomID: string, file: File, burn = false, ttlSec = 0): Promise<string> {
  const bytes = new Uint8Array(await file.arrayBuffer());
  if (hasWailsBindings()) {
    const name = file.name || "clipboard";
    const mime = file.type || "application/octet-stream";
    return (await bindSendChatFileBytes(roomID, name, mime, bytesToBase64(bytes), burn, ttlSec)) ?? "";
  }
  return requireRoom(roomID).hub.sendFile({ name: file.name, mime: file.type || "application/octet-stream", bytes }, burn, ttlSec);
}

export async function discardChatMessage(roomID: string, id: string): Promise<void> {
  if (hasWailsBindings()) {
    await bindDiscardChatMessage(roomID, id);
    return;
  }
  requireRoom(roomID).hub.discard(id);
}

export async function resendChatFile(roomID: string, id: string): Promise<void> {
  if (hasWailsBindings()) {
    await bindResendChatFile(roomID, id);
    return;
  }
  await requireRoom(roomID).hub.resend(id);
}

export async function saveChatFile(roomID: string, id: string): Promise<void> {
  if (hasWailsBindings()) {
    await bindSaveChatFile(roomID, id);
  }
}

export async function restartChatRoom(roomID: string, keyName: string): Promise<Session> {
  if (hasWailsBindings()) {
    return asSession(await bindRestartChatRoom(roomID, keyName));
  }
  return fakeRestartChatRoom(roomID, keyName);
}

export async function setChatRelay(roomID: string, token: string): Promise<Session> {
  if (hasWailsBindings()) {
    return asSession(await bindSetChatRelay(roomID, token));
  }
  const current = browserRooms.get(roomID);
  if (!current) {
    throw new Error("Unknown room.");
  }
  void token;
  return fakeRestartChatRoom(roomID, current.keyName);
}

export async function stopChatRoom(roomID: string): Promise<void> {
  if (hasWailsBindings()) {
    await bindStopChatRoom(roomID);
    return;
  }
  await fakeStopChatRoom(roomID);
}

export function emitBrowserEvent(ev: TailcatEvent): void {
  emitFake(ev);
}

export function resetBrowserRooms(): void {
  for (const [id, room] of browserRooms) {
    room.stopListen();
    room.hub.stop();
    fake.serveStops.delete(id);
  }
  browserRooms.clear();
  fake.sessions = fake.sessions.filter((item) => item.Kind !== "chat");
}

export async function startPipeServe(): Promise<Session> {
  if (hasWailsBindings()) {
    return asSession(await bindStartPipeServe());
  }
  return fakeStartPipeServe();
}

export async function dialPipe(addr: string, payload: string): Promise<Session> {
  if (hasWailsBindings()) {
    return asSession(await bindDialPipe(addr, payload));
  }
  return fakeDialPipe(addr, payload);
}

export async function startPortServe(mappings: PortMapping[], keyName = ""): Promise<Session> {
  if (hasWailsBindings()) {
    return asSession(await bindStartPortServe(mappings.map(toMapping), keyName));
  }
  return fakeStartPortServe(keyName);
}

export async function startForward(addr: string, mappings: PortMapping[], openBrowser = false): Promise<Session> {
  if (hasWailsBindings()) {
    return asSession(await bindStartForward(addr, mappings.map(toMapping), openBrowser));
  }
  return fakeStartForward(addr, mappings, openBrowser);
}

export async function startBrowse(addr: string): Promise<Session> {
  if (hasWailsBindings()) {
    return asSession(await bindStartBrowse(addr));
  }
  return fakeStartBrowse(addr);
}

export async function startPing(addr: string, untilDirect: boolean): Promise<Session> {
  if (hasWailsBindings()) {
    return asSession(await bindStartPing(addr, untilDirect));
  }
  return fakeStartPing(addr);
}

export async function parseAddr(raw: string): Promise<string> {
  if (hasWailsBindings()) {
    return bindParseAddr(raw);
  }
  return fakeParseAddr(raw);
}

export async function resolveAddr(raw: string): Promise<string> {
  if (hasWailsBindings()) {
    return bindResolveAddr(raw);
  }
  return fakeResolveAddr(raw);
}

export async function listKeys(): Promise<KeyInfo[]> {
  if (hasWailsBindings()) {
    const list = await bindListKeys();
    return (list ?? []).map(asKey);
  }
  return fakeListKeys();
}

export async function createKey(name: string, client: boolean, region: string): Promise<string> {
  if (hasWailsBindings()) {
    return bindCreateKey(name, client, region);
  }
  return fakeCreateKey(name, client, region);
}

export async function renameKey(oldName: string, newName: string): Promise<void> {
  if (hasWailsBindings()) {
    await bindRenameKey(oldName, newName);
    return;
  }
  const key = fake.keys.find((item) => item.Name === oldName);
  if (!key || key.Source === "cli") {
    throw new Error("key not found");
  }
  const next = newName.trim();
  if (!next || next.includes("/") || next.includes("..")) {
    throw new Error("invalid key name");
  }
  if (fake.keys.some((item) => item.Name === next)) {
    throw new Error("key already exists");
  }
  key.Name = next;
  key.Path = next + ".private.json";
}

export async function deleteKey(name: string): Promise<void> {
  if (hasWailsBindings()) {
    await bindDeleteKey(name);
    return;
  }
  await fakeDeleteKey(name);
}

let fakeSettings: NetworkSettings = { Region: "", DERPMapURL: "" };
const ROOM_CAP = 8;
type BrowserRoom = {
  session: Session;
  hub: ReturnType<typeof createBrowserHub>;
  stopListen: () => void;
  keyName: string;
};
const browserRooms = new Map<string, BrowserRoom>();
const browserKeyJSON = new Map<string, string>();

function requireRoom(roomID: string): BrowserRoom {
  const room = browserRooms.get(roomID);
  if (!room) {
    throw new Error("Unknown room.");
  }
  return room;
}

function emitBrowser(ev: { Kind: string; Data?: string; Address?: string; SessionID: string }): void {
  emitFake({ SessionID: ev.SessionID, Kind: ev.Kind, Address: ev.Address, Data: ev.Data });
}

function listenRoom(entry: BrowserRoom): void {
  entry.stopListen();
  const off = entry.hub.onEvent((ev) => {
    if (ev.Kind === "room-ready" && ev.Address && ev.SessionID === entry.session.ID) {
      entry.session.Status = "running";
      entry.session.Address = ev.Address;
    }
    emitBrowser(ev);
  });
  entry.stopListen = off;
  fake.serveStops.set(entry.session.ID, () => {
    off();
    entry.hub.stop();
    browserRooms.delete(entry.session.ID);
  });
}

async function fakeStartChatRoom(keyName: string): Promise<Session> {
  const name = keyName.trim();
  if (browserRooms.size >= ROOM_CAP) {
    throw new Error("You can keep 8 rooms open. Close one to start another.");
  }
  if (name && [...browserRooms.values()].some((room) => room.keyName === name)) {
    throw new Error("That key is already listening in another room.");
  }
  if (name && [...fake.portKeys.values()].some((used) => used === name)) {
    throw new Error("That key is already listening on a port serve.");
  }
  const material = name ? (browserKeyJSON.get(name) ?? "") : "";
  if (name && !material) {
    throw new Error("saved key is not a Tailcat private key");
  }
  const sess = newSess("chat");
  const entry: BrowserRoom = { session: sess, hub: createBrowserHub(), stopListen: () => undefined, keyName: name };
  browserRooms.set(sess.ID, entry);
  listenRoom(entry);
  await entry.hub.start(sess.ID, material);
  return { ...entry.session };
}

async function fakeConnectChatPeer(roomID: string, addr: string): Promise<void> {
  await requireRoom(roomID).hub.connect(addr);
}

async function fakeRestartChatRoom(roomID: string, keyName: string): Promise<Session> {
  const current = browserRooms.get(roomID);
  if (!current) {
    throw new Error("Unknown room.");
  }
  const name = keyName.trim();
  if (name && [...browserRooms.values()].some((room) => room !== current && room.keyName === name)) {
    throw new Error("That key is already listening in another room.");
  }
  if (name && [...fake.portKeys.values()].some((used) => used === name)) {
    throw new Error("That key is already listening on a port serve.");
  }
  const material = name ? (browserKeyJSON.get(name) ?? "") : "";
  if (name && !material) {
    throw new Error("saved key is not a Tailcat private key");
  }
  current.stopListen();
  fake.serveStops.delete(roomID);
  browserRooms.delete(roomID);
  fake.sessions = fake.sessions.filter((item) => item.ID !== roomID);
  const sess = newSess("chat");
  current.session = sess;
  current.keyName = name;
  browserRooms.set(sess.ID, current);
  listenRoom(current);
  await current.hub.restart(sess.ID, material);
  return { ...current.session };
}

async function fakeStopChatRoom(roomID: string): Promise<void> {
  const entry = browserRooms.get(roomID);
  if (!entry) {
    throw new Error("Unknown room.");
  }
  entry.stopListen();
  entry.hub.stop();
  browserRooms.delete(roomID);
  fake.serveStops.delete(roomID);
  fake.sessions = fake.sessions.filter((item) => item.ID !== roomID);
}

export async function getNetworkSettings(): Promise<NetworkSettings> {
  if (hasWailsBindings()) {
    const s = await bindGetNetworkSettings();
    return { Region: s.region ?? "", DERPMapURL: s.derpMapUrl ?? "" };
  }
  return { ...fakeSettings };
}

export async function setNetworkSettings(region: string, derpMapURL: string): Promise<void> {
  if (hasWailsBindings()) {
    await bindSetNetworkSettings(region, derpMapURL);
    return;
  }
  fakeSettings = { Region: region, DERPMapURL: derpMapURL };
}

export async function startRecv(inboxDir: string, acceptDirs: boolean): Promise<Session> {
  if (hasWailsBindings()) {
    return asSession(await bindStartRecv(inboxDir, acceptDirs));
  }
  return fakeStartRecv(inboxDir);
}

export async function startCopy(addr: string, localPaths: string[], remotePath: string): Promise<Session> {
  if (hasWailsBindings()) {
    return asSession(await bindStartCopy(addr, localPaths, remotePath));
  }
  return fakeStartCopy(addr, localPaths, remotePath);
}

export async function startFilesServe(rootDir: string, mode: string): Promise<Session> {
  if (hasWailsBindings()) {
    return asSession(await bindStartFilesServe(rootDir, mode));
  }
  return fakeStartFilesServe(rootDir);
}

export async function listRemote(addr: string, path: string): Promise<FileEntry[]> {
  if (hasWailsBindings()) {
    const list = await bindListRemote(addr, path);
    return (list ?? []).map(asFileEntry);
  }
  return fakeListRemote(addr);
}

export async function startSSHServe(noAuth: boolean, authorizedKeys: string, confirmDangerous: boolean): Promise<Session> {
  if (hasWailsBindings()) {
    return asSession(await bindStartSSHServe(noAuth, authorizedKeys, confirmDangerous));
  }
  if (noAuth && !confirmDangerous) {
    throw new Error("no-auth SSH requires explicit confirmation: anyone with the address gets a shell");
  }
  return fakeStartSSHServe(noAuth, authorizedKeys);
}

export async function startSSHClient(addr: string, command: string, user: string, identity: string): Promise<Session> {
  if (hasWailsBindings()) {
    return asSession(await bindStartSSHClient(addr, command, user, identity));
  }
  return fakeStartSSHClient(addr, command, user);
}

export type SSHPeer = {
  Name: string;
  Address: string;
};

export type SSHDeskState = {
  Enabled: boolean;
  AllowAny: boolean;
  Address: string;
  SessionID: string;
  Peers: SSHPeer[];
  RoomPeers: string[];
  Status: string;
  Err: string;
};

export function emptySSHDesk(): SSHDeskState {
  return {
    Enabled: false,
    AllowAny: false,
    Address: "",
    SessionID: "",
    Peers: [],
    RoomPeers: [],
    Status: "",
    Err: "",
  };
}

const fakeSSHIdentity = "desk";
let fakeSSH: SSHDeskState = emptySSHDesk();

function cloneSSH(state: SSHDeskState = fakeSSH): SSHDeskState {
  return {
    ...state,
    Peers: state.Peers.map((peer) => ({ ...peer })),
    RoomPeers: [...state.RoomPeers],
  };
}

function asSSHDesk(raw: unknown): SSHDeskState {
  const rec = (raw ?? {}) as Record<string, unknown>;
  const peersRaw = rec.Peers ?? rec.peers;
  const roomsRaw = rec.RoomPeers ?? rec.roomPeers;
  const peers = Array.isArray(peersRaw)
    ? peersRaw.map((item) => {
        const peer = (item ?? {}) as Record<string, unknown>;
        return {
          Name: String(peer.Name ?? peer.name ?? ""),
          Address: String(peer.Address ?? peer.address ?? ""),
        };
      })
    : [];
  const rooms = Array.isArray(roomsRaw) ? roomsRaw.map((item) => String(item)) : [];
  return {
    Enabled: Boolean(rec.Enabled ?? rec.enabled),
    AllowAny: Boolean(rec.AllowAny ?? rec.allowAny),
    Address: String(rec.Address ?? rec.address ?? ""),
    SessionID: String(rec.SessionID ?? rec.sessionID ?? ""),
    Peers: peers,
    RoomPeers: rooms,
    Status: String(rec.Status ?? rec.status ?? ""),
    Err: String(rec.Err ?? rec.err ?? ""),
  };
}

function fakeSSHAddress(): string {
  return "tc:fake-noauth-ssh-desk-" + fakeSSHIdentity;
}

function fakeNodeKey(addr: string): string {
  const raw = addr.trim();
  if (raw.startsWith("nodekey:") && raw.length > "nodekey:".length) {
    return raw;
  }
  if (raw.startsWith("tc:")) {
    return "nodekey:" + raw;
  }
  throw new Error("invalid tailcat address");
}

function syncFakeSSHSession(): void {
  if (fakeSSH.SessionID) {
    const current = fake.sessions.find((item) => item.ID === fakeSSH.SessionID);
    if (current && current.Status !== "stopped") {
      current.Status = "stopped";
    }
  }
  fakeSSH.SessionID = "";
  fakeSSH.Status = "";
  fakeSSH.Err = "";
  if (!fakeSSH.Enabled) {
    fakeSSH.Address = "";
    return;
  }
  const sess = newSess("ssh_serve");
  sess.Status = "running";
  sess.Address = fakeSSHAddress();
  sess.Dangerous = fakeSSH.AllowAny;
  fake.peers.set(sess.ID, sess.Address);
  upsertFake(sess);
  fakeSSH.SessionID = sess.ID;
  fakeSSH.Address = sess.Address;
  fakeSSH.Status = "running";
}

export async function getSSHDesk(): Promise<SSHDeskState> {
  if (hasWailsBindings()) {
    return asSSHDesk(await bindGetSSHDesk());
  }
  return cloneSSH();
}

export async function setSSHEnabled(enabled: boolean): Promise<SSHDeskState> {
  if (hasWailsBindings()) {
    return asSSHDesk(await bindSetSSHEnabled(enabled));
  }
  fakeSSH.Enabled = enabled;
  syncFakeSSHSession();
  return cloneSSH();
}

export async function setSSHAllowAny(allowAny: boolean, confirm: boolean): Promise<SSHDeskState> {
  if (hasWailsBindings()) {
    return asSSHDesk(await bindSetSSHAllowAny(allowAny, confirm));
  }
  if (allowAny && !confirm) {
    throw new Error("allow any SSH requires explicit confirmation: anyone with the address gets a shell");
  }
  fakeSSH.AllowAny = allowAny;
  if (fakeSSH.Enabled) {
    syncFakeSSHSession();
  }
  return cloneSSH();
}

export async function saveSSHPeer(name: string, address: string): Promise<SSHDeskState> {
  if (hasWailsBindings()) {
    return asSSHDesk(await bindSaveSSHPeer(name, address));
  }
  const addr = address.trim();
  fakeNodeKey(addr);
  const existing = fakeSSH.Peers.find((peer) => peer.Address === addr);
  if (existing) {
    existing.Name = name.trim();
  } else {
    fakeSSH.Peers.push({ Name: name.trim(), Address: addr });
  }
  if (fakeSSH.Enabled && !fakeSSH.AllowAny) {
    syncFakeSSHSession();
  }
  return cloneSSH();
}

export async function removeSSHPeer(address: string): Promise<SSHDeskState> {
  if (hasWailsBindings()) {
    return asSSHDesk(await bindRemoveSSHPeer(address));
  }
  fakeSSH.Peers = fakeSSH.Peers.filter((peer) => peer.Address !== address.trim());
  if (fakeSSH.Enabled && !fakeSSH.AllowAny) {
    syncFakeSSHSession();
  }
  return cloneSSH();
}

export async function openSSHShell(addr: string, systemTerminal: boolean): Promise<Session> {
  if (hasWailsBindings()) {
    return asSession(await bindOpenSSHShell(addr, systemTerminal));
  }
  const address = addr.trim();
  fakeNodeKey(address);
  if (!fakeSSH.Peers.some((peer) => peer.Address === address)) {
    fakeSSH.Peers.push({ Name: "", Address: address });
    if (fakeSSH.Enabled && !fakeSSH.AllowAny) {
      syncFakeSSHSession();
    }
  }
  const sess = newSess("ssh_client", address);
  const allow = new Set(fakeSSH.Peers.map((peer) => fakeNodeKey(peer.Address)));
  const desk = fakeSSH.Address || fakeSSHAddress();
  if (fakeSSH.Enabled && !fakeSSH.AllowAny && address === desk && !allow.has("nodekey:fake-self")) {
    sess.Status = "error";
    sess.Err = "peer is not on the SSH allowlist";
    upsertFake(sess);
    return sess;
  }
  sess.Status = "running";
  if (!systemTerminal) {
    sess.Progress = "connected\r\n";
  }
  upsertFake(sess);
  return sess;
}

export async function writeSSHShell(sessionID: string, data: string): Promise<void> {
  if (hasWailsBindings()) {
    await bindWriteSSHShell(sessionID, data);
    return;
  }
  emitFake({ SessionID: sessionID, Kind: "data", Data: data });
}

export async function startSOCKS(addr: string, listen: string): Promise<Session> {
  if (hasWailsBindings()) {
    return asSession(await bindStartSOCKS(addr, listen));
  }
  return fakeStartSOCKS(addr, listen);
}

export async function startExitNode(): Promise<Session> {
  if (hasWailsBindings()) {
    return asSession(await bindStartExitNode());
  }
  return fakeStartExitNode();
}

export async function startExec(command: string): Promise<Session> {
  if (hasWailsBindings()) {
    return asSession(await bindStartExec(command));
  }
  return fakeStartExec(command);
}

export async function selectDirectory(title: string): Promise<string> {
  if (hasWailsBindings()) {
    return bindSelectDirectory(title);
  }
  throw new Error("directory picker requires a running window");
}

export async function selectFiles(title: string): Promise<string[]> {
  if (hasWailsBindings()) {
    const list = await bindSelectFiles(title);
    return list ?? [];
  }
  throw new Error("file picker requires a running window");
}

export async function stopSession(id: string): Promise<void> {
  if (hasWailsBindings()) {
    await bindStopSession(id);
    return;
  }
  await fakeStopSession(id);
}

export async function listSessions(): Promise<Session[]> {
  if (hasWailsBindings()) {
    const list = await bindListSessions();
    return (list ?? []).map(asSession);
  }
  return fakeListSessions();
}

export async function tailcatVersion(): Promise<string> {
  if (hasWailsBindings()) {
    return bindTailcatVersion();
  }
  return "fake";
}

function asClientInfo(info: main.ClientInfo): ClientInfo {
  return {
    StartedAt: info.StartedAt ?? "",
    AppVersion: info.AppVersion ?? "",
    TailcatVersion: info.TailcatVersion ?? "",
    LastUpdateCheck: info.LastUpdateCheck ?? "",
  };
}

export function normalizeUpdateStatus(source: Partial<UpdateStatus> | null | undefined): UpdateStatus {
  const status = source ?? {};
  return {
    CurrentVersion: status.CurrentVersion ?? "",
    LatestVersion: status.LatestVersion ?? "",
    LatestTag: status.LatestTag ?? "",
    UpdateAvailable: Boolean(status.UpdateAvailable),
    Notes: status.Notes ?? "",
    ReleaseURL: status.ReleaseURL ?? "",
    AssetName: status.AssetName ?? "",
    DownloadURL: status.DownloadURL ?? "",
    LastChecked: status.LastChecked ?? "",
    Status: status.Status ?? "",
    Error: status.Error ?? "",
    DownloadedPath: status.DownloadedPath ?? "",
    ProgressPercent: Number(status.ProgressPercent ?? 0),
    Platform: status.Platform ?? "",
  };
}

function publishUpdate(status: UpdateStatus): void {
  fake.update = status;
  fake.lastUpdateCheck = status.LastChecked;
  for (const listener of [...fake.updateListeners]) {
    listener(status);
  }
}

function asSystemInfo(info: main.SystemInfo): SystemInfo {
  return {
    OSVersion: info.OSVersion ?? "",
    LaunchAtLogin: Boolean(info.LaunchAtLogin),
    LaunchAtLoginSupported: Boolean(info.LaunchAtLoginSupported),
    ReceiveBetaUpdates: Boolean(info.ReceiveBetaUpdates),
    NetworkOnline: Boolean(info.NetworkOnline),
    NetworkSummary: info.NetworkSummary ?? "",
  };
}

function fakeClientInfo(): ClientInfo {
  return {
    StartedAt: fake.startedAt,
    AppVersion: "0.1.0-dev",
    TailcatVersion: "v0.8.0",
    LastUpdateCheck: fake.lastUpdateCheck,
  };
}

function fakeSystemInfo(): SystemInfo {
  const online = typeof navigator !== "undefined" ? navigator.onLine : true;
  return {
    OSVersion: typeof navigator !== "undefined" ? navigator.platform || "browser" : "browser",
    LaunchAtLogin: fake.launchAtLogin,
    LaunchAtLoginSupported: false,
    ReceiveBetaUpdates: fake.receiveBetaUpdates,
    NetworkOnline: online,
    NetworkSummary: online ? "browser" : "offline",
  };
}

export async function getClientInfo(): Promise<ClientInfo> {
  if (hasWailsBindings()) {
    return asClientInfo(await bindGetClientInfo());
  }
  return fakeClientInfo();
}

export async function getSystemInfo(): Promise<SystemInfo> {
  if (hasWailsBindings()) {
    return asSystemInfo(await bindGetSystemInfo());
  }
  return fakeSystemInfo();
}

export async function recordUpdateCheck(): Promise<ClientInfo> {
  await checkForUpdate();
  return getClientInfo();
}

export async function getUpdateStatus(): Promise<UpdateStatus> {
  if (hasWailsBindings()) {
    return normalizeUpdateStatus(await bindGetUpdateStatus());
  }
  return normalizeUpdateStatus(fake.update);
}

export async function checkForUpdate(): Promise<UpdateStatus> {
  if (hasWailsBindings()) {
    return normalizeUpdateStatus(await bindCheckForUpdate());
  }
  fake.updateChecks += 1;
  // The browser preview has no Go checker. Keep whatever status a test
  // already published, and only move the last-checked clock.
  const next = normalizeUpdateStatus({
    ...fake.update,
    LastChecked: new Date().toISOString(),
  });
  publishUpdate(next);
  return next;
}

export async function downloadUpdate(): Promise<UpdateStatus> {
  if (hasWailsBindings()) {
    return normalizeUpdateStatus(await bindDownloadUpdate());
  }
  if (fake.update.Status === "downloading" && fake.updateDownload) {
    return fake.updateDownload;
  }
  if (!fake.update.UpdateAvailable || !fake.update.DownloadURL) {
    throw new Error("no update to download");
  }
  const name = fake.update.AssetName || "tailcat-box.zip";
  const started = normalizeUpdateStatus({
    ...fake.update,
    Status: "downloading",
    DownloadedPath: "",
    ProgressPercent: 0,
    Error: "",
    UpdateAvailable: true,
  });
  publishUpdate(started);
  emitFakeProgress(0, 4);

  if (fake.updateDownloadTimer) {
    clearInterval(fake.updateDownloadTimer);
    fake.updateDownloadTimer = null;
  }

  fake.updateDownload = new Promise<UpdateStatus>((resolve) => {
    let step = 0;
    const total = 4;
    fake.updateDownloadTimer = setInterval(() => {
      step += 1;
      const percent = Math.min(100, Math.round((step / total) * 100));
      const mid = normalizeUpdateStatus({
        ...fake.update,
        Status: "downloading",
        DownloadedPath: "",
        ProgressPercent: percent,
        Error: "",
        UpdateAvailable: true,
      });
      publishUpdate(mid);
      emitFakeProgress(step, total);
      if (step < total) {
        return;
      }
      if (fake.updateDownloadTimer) {
        clearInterval(fake.updateDownloadTimer);
        fake.updateDownloadTimer = null;
      }
      const next = normalizeUpdateStatus({
        ...fake.update,
        Status: "downloaded",
        DownloadedPath: `Downloads/${name}`,
        ProgressPercent: 100,
        Error: "",
        UpdateAvailable: true,
      });
      publishUpdate(next);
      fake.updateDownload = null;
      resolve(next);
    }, 40);
  });
  return fake.updateDownload;
}

function emitFakeProgress(received: number, total: number): void {
  const percent = total > 0 ? Math.min(100, Math.round((received / total) * 100)) : 0;
  for (const listener of [...fake.progressListeners]) {
    listener({ Received: received, Total: total, Percent: percent });
  }
}

export async function revealDownloadedUpdate(): Promise<void> {
  if (hasWailsBindings()) {
    await bindRevealDownloadedUpdate();
    return;
  }
  if (!fake.update.DownloadedPath) {
    throw new Error("no downloaded update");
  }
}

export async function revealPath(path: string): Promise<void> {
  const trimmed = path.trim();
  if (!trimmed) {
    throw new Error("empty path");
  }
  if (hasWailsBindings()) {
    await bindRevealPath(trimmed);
  }
}

export function openReleasePage(url: string): void {
  // GitHub html_url may use Tailcat-Box (canonical) or tailcat-box.
  if (!/^https:\/\/github\.com\/mushroom11s\/tailcat-box\//i.test(url.trim())) {
    return;
  }
  openHttpURL(url);
}

export function openHttpURL(url: string): void {
  const trimmed = url.trim();
  if (!/^https?:\/\//i.test(trimmed)) {
    return;
  }
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return;
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    return;
  }
  const safe = parsed.href;
  if (hasWailsBindings() && goWindow().runtime) {
    BrowserOpenURL(safe);
    return;
  }
  if (typeof window !== "undefined") {
    window.open(safe, "_blank", "noopener,noreferrer");
  }
}

export function onUpdateStatus(callback: (status: UpdateStatus) => void): () => void {
  if (hasWailsBindings() && goWindow().runtime) {
    return EventsOn(UPDATE_EVENT, (status: UpdateStatus) => {
      callback(normalizeUpdateStatus(status));
    });
  }
  fake.updateListeners.push(callback);
  return () => {
    fake.updateListeners = fake.updateListeners.filter((listener) => listener !== callback);
  };
}

export function onUpdateProgress(callback: (progress: UpdateProgress) => void): () => void {
  if (hasWailsBindings() && goWindow().runtime) {
    return EventsOn(UPDATE_PROGRESS_EVENT, (progress: UpdateProgress) => {
      callback({
        Received: Number(progress?.Received ?? 0),
        Total: Number(progress?.Total ?? 0),
        Percent: Number(progress?.Percent ?? 0),
      });
    });
  }
  fake.progressListeners.push(callback);
  return () => {
    fake.progressListeners = fake.progressListeners.filter((listener) => listener !== callback);
  };
}

export function emitUpdateStatus(status: UpdateStatus): void {
  publishUpdate(normalizeUpdateStatus(status));
}

export function updateCheckCount(): number {
  return fake.updateChecks;
}

export function resetFakeUpdateState(): void {
  if (fake.updateDownloadTimer) {
    clearInterval(fake.updateDownloadTimer);
    fake.updateDownloadTimer = null;
  }
  fake.updateDownload = null;
  fake.update = emptyUpdateStatus();
  fake.updateChecks = 0;
  fake.updateListeners = [];
  fake.progressListeners = [];
  fake.lastUpdateCheck = "";
}

export async function setUILocale(locale: string): Promise<void> {
  if (hasWailsBindings()) {
    await bindSetUILocale(locale);
  }
}

let trayUnread = false;

// setTrayUnread tells the native tray cat to show or hide the red mark.
export async function setTrayUnread(unread: boolean): Promise<void> {
  trayUnread = unread;
  if (hasWailsBindings()) {
    await bindSetTrayUnread(unread);
  }
}

export function trayUnreadForTests(): boolean {
  return trayUnread;
}

export function resetTrayUnreadForTests(): void {
  trayUnread = false;
}

export async function setLaunchAtLogin(enabled: boolean): Promise<SystemInfo> {
  if (hasWailsBindings()) {
    return asSystemInfo(await bindSetLaunchAtLogin(enabled));
  }
  fake.launchAtLogin = enabled;
  return fakeSystemInfo();
}

export async function setReceiveBetaUpdates(enabled: boolean): Promise<SystemInfo> {
  if (hasWailsBindings()) {
    return asSystemInfo(await bindSetReceiveBetaUpdates(enabled));
  }
  fake.receiveBetaUpdates = enabled;
  return fakeSystemInfo();
}


const MIAO_CHUNK_STREAMS_KEY = "tailcat-miao-chunk-streams";

function clampChunkStreams(n: number): number {
  if (!Number.isFinite(n)) {
    return 4;
  }
  const v = Math.trunc(n);
  if (v < 1) {
    return 1;
  }
  if (v > 16) {
    return 16;
  }
  return v;
}

function readBrowserChunkStreams(): number {
  try {
    const raw = localStorage.getItem(MIAO_CHUNK_STREAMS_KEY);
    if (raw == null || raw === "") {
      return fake.miaoChunkStreams;
    }
    return clampChunkStreams(Number(raw));
  } catch {
    return fake.miaoChunkStreams;
  }
}

function writeBrowserChunkStreams(n: number): number {
  const v = clampChunkStreams(n);
  fake.miaoChunkStreams = v;
  try {
    localStorage.setItem(MIAO_CHUNK_STREAMS_KEY, String(v));
  } catch {
    // ignore
  }
  return v;
}

export async function getMiaoChunkStreams(): Promise<number> {
  if (hasWailsBindings()) {
    return clampChunkStreams(Number(await bindGetMiaoChunkStreams()));
  }
  return readBrowserChunkStreams();
}

export async function setMiaoChunkStreams(n: number): Promise<number> {
  if (hasWailsBindings()) {
    return clampChunkStreams(Number(await bindSetMiaoChunkStreams(n)));
  }
  return writeBrowserChunkStreams(n);
}

export async function startMiaoShare(
  files: MiaoFileInput[],
  ttlDays: number,
  forever: boolean,
  maxDownloads: number,
): Promise<MiaoShare> {
  const raw = hasWailsBindings()
    ? await bindStartMiaoShare(files, ttlDays, forever, maxDownloads)
    : await browserStartMiao(files, ttlDays, forever, maxDownloads);
  const share = parseShare(raw);
  if (!share) {
    throw new Error("Choose at least one file.");
  }
  return share;
}

export async function endMiaoShare(id: string): Promise<void> {
  if (hasWailsBindings()) {
    await bindEndMiaoShare(id);
    return;
  }
  browserEndMiao(id);
}

export async function miaoShareStatus(): Promise<MiaoShare[]> {
  const raw = hasWailsBindings() ? await bindMiaoShareStatus() : browserListMiao();
  return sharesFrom(raw);
}

export async function miaoRestoreNotes(): Promise<string[]> {
  if (!hasWailsBindings()) {
    return [];
  }
  const app = goWindow().go?.main?.App as { MiaoRestoreNotes?: () => Promise<unknown> } | undefined;
  if (typeof app?.MiaoRestoreNotes !== "function") {
    return [];
  }
  const raw = await app.MiaoRestoreNotes();
  if (!Array.isArray(raw)) {
    return [];
  }
  return raw.filter((item): item is string => typeof item === "string" && item.trim() !== "");
}

export async function joinMiaoShare(payload: string, destDir: string): Promise<MiaoReceipt> {
  if (hasWailsBindings()) {
    return (await bindJoinMiaoShare(payload, destDir)) as MiaoReceipt;
  }
  return browserJoinMiao(payload);
}

export async function startMiaoReceive(payload: string, destDir: string): Promise<ReceiveJob> {
  const raw = hasWailsBindings() ? await bindStartMiaoReceive(payload, destDir) : browserStartReceive(payload, destDir);
  const job = parseReceiveJob(raw);
  if (!job) {
    throw new Error("Unknown download.");
  }
  return job;
}

export async function cancelMiaoReceive(id: string): Promise<void> {
  if (hasWailsBindings()) {
    await bindCancelMiaoReceive(id);
    return;
  }
  browserCancelReceive(id);
}

export async function setMiaoReceiveDest(id: string, destDir: string): Promise<void> {
  if (hasWailsBindings()) {
    await bindSetMiaoReceiveDest(id, destDir);
    return;
  }
  browserSetReceiveDest(id, destDir);
}

export async function listMiaoReceives(): Promise<ReceiveJob[]> {
  const raw = hasWailsBindings() ? await bindListMiaoReceives() : browserListReceives();
  if (!Array.isArray(raw)) {
    return [];
  }
  const jobs: ReceiveJob[] = [];
  for (const item of raw) {
    const job = parseReceiveJob(item);
    if (job) {
      jobs.push(job);
    }
  }
  return jobs;
}

function sharesFrom(raw: unknown): MiaoShare[] {
  if (!Array.isArray(raw)) {
    return [];
  }
  const shares: MiaoShare[] = [];
  for (const item of raw) {
    const share = parseShare(item);
    if (share) {
      shares.push(share);
    }
  }
  return shares;
}

export async function discardMiaoReceive(id: string): Promise<void> {
  if (hasWailsBindings()) {
    await bindDiscardMiaoReceive(id);
    return;
  }
  browserDiscardReceive(id);
}

export function onTrayNavigate(callback: (page: string) => void): () => void {
  if (hasWailsBindings() && goWindow().runtime) {
    return EventsOn(TRAY_NAVIGATE_EVENT, (page: unknown) => {
      if (typeof page === "string") {
        callback(page);
      }
    });
  }
  fake.navListeners.push(callback);
  return () => {
    fake.navListeners = fake.navListeners.filter((l) => l !== callback);
  };
}

// emitTrayNavigate delivers a tray page change to listeners registered
// without the Wails runtime (browser preview and tests).
export function emitTrayNavigate(page: string): void {
  for (const listener of [...fake.navListeners]) {
    listener(page);
  }
}

function asNotifyOpen(raw: unknown): NotifyOpen | null {
  if (!raw || typeof raw !== "object") {
    return null;
  }
  const rec = raw as Record<string, unknown>;
  const page = typeof rec.page === "string" ? rec.page : typeof rec.Page === "string" ? rec.Page : "";
  const roomRaw = rec.room ?? rec.Room;
  const room = typeof roomRaw === "string" ? roomRaw : "";
  if (page !== "chat" && page !== "miao") {
    return null;
  }
  return { page, room };
}

export function onNotifyOpen(callback: (target: NotifyOpen) => void): () => void {
  if (hasWailsBindings() && goWindow().runtime) {
    return EventsOn(NOTIFY_OPEN_EVENT, (payload: unknown) => {
      const target = asNotifyOpen(payload);
      if (target) {
        callback(target);
      }
    });
  }
  fake.notifyOpenListeners.push(callback);
  return () => {
    fake.notifyOpenListeners = fake.notifyOpenListeners.filter((l) => l !== callback);
  };
}

export function emitNotifyOpen(target: NotifyOpen): void {
  for (const listener of [...fake.notifyOpenListeners]) {
    listener(target);
  }
}

export function onTailcatEvent(callback: (ev: TailcatEvent) => void): () => void {
  if (hasWailsBindings() && goWindow().runtime) {
    return EventsOn(TAILCAT_EVENT, (ev: TailcatEvent) => {
      callback(ev);
    });
  }
  fake.listeners.push(callback);
  return () => {
    fake.listeners = fake.listeners.filter((l) => l !== callback);
  };
}

setMiaoBrowserEmit((ev) => {
  emitFake({ SessionID: ev.SessionID, Kind: ev.Kind, Data: ev.Data });
});
