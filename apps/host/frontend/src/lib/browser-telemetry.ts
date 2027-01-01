import { isObservedFailure, observeRequestFailures, type RequestFailure } from "@vantigo/frontend-api-client";
import { appConfig, appUrl, runtimeBase } from "@vantigo/frontend-shell";
import { reduceApiPath, scrubMessage, scrubStack } from "./browser-telemetry-scrub";
import { appPathname } from "./public-paths";

/**
 * Reports the app's own errors and failed API requests to the server, which logs them beside its own
 * (Kubernetes readiness KR26–KR29): uncaught errors, unhandled rejections, what the error pages caught, and
 * requests answered 5xx or not at all. Never a 4xx, a click, a page view or anything typed.
 *
 * Nothing here may break the app or feed itself: every entry point swallows its own failures, a batch is
 * sent once with the plain `fetch` (never `apiFetch`, whose failures are reported) and a lost one stays lost.
 */

const ENDPOINT = "/api/telemetry/browser";
const FLUSH_AFTER_MS = 10_000;
/** The same failure again, from a poll or a render loop, is not reported more often than this. */
const REPEAT_AFTER_MS = 60_000;
const MAX_EVENTS = 20;
/** Under the server's 64 KiB, which is also the browser's for a beacon. */
const MAX_BODY_BYTES = 60 * 1024;

/**
 * The pages a customer's customer opens from a mail. They report nothing: the people on them are not the
 * installation's users, and the public host serves no such endpoint.
 */
const silentPaths = new Set(["/pay", "/rsvp"]);

type BrowserEvent = {
  kind: "error" | "rejection" | "render" | "request";
  route: string;
  type?: string;
  message?: string;
  stack?: string;
  method?: string;
  path?: string;
  status?: number;
};

type Reporter = {
  error: (kind: "error" | "rejection" | "render", error: unknown) => void;
  stop: () => void;
};

let reporter: Reporter | undefined;

const createReporter = (release: string, route: () => string): Reporter => {
  let queue: string[] = [];
  let timer: ReturnType<typeof setTimeout> | undefined;
  let leaving = false;
  const seen = new WeakSet<object>();
  const reported = new Map<string, number>();
  const encoder = new TextEncoder();

  /** Takes the next batch off the queue: as many events as fit in one request. */
  const nextBatch = (): string => {
    const head = `{"release":${JSON.stringify(release)},"events":[`;
    let size = head.length + 2;
    let count = 0;
    for (const event of queue) {
      size += encoder.encode(event).length + 1;
      if (count > 0 && size > MAX_BODY_BYTES) break;
      count++;
    }
    return `${head}${queue.splice(0, count).join(",")}]}`;
  };

  const schedule = () => {
    if (timer === undefined && queue.length > 0) timer = setTimeout(flush, FLUSH_AFTER_MS);
  };

  const flush = () => {
    timer = undefined;
    if (queue.length === 0) return;
    try {
      void fetch(appUrl(ENDPOINT), {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        credentials: "same-origin",
        body: nextBatch(),
      }).catch(() => undefined);
    } catch {
      queue = [];
    }
    schedule();
  };

  const add = (event: BrowserEvent, ids?: { traceId: string; spanId: string }) => {
    if (leaving || queue.length >= MAX_EVENTS) return;
    const key = JSON.stringify(event);
    const now = Date.now();
    if (now - (reported.get(key) ?? Number.NEGATIVE_INFINITY) < REPEAT_AFTER_MS) return;
    if (reported.size >= 100) reported.clear();
    reported.set(key, now);
    queue.push(ids ? JSON.stringify({ ...event, ...ids }) : key);
    schedule();
  };

  const error: Reporter["error"] = (kind, thrown) => {
    try {
      // Nothing was thrown: another origin's script, or the browser's own notice (a ResizeObserver loop).
      if (thrown === null || thrown === undefined) return;
      if (typeof thrown !== "object") {
        add({ kind, route: route(), type: "NonError", message: `A ${typeof thrown} was thrown` });
        return;
      }
      if (seen.has(thrown)) return;
      seen.add(thrown);
      const { name, message, status } = thrown as { name?: unknown; message?: unknown; status?: unknown };
      // An answered request: a 4xx is ordinary, a 5xx is reported as the request it was. So is no answer.
      if (typeof status === "number" || isObservedFailure(thrown) || name === "AbortError") return;
      add({
        kind,
        route: route(),
        type: typeof name === "string" ? name : "Error",
        message: typeof message === "string" ? scrubMessage(message) : "",
        stack: scrubStack(thrown),
      });
    } catch {
      // A report that fails is lost.
    }
  };

  const request = ({ method, url, status, traceId, spanId }: RequestFailure) =>
    add(
      { kind: "request", route: route(), method, path: reduceApiPath(url, runtimeBase()), status },
      { traceId, spanId },
    );

  const onError = (event: ErrorEvent) => error("error", event.error);
  const onRejection = (event: PromiseRejectionEvent) => error("rejection", event.reason);
  const onPageHide = () => {
    leaving = true; // the requests the browser now cancels are not failures
    clearTimeout(timer);
    timer = undefined;
    try {
      if (queue.length > 0)
        navigator.sendBeacon(appUrl(ENDPOINT), new Blob([nextBatch()], { type: "application/json" }));
    } catch {
      // Lost with the page.
    }
    queue = [];
  };
  const onPageShow = () => {
    leaving = false;
  };

  window.addEventListener("error", onError);
  window.addEventListener("unhandledrejection", onRejection);
  window.addEventListener("pagehide", onPageHide);
  window.addEventListener("pageshow", onPageShow);
  observeRequestFailures(request);

  return {
    error,
    stop: () => {
      clearTimeout(timer);
      window.removeEventListener("error", onError);
      window.removeEventListener("unhandledrejection", onRejection);
      window.removeEventListener("pagehide", onPageHide);
      window.removeEventListener("pageshow", onPageShow);
      observeRequestFailures(undefined);
    },
  };
};

/**
 * Starts reporting when the server asked for it in the page's boot config. `route` is the matched route's
 * pattern (`/customers/$customerId`), never the address. Returns what stops it.
 */
export const startBrowserTelemetry = (route: () => string): (() => void) => {
  const release = appConfig().telemetry?.release;
  if (!release || silentPaths.has(appPathname(window.location.pathname))) return () => undefined;
  const started = createReporter(release, route);
  reporter = started;
  return () => {
    started.stop();
    if (reporter === started) reporter = undefined;
  };
};

/** Reports an error an error page caught; nothing when reporting is off. */
export const reportRenderError = (error: unknown): void => reporter?.error("render", error);
