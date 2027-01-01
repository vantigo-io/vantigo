export type ApiError = Error & {
  status?: number;
  fields?: Record<string, string[]>;
  code?: string;
  /** The parsed problem body, for a module's own fields (a refusal's list of choices, say). */
  problem?: Record<string, unknown>;
};

export type RequestOptions = RequestInit & {
  /** Expected 401 responses do not expire the current application session. */
  handleUnauthorized?: boolean;
};

export type ApiClientOptions = {
  /** Resolves an app-root-relative URL, for example against an app base path. */
  resolveUrl?: (url: string) => string;
  /** Applies application-specific API routing before URL resolution. */
  transformUrl?: (url: string) => string;
  /** Keeps session bootstrap's 404 response as an expired-session error. */
  sessionNotFoundMeansExpired?: boolean;
};

export type ApiClient = {
  request: <T>(url: string, init?: RequestOptions) => Promise<T>;
  setAuthStateClearer: (clearer: (() => void | Promise<void>) | undefined) => void;
  setUnauthorizedHandler: (handler: (() => void | Promise<void>) | undefined) => void;
};

export class ApiValidationError extends Error {
  readonly errors: Record<string, string[]>;
  readonly status: number;
  /**
   * The parsed problem body, when the client read one: a module's own fields
   * beside the field errors are read from here by that module, the way
   * `ApiConflictError.problem` carries a conflict's.
   */
  readonly problem?: Record<string, unknown>;

  constructor(title: string, errors: Record<string, string[]>, status = 400, problem?: Record<string, unknown>) {
    super(title);
    this.name = "ApiValidationError";
    this.errors = errors;
    this.status = status;
    this.problem = problem;
  }

  get fields(): Record<string, string[]> {
    return this.errors;
  }

  get fieldErrors(): Record<string, string> {
    return Object.fromEntries(Object.entries(this.errors).map(([field, messages]) => [field, messages[0]]));
  }
}

export class NotFoundError extends Error {
  readonly status = 404;

  constructor(message: string) {
    super(message);
    this.name = "NotFoundError";
  }
}

/**
 * A 409 whose body parses as problem JSON with a `title` — the request went
 * through, but something it named already exists or has since changed.
 * Sibling to `ApiValidationError`: a status-specific shape, not a generic
 * `ApiError`. `message`/`status`/`code` match exactly what the generic
 * fallback would have produced for the same response, so an existing caller
 * matching on those (`error.status === 409`, `error.code === "…"`) behaves
 * identically whether or not it has been updated to catch this class.
 * `problem` is the parsed body itself: a module's own conflict fields (say,
 * customers' `duplicates`) are read from there by that module, not typed
 * here — this package stays generic across every app that shares it.
 */
export class ApiConflictError extends Error {
  readonly status = 409;
  readonly title?: string;
  readonly detail?: string;
  readonly code?: string;
  readonly problem: Record<string, unknown>;

  constructor(
    message: string,
    options: { title?: string; detail?: string; code?: string; problem: Record<string, unknown> },
  ) {
    super(message);
    this.name = "ApiConflictError";
    this.title = options.title;
    this.detail = options.detail;
    this.code = options.code;
    this.problem = options.problem;
  }
}

type ProblemDetails = {
  error?: { code?: unknown; message?: unknown; fields?: unknown };
  detail?: unknown;
  title?: unknown;
  errors?: unknown;
  code?: unknown;
};

/** An API request that answered 5xx, or nothing at all: what the host reports (Kubernetes readiness KR26). */
export type RequestFailure = {
  method: string;
  /** The address as it was requested. It holds IDs and a query string, so a report never carries it as it is. */
  url: string;
  /** 0 when there was no answer. */
  status: number;
  /** The IDs of the `traceparent` the request carried, which the server's span links to. */
  traceId: string;
  spanId: string;
};

let observer: ((failure: RequestFailure) => void) | undefined;
const networkFailures = new WeakSet<object>();

/**
 * Tells `observe` of every failed API request from now on, and gives every one
 * a `traceparent`. The host calls it once, when the server asks for reports;
 * until then a request carries no trace ID, since nothing would record it.
 */
export const observeRequestFailures = (observe: ((failure: RequestFailure) => void) | undefined) => {
  observer = observe;
};

/** Whether `error` is a network failure `observeRequestFailures` has already told of. */
export const isObservedFailure = (error: unknown): boolean =>
  typeof error === "object" && error !== null && networkFailures.has(error);

const randomHex = (bytes: number) =>
  Array.from(crypto.getRandomValues(new Uint8Array(bytes)), (byte) => byte.toString(16).padStart(2, "0")).join("");

export type RequestTrace = {
  /** The `traceparent` to send; undefined while nothing observes. */
  traceparent?: string;
  /** The answer's status; 0 for none. Anything below 500 but 0 is an ordinary answer. */
  settled: (status: number) => void;
};

/**
 * Follows one API request for a caller that cannot use `apiFetch` (an
 * XMLHttpRequest, for its progress). It never throws.
 */
export const traceRequest = (method: string, url: string): RequestTrace => {
  if (!observer) return { settled: () => undefined };
  let traceId: string;
  let spanId: string;
  try {
    traceId = randomHex(16);
    spanId = randomHex(8);
  } catch {
    return { settled: () => undefined };
  }
  return {
    // Not sampled (00): the browser records no span of its own, and the server decides for itself.
    traceparent: `00-${traceId}-${spanId}-00`,
    settled: (status) => {
      if (status !== 0 && status < 500) return;
      try {
        observer?.({ method: method.toUpperCase(), url, status, traceId, spanId });
      } catch {
        // A report that fails must not fail the request it is about.
      }
    },
  };
};

