export const ROOM_NAMES_KEY = "tailcat-room-names";

export function readRoomNames(): Record<string, string> {
  try {
    const raw = localStorage.getItem(ROOM_NAMES_KEY);
    if (!raw) {
      return {};
    }
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
      return {};
    }
    const out: Record<string, string> = {};
    for (const [key, value] of Object.entries(parsed)) {
      const address = key.trim();
      if (!address || typeof value !== "string") {
        continue;
      }
      out[address] = value;
    }
    return out;
  } catch {
    return {};
  }
}

export function writeRoomNames(names: Record<string, string>): void {
  try {
    localStorage.setItem(ROOM_NAMES_KEY, JSON.stringify(names));
  } catch {
    // A full quota or private mode should not break the room list.
  }
}
