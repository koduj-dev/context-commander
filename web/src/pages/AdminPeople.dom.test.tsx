import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { I18nProvider } from "../i18n";
import { AuthProvider } from "../app/auth";
import { CrumbsProvider } from "../app/crumbs";
import { PrefsProvider } from "../app/prefs";
import { ThemeProvider } from "../app/theme";
import { AdminPeople } from "./Administration";

type Call = { url: string; method: string; body?: string };

function renderPeople(revoked: number) {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      calls.push({ url, method: init?.method ?? "GET", body: init?.body as string | undefined });
      const json = (b: unknown) => new Response(JSON.stringify(b), { status: 200 });
      if (init?.method === "PUT") return json({ revoked_credentials: revoked });
      if (url.endsWith("/v1/me"))
        return json({
          principal_id: "pr-admin",
          kind: "user",
          email: "admin@example.test",
          is_installation_admin: true,
          has_password: true,
          signed_in_with: "password",
          signed_in_as_person: true,
        });
      if (url.includes("/v1/installation/users"))
        return json({
          items: [
            {
              id: "u-bob",
              email: "bob@example.test",
              display_name: "Bob",
              created_at: "2026-11-01T00:00:00Z",
              principal_id: "pr-bob",
            },
          ],
        });
      return json({ items: [] });
    }),
  );
  render(
    <I18nProvider>
      <PrefsProvider>
        <ThemeProvider>
          <AuthProvider>
            <MemoryRouter>
              <CrumbsProvider>
                <AdminPeople />
              </CrumbsProvider>
            </MemoryRouter>
          </AuthProvider>
        </ThemeProvider>
      </PrefsProvider>
    </I18nProvider>,
  );
  return calls;
}

async function reset(choice?: string) {
  fireEvent.click(await screen.findByRole("button", { name: "Set password" }));
  fireEvent.change(screen.getByLabelText("Set a password for Bob"), {
    target: { value: "a long temporary passphrase" },
  });
  if (choice) fireEvent.click(screen.getByRole("button", { name: choice }));
  const submit = screen.getAllByRole("button", { name: "Set password" }).at(-1);
  if (!submit) throw new Error("no submit button");
  fireEvent.click(submit);
}

afterEach(() => vi.unstubAllGlobals());

describe("an administrator resetting a password", () => {
  it("keeps the person's tokens and agents unless asked", async () => {
    const calls = renderPeople(0);
    await reset();
    await screen.findByText(/Password set\. Bob can sign in/);
    const put = calls.find((c) => c.method === "PUT");
    expect(JSON.parse(put?.body ?? "{}")).toEqual({
      password: "a long temporary passphrase",
      revoke_credentials: false,
    });
    expect(screen.queryByText(/were revoked/)).toBeNull();
  });

  it("can revoke them all, and says how many", async () => {
    const calls = renderPeople(3);
    await reset("Revoke them all");
    expect(
      await screen.findByText(/3 sessions, tokens, agents and passkeys were revoked/),
    ).toBeTruthy();
    await waitFor(() =>
      expect(
        JSON.parse(calls.find((c) => c.method === "PUT")?.body ?? "{}").revoke_credentials,
      ).toBe(true),
    );
  });
});
