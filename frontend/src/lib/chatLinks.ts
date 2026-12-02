export type LinkPart = { text: string; href?: string };

const TRAILING = /[.,;:!?，。！？、；：)）\]】》」』>]+$/u;
const FILE_EXT = /^(?:png|jpe?g|gif|webp|bmp|txt|md|pdf|zip|exe|json|css|jsx?|tsx?|go|mp3|mp4|wav|mov|avi)$/i;

// Letters, digits, and the characters that actually appear in a web address.
const URL_CHARS = "A-Za-z0-9\\-._~:/?#\\[\\]@!$&()*+,;=%";

// http(s), www, a bare site, an IPv4 host, or localhost. The lookbehind keeps
// the host out of an email address.
const LINK_RE = new RegExp(
  `(?:https?:\\/\\/[${URL_CHARS}]+|www\\.[${URL_CHARS}]+|(?:\\d{1,3}\\.){3}\\d{1,3}(?::\\d{1,5})?(?:\\/[${URL_CHARS}]*)?|localhost(?::\\d{1,5})?(?:\\/[${URL_CHARS}]*)?|(?<![@\\w.-])(?:[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?\\.)+[a-z]{2,}(?:\\/[${URL_CHARS}]*)?)`,
  "gi",
);

function trimmedLink(raw: string): string {
  let body = raw;
  while (TRAILING.test(body)) {
    const last = body[body.length - 1];
    const opens = body.split("(").length - 1;
    const closes = body.split(")").length - 1;
    if ((last === ")" || last === "）") && opens >= closes) {
      break;
    }
    body = body.slice(0, -1);
  }
  return body;
}

export function browserHref(raw: string): string | null {
  const body = trimmedLink(raw);
  if (!body || body.length > 2000) {
    return null;
  }
  let href = body;
  if (/^www\./i.test(body)) {
    href = `https://${body}`;
  } else if (/^(?:\d{1,3}\.){3}\d{1,3}(?::\d{1,5})?(?:\/|$)/.test(body) || /^localhost(?::\d{1,5})?(?:\/|$)/i.test(body)) {
    href = `http://${body}`;
  } else if (!/^https?:\/\//i.test(body)) {
    const host = body.split(/[/?#]/, 1)[0] ?? "";
    const tld = host.slice(host.lastIndexOf(".") + 1);
    if (!tld || FILE_EXT.test(tld) || !/^[a-z]{2,}$/i.test(tld)) {
      return null;
    }
    href = `https://${body}`;
  }
  let parsed: URL;
  try {
    parsed = new URL(href);
  } catch {
    return null;
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    return null;
  }
  return parsed.href;
}

export function linkParts(text: string): LinkPart[] {
  if (!text) {
    return [];
  }
  const parts: LinkPart[] = [];
  let last = 0;
  for (const match of text.matchAll(LINK_RE)) {
    const raw = match[0];
    const index = match.index ?? 0;
    if (index < last) {
      continue;
    }
    const shown = trimmedLink(raw);
    const href = browserHref(shown);
    if (!href) {
      continue;
    }
    if (index > last) {
      parts.push({ text: text.slice(last, index) });
    }
    parts.push({ text: shown, href });
    last = index + shown.length;
  }
  if (last < text.length) {
    parts.push({ text: text.slice(last) });
  }
  if (parts.length === 0) {
    parts.push({ text });
  }
  return parts;
}
