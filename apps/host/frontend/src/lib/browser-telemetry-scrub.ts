/**
 * What a browser error report may hold (Kubernetes readiness KR24, KR26): the words of whoever wrote the
 * error and where in our code it happened, without the data that can be recognised in them. The server cleans every report again with the same rules
 * (`apps/server/internal/browsertelemetry/scrub.go`), and both run the cases in its `testdata/scrub.json`.
 */

const MESSAGE_LIMIT = 1024;
const STACK_LIMIT = 8 * 1024;

/** The quoted name of a property, or the expression Safari names one by, as the engines write it. */
const engineQuote = /(?:\((?:reading|setting|evaluating)|access property) (["'`])[A-Za-z_$][\w$.]{0,63}\1/;
const assetUrl = /^[a-z][a-z0-9+.-]*:\/\/[^/?#]+(?:\/[\w.-]+)*?(\/assets\/[\w.-]{1,128})(?:[?#].*)?$/i;
const assetPath = /^\/assets\/[\w.-]{1,128}\.(?:m?js|css)$/;
const pathWord = /^(?:[a-z][a-z.-]{0,39}|v[0-9]{1,2}|2fa|\$[A-Za-z]{0,40}|\{[a-z]+\})$/;
const quoteMark = /["'`«»“”„‘’‹›]/g;
const quoteMate: Record<string, string> = { "«": "»", "“": "”", "„": "”", "‘": "’", "‹": "›" };
const wordCharacter = /^[\p{L}\p{N}_]/u;

/** The quotation marks in `text`, by index. An apostrophe between two letters ("can't", "O'Brien") is none. */
const quoteMarks = (text: string): number[] =>
  [...text.matchAll(quoteMark)]
    .filter(
      ({ 0: mark, index }) =>
        !/['’]/.test(mark) ||
        !/[\p{L}\p{N}_]$/u.test(text.slice(0, index)) ||
        !wordCharacter.test(text.slice(index + 1)),
    )
    .map(({ index }) => index);

/**
 * Takes out everything from the first quotation mark to the last, since quotes inside quotes, escaped or not,
 * leave no pair to trust. What an engine quotes as a property's name ahead of the first is kept. With a mark
 * left over, or a last one that opens a word, the quotation was cut off and goes to the end; so does all a
 * JSON parse error quotes.
 */
const cutQuotes = (text: string): string => {
  let kept = "";
  let rest = text;
  for (;;) {
    const marks = quoteMarks(rest);
    const first = marks[0];
    const last = marks.at(-1);
    if (first === undefined || last === undefined) return kept + rest;
    const engine = engineQuote.exec(rest);
    if (engine && engine.index < first && first < engine.index + engine[0].length) {
      const end = engine.index + engine[0].length;
      kept += rest.slice(0, end);
      rest = rest.slice(end);
      continue;
    }
    if (/json/i.test(text)) return `${kept}${rest.slice(0, first)}…`;
    const open = rest.charAt(first);
    const tail = rest.slice(last + 1);
    const cutOff = marks.length % 2 === 1 || wordCharacter.test(tail);
    return `${kept}${rest.slice(0, first)}${open}…${quoteMate[open] ?? open}${cutOff ? "" : tail}`;
  }
};

/** A path's words, with its values as `{id}`. */
const scrubPath = (_match: string, first: string, rest: string): string => {
  if (first === "" && assetPath.test(rest)) return rest;
  const head = /[0-9]/.test(first) && !pathWord.test(first) ? "{id}" : first;
  const segments = rest.slice(1).split("/");
  return `${head}/${segments.map((segment) => (pathWord.test(segment) ? segment : "{id}")).join("/")}`;
};

/**
 * An error's message with what is recognisably data taken out. A name written into a message without quotes
 * cannot be told from any other word and stays.
 */
export const scrubMessage = (message: string): string => {
  // Control, format (bidirectional overrides among them), separator and private-use characters, and then
  // single spaces, so that no spacing hides a number.
  const text = message
    .slice(0, 4 * MESSAGE_LIMIT)
    .replace(/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\p{Co}]/gu, " ")
    .trim()
    .split(/\s+/)
    .join(" ");
  return cutQuotes(text)
    .replace(/[a-z][a-z0-9+.-]*:\/\/[^\s"'`<>]+/gi, (url) => assetUrl.exec(url)?.[1] ?? "{url}")
    .replace(/\?\S*=\S*/g, "?{query}")
    .replace(/[^\s"'<>(),;:=]+(?:@|%(?:25)*40)[^\s"'<>(),;:]+/g, "{email}")
    .replace(/([A-Za-z_][\w.-]*)=[^\s,;&)=>][^\s,;&)]*/g, "$1={value}")
    .replace(/[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}/gi, "{id}")
    .replace(/([^\s<>(),;:?#=/]*)((?:\/[^\s<>(),;:?#=/]+)+)(?:#\S*)?/g, scrubPath)
    .replace(/[\w+=-]{32,}/g, "{token}")
    .replace(/\+?[0-9](?:[ .-]?[0-9]){5,}/g, "{number}")
    .slice(0, MESSAGE_LIMIT);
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
