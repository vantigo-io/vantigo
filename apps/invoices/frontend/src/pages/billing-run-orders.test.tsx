import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { setLanguagePreference } from "@vantigo/frontend-shell";
import { afterEach, describe, expect, it, vi } from "vitest";
import { jsonResponse, path, refusal, sent } from "../test/api";
import { billingServer } from "../test/billing-server";
import { stubFetch } from "../test/fetch";
import { billingRun, pageOf } from "../test/fixtures";
import { renderAtHost, renderRoute } from "../test/route-tree";
import { NewBillingRunModal } from "./-new-billing-run-modal";

const run = {
  id: 8,
  through: "2026-09-30",
  issue: false,
  source: "orders",
  combine: true,
  status: "queued",
  customers: 1,
  counts: { queued: 1, drafted: 0, issued: 0, skipped: 0, failed: 0, cancelled: 0 },
  createdAt: "2026-09-12T08:00:00Z",
  createdByUserId: "00000000-0000-0000-0000-000000000001",
};

/** The dialog's fetch fake: the new run's POST, answered by `answer`. */
const stubCreate = (answer: () => Response = () => jsonResponse(201, run)) =>
  stubFetch((input: RequestInfo | URL, init?: RequestInit) =>
    path(input) === "/api/v1/invoices/billing-runs" && init?.method === "POST"
      ? answer()
      : new Response(null, { status: 404 }),
  );

