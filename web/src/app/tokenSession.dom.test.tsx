import { render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { App } from "../App";
import { I18nProvider } from "../i18n";
import { AuthProvider } from "./auth";
import { CrumbsProvider } from "./crumbs";
import { PrefsProvider } from "./prefs";
import { ThemeProvider } from "./theme";

// A session exchanged for an access token works, but cannot approve, accept
// or delete (docs/adr/0046). The interface says so up front rather than
// letting someone find out from a refusal.
function renderAs(me: Record<string, unknown>, path = "/") {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      const json = (b: unknown) => new Response(JSON.stringify(b), { status: 200 });
      if (url.endsWith("/v1/me"))
        return json({
          principal_id: "pr-1",
          kind: "user",
          display_name: "Ada",
          email: "ada@example.test",
          is_installation_admin: false,
          ...me,
        });
      if (url.endsWith("/v1/me/projects") || url.endsWith("/v1/me/handoffs")) return json([]);
      if (url.includes("/v1/me/sessions") || url.includes("/v1/me/storage")) return json([]);
      return json({ items: [] });
    }),
  );
  render(
    <I18nProvider>
      <PrefsProvider>
        <ThemeProvider>
          <AuthProvider>
            <MemoryRouter initialEntries={[path]}>
              <CrumbsProvider>
                <App />
              </CrumbsProvider>
            </MemoryRouter>
          </AuthProvider>
        </ThemeProvider>
      </PrefsProvider>
    </I18nProvider>,
  );
}

afterEach(() => vi.unstubAllGlobals());

const NOTE = /You signed in with an access token/;

describe("a session from an access token", () => {
  it("is told that approving needs a real sign-in", async () => {
    renderAs({ has_password: true, signed_in_with: "token", signed_in_as_person: false });
    expect(await screen.findByText(NOTE)).toBeTruthy();
  });

  it("is not warned about after a password sign-in", async () => {
    renderAs({ has_password: true, signed_in_with: "password", signed_in_as_person: true });
    await screen.findByRole("navigation");
    await waitFor(() => expect(screen.queryByText(NOTE)).toBeNull());
  });

  it("is not offered a first password, and is told who can set one", async () => {
    renderAs(
      { has_password: false, signed_in_with: "token", signed_in_as_person: false },
      "/preferences",
    );
    expect(await screen.findByText(/Ask an administrator to set one for you/)).toBeTruthy();
    expect(screen.queryByLabelText("New password")).toBeNull();
  });

  it("a person without a password may set one", async () => {
    renderAs(
      { has_password: false, signed_in_with: "oidc", signed_in_as_person: true },
      "/preferences",
    );
    expect(await screen.findByLabelText("New password")).toBeTruthy();
    expect(screen.queryByText(/Ask an administrator to set one for you/)).toBeNull();
  });
});
