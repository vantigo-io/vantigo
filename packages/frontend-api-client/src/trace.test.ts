import { afterEach, describe, expect, it, vi } from "vitest";
import { apiFetch, createApiClient, isObservedFailure, observeRequestFailures, traceRequest } from "./index";

const TRACEPARENT = /^00-([0-9a-f]{32})-([0-9a-f]{16})-00$/;

const answer = (status: number) => {
  const fetchMock = vi.fn(async (_url: string, _init?: RequestInit) => Response.json({}, { status }));
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
};

afterEach(() => {
  observeRequestFailures(undefined);
  vi.unstubAllGlobals();
});

describe("apiFetch", () => {
  it("passes a request through untouched while nothing observes", async () => {
    const fetchMock = answer(500);
    const init = { method: "POST" };
    await apiFetch("/api/v1/x", init);
    expect(fetchMock).toHaveBeenCalledExactlyOnceWith("/api/v1/x", init);
  });

  it("sends a traceparent of its own on every request, beside the caller's headers", async () => {
    observeRequestFailures(() => undefined);
    const fetchMock = answer(200);
    await apiFetch("/api/v1/x", { headers: { Accept: "text/csv" } });
    await apiFetch("/api/v1/x");
    const sent = fetchMock.mock.calls.map(([, init]) => new Headers(init?.headers));
    expect(sent[0]?.get("accept")).toBe("text/csv");
    expect(sent[0]?.get("traceparent")).toMatch(TRACEPARENT);
    expect(sent[1]?.get("traceparent")).toMatch(TRACEPARENT);
    expect(sent[0]?.get("traceparent")).not.toBe(sent[1]?.get("traceparent"));
  });

  it("tells of a 5xx with the IDs the request carried, and of no other answer", async () => {
    const observe = vi.fn();
    observeRequestFailures(observe);
    for (const status of [200, 400, 401, 404, 409, 429]) {
      answer(status);
      await apiFetch("/api/v1/x");
    }
    expect(observe).not.toHaveBeenCalled();

    const fetchMock = answer(503);
    expect((await apiFetch("/api/v1/x", { method: "put" })).status).toBe(503);
    const [, traceId, spanId] =
      TRACEPARENT.exec(new Headers(fetchMock.mock.calls[0]?.[1]?.headers).get("traceparent") ?? "") ?? [];
    expect(observe).toHaveBeenCalledExactlyOnceWith({ method: "PUT", url: "/api/v1/x", status: 503, traceId, spanId });
  });

  it("tells of a network failure and throws the same error, marked as told", async () => {
    const observe = vi.fn();
    observeRequestFailures(observe);
    const failure = new TypeError("Failed to fetch");
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(failure));
    await expect(apiFetch("/api/v1/x")).rejects.toBe(failure);
    expect(observe).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ method: "GET", status: 0 }));
    expect(isObservedFailure(failure)).toBe(true);
    expect(isObservedFailure(new TypeError("Failed to fetch"))).toBe(false);
    expect(isObservedFailure("Failed to fetch")).toBe(false);
  });

  it("says nothing of a request its caller aborted, whatever the reason", async () => {
    const observe = vi.fn();
    observeRequestFailures(observe);
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new DOMException("aborted", "AbortError")));
    await expect(apiFetch("/api/v1/x")).rejects.toThrow();
    const reason = new Error("the page moved on");
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(reason));
    await expect(apiFetch("/api/v1/x", { signal: AbortSignal.abort(reason) })).rejects.toBe(reason);
    expect(observe).not.toHaveBeenCalled();
  });

  it("never lets a failing observer or a missing random source fail the request", async () => {
    observeRequestFailures(() => {
      throw new Error("observer");
    });
    answer(500);
    expect((await apiFetch("/api/v1/x")).status).toBe(500);
    vi.stubGlobal("crypto", {});
    answer(200);
    expect((await apiFetch("/api/v1/x")).status).toBe(200);
  });
});

describe("createApiClient", () => {
  it("sends the traceparent and tells of its failures", async () => {
    const observe = vi.fn();
    observeRequestFailures(observe);
    const fetchMock = answer(500);
    await expect(createApiClient().request("/api/v1/x")).rejects.toMatchObject({ status: 500 });
    expect(new Headers(fetchMock.mock.calls[0]?.[1]?.headers).get("traceparent")).toMatch(TRACEPARENT);
    expect(observe).toHaveBeenCalledOnce();
  });
});

describe("traceRequest", () => {
  it("has nothing to send while nothing observes", () => {
    const trace = traceRequest("POST", "/api/v1/x");
    expect(trace.traceparent).toBeUndefined();
    expect(() => trace.settled(500)).not.toThrow();
  });
});
