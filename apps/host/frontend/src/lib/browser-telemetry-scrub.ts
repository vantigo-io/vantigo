/**
 * What a browser error report may hold (Kubernetes readiness KR24, KR26): the words of whoever wrote the
 * error and where in our code it happened, never what a person typed, a record's contents, an address's
 * query or a token. The server cleans every report again with the same rules
 * (`apps/server/internal/browsertelemetry/scrub.go`), and both run the cases in its `testdata/scrub.json`.
 */

const MESSAGE_LIMIT = 1024;
const STACK_LIMIT = 8 * 1024;

const assetPath = /^[a-z][a-z0-9+.-]*:\/\/[^/?#]+(?:\/[\w.-]+)*?(\/assets\/[\w.-]{1,128})(?:[?#].*)?$/i;
const quotedText =
  /(\(reading |\(setting |\(evaluating |access property |^|[^A-Za-z0-9_])("[^"]*(?:"|$)|'[^']*(?:'|$)|`[^`]*(?:`|$))/g;
const identifier = /^[A-Za-z_$][\w$.]{0,63}$/;

/** An error's message with everything in it that could have come from a person or a record taken out. */
export const scrubMessage = (message: string): string => {
  // Control, format (bidirectional overrides among them), separator and private-use characters.
  let text = message.slice(0, 4 * MESSAGE_LIMIT).replace(/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\p{Co}]/gu, " ");
  // A parse error quotes the data it choked on, and the data's own quotes make the pairs unreliable.
  if (/json/i.test(text)) text = text.replace(/["'`].*$/, "…");
  text = text
    .replace(/[a-z][a-z0-9+.-]*:\/\/[^\s"'`<>]+/gi, (url) => assetPath.exec(url)?.[1] ?? "{url}")
    .replace(/\?\S*=\S*/g, "?{query}")
    .replace(/[^\s"'<>(),;:]+@[^\s"'<>(),;:]+/g, "{email}")
    .replace(quotedText, (match, prefix: string, quoted: string) =>
      prefix.length > 1 && identifier.test(quoted.slice(1, -1)) ? match : `${prefix}${quoted[0]}…${quoted[0]}`,
    )
    .replace(/[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}/gi, "{id}")
    .replace(/[\w+=-]{32,}/g, "{token}")
    .replace(/\+?[0-9](?:[ .-]?[0-9]){5,}/g, "{number}");
  return text.trim().split(/\s+/).join(" ").slice(0, MESSAGE_LIMIT);
};

const chromeFrame = /^\s*at (?:(.*?) \()?([^()\s]+):(\d{1,7}):(\d{1,7})\)?$/;
const geckoFrame = /^([^@]*)@(\S+):(\d{1,7}):(\d{1,7})$/;
const functionName = /^(?:async |new )?[A-Za-z_$<][\w$.#<>/]{0,127}$/;

const frameFile = (location: string): string => {
  try {
    const url = new URL(location);
    const file = /\/assets\/[\w.-]{1,128}$/.exec(url.pathname)?.[0];
    if (file && url.origin === window.location.origin) return file;
  } catch {
    // Not an address: native code, an eval.
  }
  return "<other>";
};

/**
 * A stack as `at name (/assets/file.js:line:column)` lines, whichever browser wrote it, and nothing else:
 * Chrome begins one with the message, and a frame outside our files can name a page or an extension.
 */
export const scrubStack = (error: { name?: unknown; message?: unknown; stack?: unknown }): string => {
  if (typeof error.stack !== "string") return "";
  const message = typeof error.message === "string" ? error.message : "";
  const at = message ? error.stack.indexOf(message) : -1;
  // Only as the head, "TypeError: message": Firefox and Safari leave it out, and its words may be in an address.
  const headed = at >= 0 && /^[\w$. ]*(?:: )?$/.test(error.stack.slice(0, at));
  const frames = headed ? error.stack.slice(at + message.length) : error.stack;
  const lines: string[] = [];
  let length = 0;
  for (const line of frames.split("\n").slice(0, 100)) {
    const frame = chromeFrame.exec(line) ?? geckoFrame.exec(line);
    if (!frame) continue;
    const name = (frame[1] ?? "").replace(/ \[as .*\]$/, "");
    const text = `at ${functionName.test(name) ? name : "<anonymous>"} (${frameFile(frame[2] ?? "")}:${frame[3]}:${frame[4]})`;
    length += text.length + 1;
    if (length > STACK_LIMIT) break;
    lines.push(text);
  }
  return lines.join("\n");
};

/**
 * An API request's path without its values: every segment that is not a word of the API's is `{id}`. The
 * server matches what is left against its contracts and records the operation's own path.
 */
export const reduceApiPath = (url: string, base: string): string => {
  try {
    const { origin, pathname } = new URL(url, window.location.origin);
    if (origin !== window.location.origin) return "";
    const prefix = base.replace(/\/$/, "");
    const path = pathname.startsWith(`${prefix}/`) ? pathname.slice(prefix.length) : pathname;
    if (!path.startsWith("/api/")) return "";
    return path
      .split("/")
      .map((segment, index) =>
        index === 0 || /^(?:[a-z][a-z.-]{0,59}|v\d{1,2}|2fa)$/.test(segment) ? segment : "{id}",
      )
      .join("/");
  } catch {
    return "";
  }
};
