import { expect, it, vi } from "vitest";
import { startBrowserTelemetry } from "./lib/browser-telemetry";

const render = vi.hoisted(() => vi.fn());
// Nothing is mounted: a live app would still be rendering when the test's document is gone.
vi.mock("react-dom/client", () => ({ default: { createRoot: () => ({ render }) } }));
vi.mock("./lib/browser-telemetry", () => ({ reportRenderError: vi.fn(), startBrowserTelemetry: vi.fn() }));

it("starts the error reports with the matched route's pattern, before the app renders", async () => {
  window.history.replaceState(null, "", "/customers/4711?search=Kari");
  const root = document.createElement("div");
  root.id = "root";
  document.body.append(root);
  await import("./main");
  const start = vi.mocked(startBrowserTelemetry);
  expect(start).toHaveBeenCalledOnce();
  expect(start.mock.calls[0]?.[0]()).toMatch(/^\/customers\/\$customerId\/?$/);
  expect(render).toHaveBeenCalledOnce();
  expect(start.mock.invocationCallOrder[0]).toBeLessThan(render.mock.invocationCallOrder[0] ?? 0);
}, 60_000); // it imports the whole app, which a loaded runner takes its time over