const isAbort = (error: unknown, signal?: AbortSignal | null) => {
  const name = (error as { name?: unknown } | null)?.name;
  return name === "AbortError" || (signal?.aborted === true && name !== "TimeoutError");
};

/**
 * `fetch` for an API request that reads its own answer: a file, a stream, a
 * form or a refusal with more in it than `createApiClient` keeps. It answers
 * exactly as `fetch` does; use it, never `fetch`, for every `/api` request.
 */
export const apiFetch = async (url: string, init?: RequestInit): Promise<Response> => {
  const trace = traceRequest(init?.method ?? "GET", url);
  if (!trace.traceparent) return fetch(url, init);
  const headers = new Headers(init?.headers);
  headers.set("traceparent", trace.traceparent);
  let response: Response;
  try {
    response = await fetch(url, { ...init, headers });
  } catch (error) {
    if (!isAbort(error, init?.signal)) {
      if (typeof error === "object" && error !== null) networkFailures.add(error);
      trace.settled(0);
    }
    throw error;
  }
  trace.settled(response.status);
  return response;
};

const defaultOptions: Required<ApiClientOptions> = {
  resolveUrl: (url) => url,
  transformUrl: (url) => url,
  sessionNotFoundMeansExpired: true,
};

/** Reads a response body without consuming the response passed by the caller. */
export const readJson = async <T = unknown>(response: Response): Promise<T> => {
  return (await response.clone().json()) as T;
};

const normalizeFields = (fields: unknown): Record<string, string[]> | undefined => {
  if (!fields || typeof fields !== "object") return undefined;
  const normalized = Object.fromEntries(
    Object.entries(fields).flatMap(([field, messages]) => {
      const values = Array.isArray(messages) ? messages : [messages];
      const strings = values.filter((message): message is string => typeof message === "string");
      return strings.length > 0 ? [[field, strings]] : [];
    }),
  );
  return Object.keys(normalized).length > 0 ? normalized : undefined;
};

const asProblemDetails = (problem: unknown): ProblemDetails =>
  problem && typeof problem === "object" ? (problem as ProblemDetails) : {};

const problemMessage = (problem: unknown, status: number) => {
  const details = asProblemDetails(problem);
  const message = details.error?.message ?? details.detail ?? details.title;
  return typeof message === "string" ? message : `Request failed (HTTP ${status})`;
};

const apiError = (
  message: string,
  status: number,
  fields?: Record<string, string[]>,
  code?: string,
  problem?: Record<string, unknown>,
): ApiError => Object.assign(new Error(message), { status, fields, code, problem });

export const createApiClient = (clientOptions: ApiClientOptions = {}): ApiClient => {
  const options = { ...defaultOptions, ...clientOptions };
  let onUnauthorized: (() => void | Promise<void>) | undefined;
  let clearAuthState: () => void | Promise<void> = () => undefined;

  const requestUrl = (url: string) => {
    const transformedUrl = options.transformUrl(url);
    return transformedUrl.startsWith("/") ? options.resolveUrl(transformedUrl) : transformedUrl;
  };

  const request = async <T>(url: string, init: RequestOptions = {}): Promise<T> => {
    const { handleUnauthorized = true, ...fetchInit } = init;
    const headers = new Headers(fetchInit.headers);
    const response = await apiFetch(requestUrl(url), {
      ...fetchInit,
      headers,
      credentials: "include",
    });
    if (response.status === 401 && handleUnauthorized) {
      try {
        await clearAuthState();
      } finally {
        await onUnauthorized?.();
      }
    }
    if (response.ok) return response.status === 204 ? (undefined as T) : await readJson<T>(response);

    const problem = await readJson(response).catch(() => null);
    const details = asProblemDetails(problem);
    if (options.sessionNotFoundMeansExpired && url === "/api/v1/identity/session" && response.status === 404) {
      throw apiError("Your session has expired", 401);
    }
    if (response.status === 404) throw new NotFoundError(problemMessage(problem, response.status));
    const fields = normalizeFields(details.error?.fields ?? details.errors);
    if ((response.status === 400 || response.status === 409) && fields) {
      throw new ApiValidationError(
        problemMessage(problem, response.status),
        fields,
        response.status,
        details as Record<string, unknown>,
      );
    }
    // A nested `error.code` (the identity shape) wins; a problem document's
    // top-level `code` (the modules' conflict shape, any status) is the fallback.
    const code =
      typeof details.error?.code === "string"
        ? details.error.code
        : typeof details.code === "string"
          ? details.code
          : undefined;
    if (response.status === 409 && problem && typeof problem === "object" && typeof details.title === "string") {
      throw new ApiConflictError(problemMessage(problem, response.status), {
        title: details.title,
        detail: typeof details.detail === "string" ? details.detail : undefined,
        code,
        problem: problem as Record<string, unknown>,
      });
    }
    throw apiError(
      problemMessage(problem, response.status),
      response.status,
      fields,
      code,
      details as Record<string, unknown>,
    );
  };

  return {
    request,
    setAuthStateClearer: (clearer) => {
      clearAuthState = clearer ?? (() => undefined);
    },
    setUnauthorizedHandler: (handler) => {
      onUnauthorized = handler;
    },
  };
};