describe("a billing run of orders", () => {
  afterEach(() => setLanguagePreference("auto"));

  it("offers the orders source only with Orders on, and sends it with combine", async () => {
    const fetchMock = stubFetch((input: RequestInfo | URL, init?: RequestInit) =>
      path(input) === "/api/v1/invoices/billing-runs" && init?.method === "POST"
        ? jsonResponse(201, run)
        : new Response(null, { status: 404 }),
    );
    renderAtHost(<NewBillingRunModal today="2026-09-12" canIssue={false} ordersEnabled onClose={vi.fn()} />);

    await userEvent.click(await screen.findByRole("radio", { name: "Orders" }));
    expect(screen.getByRole("textbox", { name: "Orders delivered and periods due on or before" })).toBeInTheDocument();
    await userEvent.click(
      screen.getByRole("checkbox", { name: "Combine a customer's orders and subscriptions (combined invoice)" }),
    );
    await userEvent.click(screen.getByRole("button", { name: "Start the run" }));

    await waitFor(() =>
      expect(sent(fetchMock, "POST").body).toEqual({
        issue: false,
        source: "orders",
        documents: "all",
        combine: true,
        through: "2026-09-12",
      }),
    );
  });

  it("is consumption only while Orders is off", async () => {
    stubFetch(() => new Response(null, { status: 404 }));
    renderAtHost(<NewBillingRunModal today="2026-09-12" canIssue={false} onClose={vi.fn()} />);

    expect(await screen.findByRole("button", { name: "Start the run" })).toBeInTheDocument();
    expect(screen.queryByRole("radio", { name: "Orders" })).not.toBeInTheDocument();
  });

  it("offers orders and subscriptions apart, and sends the one chosen", async () => {
    const fetchMock = stubCreate();
    renderAtHost(<NewBillingRunModal today="2026-09-12" canIssue={false} ordersEnabled onClose={vi.fn()} />);

    expect(screen.queryByRole("radiogroup", { name: "Orders, subscriptions or both" })).not.toBeInTheDocument();
    await userEvent.click(await screen.findByRole("radio", { name: "Orders" }));
    const choice = screen.getByRole("radiogroup", { name: "Orders, subscriptions or both" });
    expect(within(choice).getByRole("radio", { name: "Orders and subscriptions" })).toBeChecked();

    await userEvent.click(within(choice).getByRole("radio", { name: "Orders only" }));
    expect(screen.getByRole("textbox", { name: "Orders delivered on or before" })).toBeInTheDocument();
    expect(
      screen.getByRole("checkbox", { name: "Combine a customer's orders (combined invoice)" }),
    ).toBeInTheDocument();

    await userEvent.click(within(choice).getByRole("radio", { name: "Subscriptions only" }));
    expect(screen.getByRole("textbox", { name: "Subscription periods due on or before" })).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Start the run" }));

    await waitFor(() =>
      expect(sent(fetchMock, "POST").body).toEqual({
        issue: false,
        source: "orders",
        documents: "subscriptions",
        combine: false,
        through: "2026-09-12",
      }),
    );
  });

  it("does not send the choice with consumption", async () => {
    const fetchMock = stubCreate();
    renderAtHost(<NewBillingRunModal today="2026-09-12" canIssue={false} ordersEnabled onClose={vi.fn()} />);

    await userEvent.click(await screen.findByRole("radio", { name: "Orders" }));
    await userEvent.click(screen.getByRole("radio", { name: "Subscriptions only" }));
    await userEvent.click(screen.getByRole("radio", { name: "Consumption" }));
    await userEvent.click(screen.getByRole("button", { name: "Start the run" }));

    await waitFor(() => expect(sent(fetchMock, "POST").body).toEqual({ issue: false, through: "2026-09-12" }));
  });

  it("says nothing is due of what was chosen, in Norwegian", async () => {
    setLanguagePreference("nb");
    stubCreate(() => refusal(409, "no_orders_due"));
    renderAtHost(<NewBillingRunModal today="2026-09-12" canIssue={false} ordersEnabled onClose={vi.fn()} />);

    await userEvent.click(await screen.findByRole("radio", { name: "Ordre" }));
    await userEvent.click(screen.getByRole("button", { name: "Start kjøringen" }));
    expect(
      await screen.findByText("Ingen ordrelinje eller abonnementsperiode gjenstår å fakturere til og med den dagen."),
    ).toBeInTheDocument();

    await userEvent.click(screen.getByRole("radio", { name: "Bare abonnement" }));
    await userEvent.click(screen.getByRole("button", { name: "Start kjøringen" }));
    expect(
      await screen.findByText("Ingen kunde har abonnementsperioder som gjenstår å fakturere til og med den dagen."),
    ).toBeInTheDocument();
  });

  it.each([
    ["en", "What", ["Consumption", "Orders and subscriptions", "Orders", "Subscriptions"]],
    ["nb", "Hva", ["Forbruk", "Ordre og abonnement", "Ordre", "Abonnement"]],
  ] as const)("lists what each run invoices (%s)", async (language, heading, words) => {
    setLanguagePreference(language);
    billingServer({
      answers: {
        "GET /api/v1/invoices/billing-runs": jsonResponse(
          200,
          pageOf([
            billingRun({ id: 1 }),
            // A run of orders without a choice takes both.
            billingRun({ id: 2, source: "orders" }),
            billingRun({ id: 3, source: "orders", documents: "orders" }),
            billingRun({ id: 4, source: "orders", documents: "subscriptions" }),
          ]),
        ),
      },
    });
    renderRoute("/invoices/billing-runs");

    expect(await screen.findByRole("columnheader", { name: heading })).toBeInTheDocument();
    for (const [i, word] of words.entries()) {
      expect(within(screen.getByTestId(`billing-run-${i + 1}`)).getByText(word)).toBeInTheDocument();
    }
  });

  it.each([
    [
      "en",
      "What to invoice: Subscriptions.",
      "Subscription periods due on or before Aug 31, 2026.",
      "What is left to invoice through the run's day is on draft invoices already. Issue or delete those drafts.",
    ],
    [
      "nb",
      "Hva som faktureres: Abonnement.",
      /^Abonnementsperioder til fakturering på eller før 31\. aug/,
      "Det som er igjen å fakturere til og med kjøringens dag, ligger allerede på fakturautkast. Utsted eller slett de utkastene.",
    ],
  ] as const)("says on the run's page what it invoices, and why drafts held a customer back (%s)", async (...row) => {
    const [language, takes, through, held] = row;
    setLanguagePreference(language);
    const item = {
      id: 75,
      customerId: 2001,
      status: "skipped",
      attempts: 0,
      invoices: [],
      code: "consumption_held_by_drafts",
    };
    billingServer({
      answers: {
        "GET /api/v1/invoices/billing-runs/7": jsonResponse(200, {
          run: billingRun({ source: "orders", documents: "subscriptions" }),
          items: [item],
          pagination: pageOf([item]).pagination,
        }),
      },
    });
    renderRoute("/invoices/billing-runs/7");

    expect(await screen.findByText(takes)).toBeInTheDocument();
    expect(screen.getByText(through)).toBeInTheDocument();
    expect(screen.getByText(held)).toBeInTheDocument();
  });
});
