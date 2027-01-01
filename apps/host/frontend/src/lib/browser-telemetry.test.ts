import { apiFetch } from "@vantigo/frontend-api-client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { reportRenderError, startBrowserTelemetry } from "./browser-telemetry";
import { reduceApiPath, scrubMessage, scrubStack } from "./browser-telemetry-scrub";

const vectors = Object.values(
  import.meta.glob<{ in: string; out: string }[]>("../../../../server/internal/browsertelemetry/testdata/scrub.json", {
    import: "default",
    eager: true,
  }),
)[0];
const contracts = import.meta.glob<string>("../../../../../openapi/*.yaml", {
  query: "?raw",
  import: "default",
  eager: true,
});

type Batch = { release: string; events: Record<string, unknown>[] };

const fetchMock = vi.fn<(url: string, init?: RequestInit) => Promise<Response>>(
  async () => new Response(null, { status: 204 }),
);
const batches = (): Batch[] =>
  fetchMock.mock.calls
    .filter(([url]) => url === "/api/telemetry/browser")
    .map(([, init]) => JSON.parse(String(init?.body)) as Batch);
const events = () => batches().flatMap((batch) => batch.events);
const flush = () => vi.advanceTimersByTimeAsync(10_000);

let stop: () => void = () => undefined;
const start = (path = "/customers/4711?search=Kari") => {
  window.history.replaceState(null, "", path);
  window.__VANTIGO_APP__ = { basePath: "/", telemetry: { release: "v1.2.3" } };
  stop = startBrowserTelemetry(() => "/customers/$customerId");
};
const throwUncaught = (error: unknown) => window.dispatchEvent(new ErrorEvent("error", { error }));
const reject = (reason: unknown) =>
  window.dispatchEvent(Object.assign(new Event("unhandledrejection"), { reason }) as PromiseRejectionEvent);

const ignore = () => undefined;

beforeEach(() => {
  window.addEventListener("error", ignore); // Vitest fails a run on an uncaught error nobody listens for
  vi.useFakeTimers();
  vi.stubGlobal("fetch", fetchMock);
});

afterEach(() => {
  window.removeEventListener("error", ignore);
  stop();
  stop = () => undefined;
  delete window.__VANTIGO_APP__;
  window.history.replaceState(null, "", "/");
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  fetchMock.mockReset();
  fetchMock.mockImplementation(async () => new Response(null, { status: 204 }));
});

