import { act } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { startBrowserTelemetry } from "./lib/browser-telemetry";
import { stubFetch } from "./test/fetch";

vi.mock("./lib/browser-telemetry", () => ({ reportRenderError: vi.fn(), startBrowserTelemetry: vi.fn() }));

it("starts the error reports with the matched route's pattern, before a page has loaded", async () => {
  stubFetch(undefined, { session: null });
  window.history.replaceState(null, "", "/sign-in?returnTo=%2Fcustomers%2F4711");
  const root = document.createElement("div");
  root.id = "root";
  document.body.append(root);
  await act(async () => {
    await import("./main");
  });
  expect(startBrowserTelemetry).toHaveBeenCalledOnce();
  expect(vi.mocked(startBrowserTelemetry).mock.calls[0]?.[0]()).toBe("/sign-in");
});
