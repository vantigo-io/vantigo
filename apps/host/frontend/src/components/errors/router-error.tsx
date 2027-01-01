import { useRouter } from "@tanstack/react-router";
import { useEffect } from "react";
import { reportRenderError } from "../../lib/browser-telemetry";
import { ForbiddenPage } from "./forbidden";
import { OfflinePage } from "./offline";
import { routerErrorKind } from "./router-error-utils";
import { UnexpectedErrorPage } from "./unexpected-error";

export const RouterError = ({ error }: { error: unknown }) => {
  const router = useRouter();
  // This component catches a render error before AppErrorBoundary can; a refused request is not one, and is skipped.
  useEffect(() => reportRenderError(error), [error]);
  const reset = () => void router.invalidate();

  switch (routerErrorKind(error)) {
    case "offline":
      return <OfflinePage retry={reset} />;
    case "forbidden":
      return <ForbiddenPage />;
    default:
      return <UnexpectedErrorPage error={error} reset={reset} />;
  }
};