describe("startBrowserTelemetry", () => {
  it("sends nothing unless the server asked for reports", async () => {
    window.__VANTIGO_APP__ = { basePath: "/" };
    stop = startBrowserTelemetry(() => "/");
    throwUncaught(new Error("boom"));
    reportRenderError(new Error("boom"));
    await apiFetch("/api/v1/x");
    await flush();
    expect(batches()).toEqual([]);
    expect(fetchMock).toHaveBeenCalledExactlyOnceWith("/api/v1/x", undefined);
  });

  it.each(["/pay?token=x", "/rsvp?token=x"])("sends nothing from %s, which outsiders open", async (path) => {
    start(path);
    throwUncaught(new Error("boom"));
    await flush();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("gathers uncaught errors, rejections and render errors into one batch", async () => {
    start();
    throwUncaught(new TypeError("x.map is not a function"));
    reject(new RangeError("too far"));
    reportRenderError(new Error("no provider"));
    await vi.advanceTimersByTimeAsync(9_999);
    expect(batches()).toEqual([]);
    await vi.advanceTimersByTimeAsync(1);
    expect(batches()).toHaveLength(1);
    expect(batches()[0]?.release).toBe("v1.2.3");
    expect(events()).toMatchObject([
      { kind: "error", type: "TypeError", message: "x.map is not a function", route: "/customers/$customerId" },
      { kind: "rejection", type: "RangeError", message: "too far" },
      { kind: "render", type: "Error", message: "no provider" },
    ]);
  });

  it("reports a 5xx and a lost request once each, with the trace the request carried", async () => {
    start();
    fetchMock.mockResolvedValueOnce(Response.json({ detail: "Kari Nordmann" }, { status: 502 }));
    await apiFetch("/api/v1/customers/4711?search=Kari", { method: "PATCH" });
    const lost = new TypeError("Failed to fetch");
    fetchMock.mockRejectedValueOnce(lost);
    await expect(apiFetch("/api/v1/invoices")).rejects.toBe(lost);
    reject(lost); // the caller let it go: still the one request
    reject(Object.assign(new Error("Kari Nordmann finnes ikke"), { status: 502 }));
    await flush();
    const traceparent = new Headers(fetchMock.mock.calls[0]?.[1]?.headers).get("traceparent");
    expect(events()).toEqual([
      expect.objectContaining({ kind: "request", method: "PATCH", path: "/api/v1/customers/{id}", status: 502 }),
      expect.objectContaining({ kind: "request", method: "GET", path: "/api/v1/invoices", status: 0 }),
    ]);
    expect(traceparent).toBe(`00-${events()[0]?.traceId}-${events()[0]?.spanId}-00`);
  });

  it("leaves out ordinary refusals, aborts and events with nothing thrown", async () => {
    start();
    fetchMock.mockResolvedValueOnce(Response.json({}, { status: 404 }));
    await apiFetch("/api/v1/customers/1");
    reject(Object.assign(new Error("Not found"), { status: 404 }));
    reportRenderError(Object.assign(new Error("Forbidden"), { status: 403 }));
    reject(new DOMException("aborted", "AbortError"));
    throwUncaught(null);
    await flush();
    expect(batches()).toEqual([]);
  });

  it("carries nothing a person typed, no address and no token", async () => {
    start("/customers/4711?search=Kari&token=s3cr3t#frag");
    const parse = new SyntaxError(`Unexpected token 'K', "Kari Nordmann" is not valid JSON`);
    parse.stack = `SyntaxError: ${parse.message}\n    at JSON.parse (<anonymous>)\n    at load (${window.location.href}:3:14)`;
    throwUncaught(parse);
    reject("Kari Nordmann sa nei");
    reject(new Error("kari@example.com already exists"));
    await flush();
    const body = JSON.stringify(batches());
    for (const secret of ["Kari", "kari", "example", "s3cr3t", "4711", "frag", "localhost"])
      expect(body).not.toContain(secret);
    expect(events()).toHaveLength(3);
    expect(events()[1]).toMatchObject({ type: "NonError", message: "A string was thrown" });
  });

  it("reports an error once however it arrives, and a repeated failure once a minute", async () => {
    start();
    const same = new Error("boom");
    reportRenderError(same);
    throwUncaught(same);
    const poll = async () => {
      fetchMock.mockResolvedValueOnce(Response.json({}, { status: 500 }));
      await apiFetch("/api/v1/identity/system/status");
    };
    await poll();
    await poll();
    await flush();
    expect(events().map((event) => event.kind)).toEqual(["render", "request"]);
    await poll();
    await flush();
    expect(events()).toHaveLength(2);
    await vi.advanceTimersByTimeAsync(60_000);
    await poll();
    await flush();
    expect(events()).toHaveLength(3);
  });

  it("takes at most 20 events between two batches and keeps a batch under 64 KiB", async () => {
    start();
    for (let i = 0; i < 50; i++) {
      const error = new Error(`boom ${i} ${"ord ".repeat(400)}`);
      error.stack = Array.from(
        { length: 90 },
        (_, n) => `    at render${i} (${window.location.origin}/assets/${"chunk".repeat(8)}.js:${n + 1}:1)`,
      ).join("\n");
      throwUncaught(error);
    }
    for (let i = 0; i < 6; i++) await flush();
    expect(events()).toHaveLength(20);
    for (const [, init] of fetchMock.mock.calls) expect(new Blob([String(init?.body)]).size).toBeLessThan(64 * 1024);
  });

  // Vitest fails the run on a rejection the reporter leaves unhandled.
  it("never loops: a batch that fails is lost, and is not itself reported", async () => {
    start();
    fetchMock.mockRejectedValue(new TypeError("Failed to fetch"));
    throwUncaught(new Error("boom"));
    await flush();
    await vi.advanceTimersByTimeAsync(600_000);
    expect(batches()).toHaveLength(1);

    fetchMock.mockImplementation(() => {
      throw new Error("blocked");
    });
    throwUncaught(new Error("boom again"));
    await flush();
    await vi.advanceTimersByTimeAsync(600_000);
    expect(batches()).toHaveLength(2);
  });

  it("survives an error whose own fields throw, and a route that cannot be read", async () => {
    start();
    const hostile = {
      get name(): string {
        throw new Error("no");
      },
    };
    expect(() => throwUncaught(hostile)).not.toThrow();
    stop();
    stop = startBrowserTelemetry(() => {
      throw new Error("no router yet");
    });
    expect(() => reportRenderError(new Error("boom"))).not.toThrow();
    fetchMock.mockResolvedValueOnce(Response.json({}, { status: 500 }));
    expect((await apiFetch("/api/v1/x")).status).toBe(500);
  });

  it("hands what is left to a beacon when the page goes, and ignores the requests that cancels", async () => {
    const sendBeacon = vi.fn<(url: string, body: Blob) => boolean>(() => true);
    vi.stubGlobal("navigator", { ...window.navigator, sendBeacon });
    start();
    throwUncaught(new Error("boom"));
    window.dispatchEvent(new Event("pagehide"));
    throwUncaught(new Error("cancelled"));
    await flush();
    expect(sendBeacon).toHaveBeenCalledOnce();
    const [url, body] = sendBeacon.mock.calls[0] as [string, Blob];
    expect(url).toBe("/api/telemetry/browser");
    expect(body.type).toBe("application/json");
    expect(batches()).toEqual([]);

    window.dispatchEvent(new Event("pageshow")); // back from the back/forward cache
    throwUncaught(new Error("after"));
    await flush();
    expect(events()).toMatchObject([{ message: "after" }]);
  });
});

describe("scrubbing", () => {
  it("has the cases it shares with the server", () => expect(vectors?.length).toBeGreaterThan(10));
  it.each(vectors ?? [])("cleans $in", ({ in: message, out }) => {
    expect(scrubMessage(message)).toBe(out);
    expect(scrubMessage(out)).toBe(out);
  });

  it("writes Chrome's, Firefox's and Safari's stacks the same way", () => {
    const origin = window.location.origin;
    const frames = [
      "at render (/assets/index-BfQ1.js:1:2345)",
      "at async load (/assets/a_b.js:2:3)",
      "at <anonymous> (/assets/index-BfQ1.js:4:5)",
      "at hook (<other>:6:7)",
    ].join("\n");
    expect(
      scrubStack({
        message: "Kari\nat Kari (x:1:1)",
        stack: [
          "Error: Kari\nat Kari (x:1:1)",
          `    at render (${origin}/base/assets/index-BfQ1.js?v=1:1:2345)`,
          `    at async load [as go] (${origin}/assets/a_b.js:2:3)`,
          `    at ${origin}/assets/index-BfQ1.js:4:5`,
          "    at hook (chrome-extension://abcdef/content.js:6:7)",
          "    at new Promise (<anonymous>)",
        ].join("\n"),
      }),
    ).toBe(frames);
    expect(
      scrubStack({
        message: "Kari",
        stack: `render@${origin}/assets/index-BfQ1.js:1:2345\n@${origin}/customers/4711?search=Kari:8:9\n[native code]`,
      }),
    ).toBe("at render (/assets/index-BfQ1.js:1:2345)\nat <anonymous> (<other>:8:9)");
    expect(scrubStack({ stack: undefined })).toBe("");
  });

  it("keeps an API path's words and none of its values", () => {
    const id = "0195f3a2-1111-7abc-8def-0123456789ab";
    expect(reduceApiPath(`/vantigo/api/v1/customers/${id}/notes?q=Kari#x`, "/vantigo/")).toBe(
      "/api/v1/customers/{id}/notes",
    );
    expect(reduceApiPath("/api/v1/inventory/lots/Kari%20N/expiring.csv", "/")).toBe(
      "/api/v1/inventory/lots/{id}/expiring.csv",
    );
    expect(reduceApiPath("https://elsewhere.example/api/v1/x", "/")).toBe("");
    expect(reduceApiPath("/pay", "/")).toBe("");
  });
});

/** A contract word taken for a value would lose the route of its failed requests. The server's half is shapes_test.go. */
it("reduces every contract path to its own words", () => {
  const paths = Object.values(contracts).flatMap((source) =>
    [...source.matchAll(/^ {4}"?(\/api\/[^\s":]+)"?:/gm)].map((match) => match[1] ?? ""),
  );
  expect(paths.length).toBeGreaterThan(200);
  const wrong = paths
    .filter((path) => !path.includes("/scim/")) // called by directory providers, never by the web app
    .filter((path) => reduceApiPath(path.replace(/\{[^}]*\}/g, "4711"), "/") !== path.replace(/\{[^}]*\}/g, "{id}"));
  expect(wrong).toEqual([]);
});
