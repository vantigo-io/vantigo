import { observeRequestFailures } from "@vantigo/frontend-api-client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { uploadFile } from "./files";

/** The upload's XMLHttpRequest, which the test answers. */
class FakeXhr {
  static last: FakeXhr;
  headers = new Map<string, string>();
  upload = {};
  status = 0;
  responseText = "{}";
  onload?: () => void;
  onerror?: () => void;
  constructor() {
    FakeXhr.last = this;
  }
  open() {}
  send() {}
  getResponseHeader() {
    return "application/problem+json";
  }
  setRequestHeader(name: string, value: string) {
    this.headers.set(name, value);
  }
}

const observe = vi.fn();
const upload = () => uploadFile("a1", new File(["x"], "plan.pdf"));

beforeEach(() => vi.stubGlobal("XMLHttpRequest", FakeXhr));
afterEach(() => {
  observeRequestFailures(undefined);
  observe.mockReset();
  vi.unstubAllGlobals();
});

it("sends a trace ID and tells of a 5xx and a lost connection with it", async () => {
  observeRequestFailures(observe);
  for (const status of [503, 0]) {
    const sent = upload();
    const [, traceId, spanId] = FakeXhr.last.headers.get("traceparent")?.split("-") ?? [];
    expect(traceId).toMatch(/^[0-9a-f]{32}$/);
    FakeXhr.last.status = status;
    if (status) FakeXhr.last.onload?.();
    else FakeXhr.last.onerror?.();
    await expect(sent).rejects.toThrow();
    expect(observe).toHaveBeenLastCalledWith({
      method: "POST",
      url: "/api/v1/knowledge/articles/a1/files",
      status,
      traceId,
      spanId,
    });
  }
  expect(observe).toHaveBeenCalledTimes(2);
});

it("sends no trace ID while nothing observes", () => {
  void upload();
  expect(FakeXhr.last.headers.size).toBe(0);
});
