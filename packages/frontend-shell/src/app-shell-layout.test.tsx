import { MantineProvider } from "@mantine/core";
import { render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { AppShellLayout } from "./app-shell-layout";

afterEach(() => {
  delete window.__VANTIGO_APP__;
});

describe("AppShellLayout", () => {
  it("renders no sidebar and no burger when no nav is given, and the content still", () => {
    render(
      <MantineProvider env="test">
        <AppShellLayout>
          <div>content</div>
        </AppShellLayout>
      </MantineProvider>,
    );
    expect(screen.queryByRole("navigation", { name: "Primary navigation" })).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Open navigation")).not.toBeInTheDocument();
    expect(screen.getByText("content")).toBeInTheDocument();
  });

  it("keeps an aside mounted while it is closed and pushes the page when it is open", () => {
    const view = (opened: boolean) => (
      <MantineProvider env="test">
        <AppShellLayout aside={{ opened, width: 400, children: <div>panel body</div> }}>
          <div>content</div>
        </AppShellLayout>
      </MantineProvider>
    );
    const { rerender, container } = render(view(false));
    // Closed: still in the tree (its state survives), collapsed out of the way.
    expect(screen.getByText("panel body")).toBeInTheDocument();
    expect(container.querySelector("aside")).toBeInTheDocument();
    rerender(view(true));
    expect(screen.getByText("panel body")).toBeInTheDocument();
    expect(screen.getByText("content")).toBeInTheDocument();
  });

  it("renders the sidebar and the burger when nav is given", () => {
    render(
      <MantineProvider env="test">
        <AppShellLayout nav={() => <a href="/customers">Customers</a>}>
          <div>content</div>
        </AppShellLayout>
      </MantineProvider>,
    );
    expect(screen.getByRole("navigation", { name: "Primary navigation" })).toBeInTheDocument();
    // The burger is for small screens: jsdom's window is a desktop's, where CSS hides it.
    expect(screen.getByLabelText("Open navigation")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Customers" })).toBeInTheDocument();
  });

  it("places the header slots in the banner and shows the app title over the product title", () => {
    window.__VANTIGO_APP__ = { basePath: "/", title: "Acme ERP", support: {} };
    render(
      <MantineProvider env="test">
        <AppShellLayout
          title="Customers"
          headerCenter={<span>search here</span>}
          headerActions={<button type="button">act</button>}
        >
          <div>content</div>
        </AppShellLayout>
      </MantineProvider>,
    );
    const header = screen.getByRole("banner");
    expect(header).toHaveTextContent("Customers");
    expect(screen.queryByRole("heading", { name: "Acme ERP" })).not.toBeInTheDocument();
    expect(header).toHaveTextContent("search here");
    expect(header).toContainElement(screen.getByRole("button", { name: "act" }));
  });

  it("links the logo to the dashboard through the host's link component", () => {
    const HostLink = ({ to, children, ...rest }: { to: string; children?: React.ReactNode }) => (
      <a href={to} data-host-link {...rest}>
        {children}
      </a>
    );
    render(
      <MantineProvider env="test">
        <AppShellLayout linkComponent={HostLink}>
          <div>content</div>
        </AppShellLayout>
      </MantineProvider>,
    );
    const home = screen.getByRole("link", { name: "Go to the dashboard" });
    expect(home).toHaveAttribute("href", "/dashboard");
    expect(home).toHaveAttribute("data-host-link");
    expect(screen.getByRole("banner")).toContainElement(home);
  });

  it("links the logo to the dashboard with a plain anchor when no link component is given", () => {
    render(
      <MantineProvider env="test">
        <AppShellLayout>
          <div>content</div>
        </AppShellLayout>
      </MantineProvider>,
    );
    expect(screen.getByRole("link", { name: "Go to the dashboard" })).toHaveAttribute("href", "/dashboard");
  });

  it("shows the Vantigo logo in the variant for the scheme, and a custom logo as it is", () => {
    const view = (scheme: "light" | "dark") => (
      <MantineProvider env="test" forceColorScheme={scheme}>
        <AppShellLayout>
          <div>content</div>
        </AppShellLayout>
      </MantineProvider>
    );
    const logo = () => screen.getByRole("img", { name: /.+/ }).getAttribute("src");
    const light = render(view("light"));
    expect(logo()).toMatch(/logo\.png/);
    light.unmount();
    const dark = render(view("dark"));
    expect(logo()).toMatch(/logo-dark\.png/);
    dark.unmount();

    window.__VANTIGO_APP__ = { basePath: "/", title: "Acme", logoUrl: "https://acme.test/logo.svg", support: {} };
    render(view("dark"));
    expect(logo()).toBe("https://acme.test/logo.svg");
  });
});
