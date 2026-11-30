import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import { I18nProvider } from "../i18n";
import { AuthProvider } from "../app/auth";
import { CrumbsProvider } from "../app/crumbs";
import { PrefsProvider } from "../app/prefs";
import { ThemeProvider } from "../app/theme";
import { Agents } from "./Agents";

const ME = {
  principal_id: "pr-1",
  kind: "user",
  email: "filip@example.test",
  display_name: "Filip",
  is_installation_admin: false,
  has_password: true,
};

type Call = { url: string; method: string; body?: string };

function wrap(children: ReactNode) {
  return (
    <I18nProvider>
      <PrefsProvider>
        <ThemeProvider>
          <AuthProvider>
            <MemoryRouter>
              <CrumbsProvider>{children}</CrumbsProvider>
            </MemoryRouter>
          </AuthProvider>
        </ThemeProvider>
      </PrefsProvider>
    </I18nProvider>
  );
}

describe("my agents", () => {
  it("creates an agent and hands over a ready command with its token", async () => {
    const calls: Call[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string, init?: RequestInit) => {
        const method = init?.method ?? "GET";
        calls.push({ url, method, body: init?.body as string | undefined });
        if (url.endsWith("/v1/me")) return new Response(JSON.stringify(ME), { status: 200 });
        if (url.endsWith("/v1/me/agents") && method === "POST")
          return new Response(
            JSON.stringify({
              id: "ag-1",
              name: "claude-laptop",
              created_at: "2026-11-30T10:00:00Z",
              token: "cc_secret_token",
            }),
            { status: 201 },
          );
        if (url.endsWith("/v1/me/agents"))
          return new Response(JSON.stringify({ items: [] }), { status: 200 });
        return new Response("{}", { status: 404 });
      }),
    );
    render(wrap(<Agents />));

    await waitFor(() => screen.getByText("No agents yet"));
    fireEvent.change(screen.getByLabelText("Agent name"), { target: { value: " claude-laptop " } });
    fireEvent.click(screen.getAllByText("New agent").at(-1)!.closest("button")!);

    await waitFor(() => screen.getByText("claude-laptop is ready"));
    const post = calls.find((c) => c.method === "POST")!;
    expect(JSON.parse(post.body!).name).toBe("claude-laptop");
    expect(
      screen.getByText(
        /claude mcp add --transport http context-commander .*\/mcp --header "Authorization: Bearer cc_secret_token"/,
      ),
    ).toBeTruthy();
  });
});
