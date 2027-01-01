import { MantineProvider } from "@mantine/core";
import { render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import "../../i18n";
import { reportRenderError } from "../../lib/browser-telemetry";
import { AppErrorBoundary } from "./app-error-boundary";
import { RouterError } from "./router-error";

vi.mock("../../lib/browser-telemetry", () => ({ reportRenderError: vi.fn() }));
vi.mock("@tanstack/react-router", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@tanstack/react-router")>()),
  Link: ({ children }: { children: React.ReactNode }) => <a href="/">{children}</a>,
  useRouter: () => ({ history: { back: vi.fn() }, invalidate: vi.fn() }),
}));

afterEach(() => {
  vi.restoreAllMocks();
  vi.mocked(reportRenderError).mockClear();
});

const boom = new Error("boom");

it("AppErrorBoundary reports what it caught", () => {
  vi.spyOn(console, "error").mockImplementation(() => undefined);
  const Thrower = (): never => {
    throw boom;
  };
  render(
    <AppErrorBoundary>
      <Thrower />
    </AppErrorBoundary>,
  );
  expect(screen.getByRole("alert")).toBeInTheDocument();
  expect(reportRenderError).toHaveBeenCalledExactlyOnceWith(boom);
});

it("RouterError reports the error it shows, once", () => {
  const page = (
    <MantineProvider>
      <RouterError error={boom} />
    </MantineProvider>
  );
  render(page).rerender(page);
  expect(reportRenderError).toHaveBeenCalledExactlyOnceWith(boom);
});
