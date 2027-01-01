import { expect, test } from "bun:test";
import { join } from "node:path";
import { Glob } from "bun";

/** The wrapper itself, and the error reporter, whose own failures must not be reported. */
const allowed = new Set([
  "packages/frontend-api-client/src/index.ts",
  "apps/host/frontend/src/lib/browser-telemetry.ts",
]);

/**
 * Every `/api` request the app makes goes through `createApiClient` or `apiFetch` (`traceRequest` for an
 * XMLHttpRequest), so it carries a trace ID and its failure is reported (Kubernetes readiness KR29).
 */
test("no module calls fetch directly", async () => {
  const root = join(import.meta.dir, "../..");
  const direct: string[] = [];
  let scanned = 0;
  const files = ["apps/*/frontend/src/**/*.{ts,tsx}", "packages/*/src/**/*.{ts,tsx}"].flatMap((pattern) => [
    ...new Glob(pattern).scanSync(root),
  ]);
  for (const path of files) {
    if (/\.test\.tsx?$|\/test\//.test(path) || allowed.has(path)) continue;
    scanned++;
    const source = await Bun.file(join(root, path)).text();
    const called = /(?:^|[^\w.$`"'])(?:window\.|globalThis\.)?fetch\(/m.test(source);
    if (called || (/new XMLHttpRequest\(/.test(source) && !source.includes("traceRequest("))) direct.push(path);
  }
  expect(scanned).toBeGreaterThan(500);
  expect(direct).toEqual([]);
});
