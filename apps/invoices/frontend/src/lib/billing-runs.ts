import { invoicesCatalog } from "../i18n";

/** A translation function, as `useI18n` hands one out. */
type Translate = (key: string, values?: Record<string, unknown>) => string;

/** What a billing run of orders takes (scheduled billing design SB6), in the order the dialog offers them. */
export const billingRunDocuments = ["all", "orders", "subscriptions"] as const;
export type BillingRunDocuments = (typeof billingRunDocuments)[number];

/** How often a page showing a run the worker is still carrying reads it again. */
export const BILLING_RUN_POLL_MS = 5000;

export const runStatusColour: Record<string, string> = {
  queued: "gray",
  running: "blue",
  done: "green",
  cancelled: "dark",
};

export const itemStatusColour: Record<string, string> = {
  queued: "gray",
  drafted: "blue",
  issued: "green",
  skipped: "yellow",
  failed: "red",
  cancelled: "dark",
};

/** A run's status in words, or the status itself when this version has no words for it. */
export const runStatusWords = (status: string, t: Translate) =>
  `billingRun.status.${status}` in invoicesCatalog.en ? t(`billingRun.status.${status}`) : status;

/** An item's status in words, or the status itself. */
export const itemStatusWords = (status: string, t: Translate) =>
  `billingRun.itemStatus.${status}` in invoicesCatalog.en ? t(`billingRun.itemStatus.${status}`) : status;

/**
 * Why an item was skipped or failed, in words: the run's own wording
 * (`billingRun.code.<code>`) first, the module's `refusal.<code>` next — an
 * issue refusal is the issue's own —, and the code itself otherwise.
 */
export const itemCodeWords = (code: string, t: Translate) => {
  if (`billingRun.code.${code}` in invoicesCatalog.en) return t(`billingRun.code.${code}`);
  if (`refusal.${code}` in invoicesCatalog.en) return t(`refusal.${code}`);
  return t("billingRun.codeUnknown", { code });
};

/** What a run takes — `consumption`, or a run of orders' documents, all when it names none this version knows. */
const runTakes = (run: { source: string; documents?: string }): "consumption" | BillingRunDocuments =>
  run.source === "orders" ? (billingRunDocuments.find((d) => d === run.documents) ?? "all") : "consumption";

/** What a run invoices, in a word or two: the list's column and the run's page. */
export const runTakesWords = (run: { source: string; documents?: string }, t: Translate) =>
  t(`billingRun.takes.${runTakes(run)}`);

/** The run's through date as a sentence, by what it takes. */
export const runThroughWords = (run: { source: string; documents?: string }, date: string, t: Translate) =>
  t(`billingRun.throughLine.${runTakes(run)}`, { date });
