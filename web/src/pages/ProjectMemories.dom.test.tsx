import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { I18nProvider } from "../i18n";
import { AuthProvider } from "../app/auth";
import { CrumbsProvider } from "../app/crumbs";
import { PrefsProvider } from "../app/prefs";
import { ThemeProvider } from "../app/theme";
import { ProjectLayout } from "./ProjectLayout";
import { ProjectMemories, safeTicketURL } from "./ProjectMemories";

const now = new Date().toISOString();

const MEMORY = {
  id: "m-1",
  kind: "gotcha",
  status: "active",
  version: 1,
  title: "Webhook retries arrive out of order",
  body: "Sort by event_seq.",
  branch: "feature/webhooks",
  ticket_key: "PROJ-77",
  ticket_url: "https://tracker.example.test/PROJ-77",
  tags: ["webhooks"],
  assignee: "pr-a",
  created_by: "pr-a",
  created_at: now,
  updated_at: now,
};

const PEOPLE = { "pr-a": { kind: "user", name: "Alice" } };

type Call = { url: string; method: string; body?: string };

type Extra = { lineage?: unknown; versions?: unknown };

function stub(
  calls: Call[],
  memory: Record<string, unknown> = MEMORY,
  semantic = false,
  extra: Extra = {},
) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? "GET";
      calls.push({ url, method, body: init?.body as string | undefined });
      const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
      if (url.endsWith("/v1/me")) {
        return json({
          principal_id: "pr-me",
          kind: "user",
          email: "me@example.test",
          display_name: "Me",
          has_password: true,
        });
      }
      if (url.endsWith("/v1/projects/acme/work")) {
        return json({
          id: "p-1",
          namespace: "acme",
          slug: "work",
          name: "Work",
          visibility: "private",
        });
      }
      if (url.includes("/memories/facets")) {
        return json({
          kinds: ["decision", "finding", "gotcha", "note", "status", "other"],
          branches: ["feature/webhooks"],
          tickets: ["PROJ-77"],
          tags: ["webhooks"],
          assignees: ["pr-a"],
          people: PEOPLE,
          // What the server answers without an embedding provider.
          search_modes: semantic ? ["text", "semantic", "hybrid"] : ["text"],
          default_search_mode: semantic ? "hybrid" : "text",
        });
      }
      if (url.includes("/memories/search")) {
        const byMeaning = url.includes("mode=semantic");
        return json({
          items: [
            {
              ...memory,
              body: "",
              match: byMeaning ? "semantic" : "body",
              snippet: "Sort by event_seq.",
            },
          ],
          truncated: !byMeaning,
          mode: byMeaning ? "semantic" : "text",
          degraded: false,
          people: PEOPLE,
        });
      }
      if (url.includes("/memories/m-1/related")) {
        return json({
          items: [
            {
              ...MEMORY,
              id: "m-2",
              title: "Callbacks need idempotent handlers",
              body: "",
              match: "semantic",
              snippet: "Retries deliver twice.",
              score: 0.8,
            },
          ],
          truncated: false,
          mode: "semantic",
          people: PEOPLE,
        });
      }
      if (url.includes("/memories/supersessions/") && method === "POST") {
        return json({ id: "s-1", status: url.endsWith("/accept") ? "accepted" : "rejected" });
      }
      if (url.includes("/memories/m-1/lineage")) {
        return json(
          extra.lineage ?? { memories: [memory], links: [], truncated: false, people: PEOPLE },
        );
      }
      if (url.includes("/memories/m-1/versions")) {
        return json(
          extra.versions ?? {
            items: [{ ...memory, version: 1, current: true, written_by: "pr-a", written_at: now }],
            people: PEOPLE,
          },
        );
      }
      if (url.includes("/memories/m-1")) return json(memory);
      if (url.includes("/memories/") && method === "POST") return json(memory, 201);
      if (url.includes("/memories/")) return json({ items: [memory], people: PEOPLE });
      return new Response("{}", { status: 404 });
    }),
  );
}

function wrap() {
  return (
    <I18nProvider>
      <PrefsProvider>
        <ThemeProvider>
          <AuthProvider>
            <MemoryRouter initialEntries={["/p/acme/work/memories"]}>
              <CrumbsProvider>
                <Routes>
                  <Route path="/p/:namespace/:slug" element={<ProjectLayout />}>
                    <Route path="memories" element={<ProjectMemories />} />
                  </Route>
                </Routes>
              </CrumbsProvider>
            </MemoryRouter>
          </AuthProvider>
        </ThemeProvider>
      </PrefsProvider>
    </I18nProvider>
  );
}

afterEach(() => vi.unstubAllGlobals());

describe("the memories tab", () => {
  it("lists memories with their metadata and opens one with a safe ticket link", async () => {
    const calls: Call[] = [];
    stub(calls);
    render(wrap());

    expect(await screen.findByText("Webhook retries arrive out of order")).toBeTruthy();
    expect(screen.getAllByText("feature/webhooks").length).toBeGreaterThan(0);
    fireEvent.click(screen.getByRole("button", { name: "Open" }));

    const link = await screen.findByRole("link", { name: "PROJ-77" });
    expect(link.getAttribute("href")).toBe("https://tracker.example.test/PROJ-77");
    expect(link.getAttribute("rel")).toBe("noopener noreferrer");
    expect(link.getAttribute("target")).toBe("_blank");
    expect(screen.getByText("Sort by event_seq.")).toBeTruthy();
  });

  it("never renders a non-http ticket URL as a link", async () => {
    const calls: Call[] = [];
    stub(calls, { ...MEMORY, ticket_url: "javascript:alert(1)" });
    render(wrap());
    fireEvent.click(await screen.findByRole("button", { name: "Open" }));
    await screen.findByText("Sort by event_seq.");
    expect(screen.queryByRole("link", { name: "PROJ-77" })).toBeNull();
    expect(safeTicketURL("javascript:alert(1)")).toBeUndefined();
    expect(safeTicketURL("data:text/html,x")).toBeUndefined();
    expect(safeTicketURL("https://ok.example.test/x")).toBe("https://ok.example.test/x");
  });

  it("searches with the filters set and says when the answer was cut", async () => {
    const calls: Call[] = [];
    stub(calls);
    render(wrap());
    await screen.findByText("Webhook retries arrive out of order");

    fireEvent.change(screen.getByLabelText("Search memories"), { target: { value: "event_seq" } });
    fireEvent.click(screen.getByRole("button", { name: "Search" }));

    expect(
      await screen.findByText(
        "More memories may match than were searched. Add a filter or narrow the words.",
      ),
    ).toBeTruthy();
    const search = calls.find((c) => c.url.includes("/memories/search"));
    expect(search?.url).toContain("q=event_seq");
  });

  it("creates a memory with its branch, ticket and tags", async () => {
    const calls: Call[] = [];
    stub(calls);
    render(wrap());
    await screen.findByText("Webhook retries arrive out of order");

    fireEvent.click(screen.getByRole("button", { name: "New memory" }));
    fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Use event_seq" } });
    fireEvent.change(screen.getByRole("textbox", { name: "Branch" }), {
      target: { value: "main" },
    });
    fireEvent.change(screen.getByLabelText("Ticket key"), { target: { value: "PROJ-1" } });
    fireEvent.change(screen.getByLabelText("Tags, separated by commas"), {
      target: { value: "Webhooks, queue" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save memory" }));

    await waitFor(() => expect(calls.some((c) => c.method === "POST")).toBe(true));
    const body = JSON.parse(calls.find((c) => c.method === "POST")!.body!);
    expect(body).toMatchObject({
      title: "Use event_seq",
      branch: "main",
      ticket_key: "PROJ-1",
      tags: ["Webhooks", "queue"],
      kind: "note",
    });
  });

  it("edits a memory, sending only what changed and the version it was opened at", async () => {
    const calls: Call[] = [];
    stub(calls, { ...MEMORY, version: 4 });
    render(wrap());
    fireEvent.click(await screen.findByRole("button", { name: "Open" }));
    fireEvent.click(await screen.findByRole("button", { name: "Edit" }));

    fireEvent.change(screen.getByLabelText("Title"), {
      target: { value: "Retries are unordered" },
    });
    fireEvent.change(screen.getByRole("textbox", { name: "Branch" }), { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

    await waitFor(() => expect(calls.some((c) => c.method === "PATCH")).toBe(true));
    const patch = calls.find((c) => c.method === "PATCH")!;
    expect(patch.url).toContain("/memories/m-1");
    expect(JSON.parse(patch.body!)).toEqual({
      expected_version: 4,
      title: "Retries are unordered",
      branch: "",
    });
  });

  it("renders the body as Markdown and never as markup", async () => {
    const calls: Call[] = [];
    stub(calls, {
      ...MEMORY,
      body: "## Why\n\n- **sorted** by `event_seq`\n- <img src=x onerror=alert(1)>\n\n[x](javascript:alert(1))",
    });
    const { container } = render(wrap());
    fireEvent.click(await screen.findByRole("button", { name: "Open" }));

    expect(await screen.findByRole("heading", { name: "Why" })).toBeTruthy();
    expect(container.querySelector(".prose strong")?.textContent).toBe("sorted");
    expect(container.querySelector(".prose code")?.textContent).toBe("event_seq");
    expect(container.querySelector(".prose img")).toBeNull();
    expect(screen.getByText("<img src=x onerror=alert(1)>")).toBeTruthy();
    expect(screen.queryByRole("link", { name: "x" })).toBeNull();
  });

  it("offers no search mode and no related memories when the server has no semantic search", async () => {
    const calls: Call[] = [];
    stub(calls);
    render(wrap());
    fireEvent.click(await screen.findByRole("button", { name: "Open" }));
    await screen.findByText("Sort by event_seq.");
    expect(screen.queryByRole("group", { name: "Search by" })).toBeNull();
    expect(screen.queryByText("Related memories")).toBeNull();
    expect(calls.some((c) => c.url.includes("/related"))).toBe(false);
  });

  it("searches by meaning and shows related memories when the server has semantic search", async () => {
    const calls: Call[] = [];
    stub(calls, MEMORY, true);
    render(wrap());
    await screen.findByText("Webhook retries arrive out of order");

    const modes = await screen.findByRole("group", { name: "Search by" });
    expect(modes.querySelectorAll("button").length).toBe(3);
    fireEvent.click(screen.getByRole("button", { name: "Similar meaning" }));
    fireEvent.change(screen.getByLabelText("Search memories"), {
      target: { value: "zpětné volání" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Search" }));
    expect(
      await screen.findByText("Similar meaning", { selector: ".badge, .badge *" }),
    ).toBeTruthy();
    const search = calls.find((c) => c.url.includes("/memories/search"));
    expect(search?.url).toContain("mode=semantic");

    fireEvent.click(screen.getByRole("button", { name: "Open" }));
    expect(await screen.findByText("Related memories")).toBeTruthy();
    expect(await screen.findByText("Callbacks need idempotent handlers")).toBeTruthy();
  });

  it("shows what replaced what, lets a person accept a proposal, keeps every version and offers no delete", async () => {
    const calls: Call[] = [];
    const decision = { ...MEMORY, kind: "decision", title: "Use MySQL", version: 2 };
    stub(calls, decision, false, {
      lineage: {
        memories: [
          {
            id: "m-1",
            kind: "decision",
            status: "active",
            title: "Use MySQL",
            created_by: "pr-a",
            created_at: now,
          },
          {
            id: "m-9",
            kind: "decision",
            status: "active",
            title: "Use Postgres",
            created_by: "pr-a",
            created_at: now,
          },
        ],
        links: [
          {
            id: "s-1",
            old: "m-1",
            new: "m-9",
            status: "proposed",
            reason: "We need JSON operators",
            created_by: "pr-a",
            created_by_agent: "claude-laptop",
            created_at: now,
          },
        ],
        truncated: false,
        people: PEOPLE,
      },
      versions: {
        items: [
          {
            ...decision,
            version: 2,
            current: true,
            title: "Use MySQL",
            written_by: "pr-a",
            written_at: now,
          },
          {
            ...decision,
            version: 1,
            title: "Use MySQL 5",
            body: "The old text",
            written_by: "pr-a",
            written_at: now,
          },
        ],
        people: PEOPLE,
      },
    });
    render(wrap());
    fireEvent.click(await screen.findByRole("button", { name: "Open" }));

    expect(await screen.findByText("“Use MySQL” replaced by “Use Postgres”")).toBeTruthy();
    expect(screen.getByText("We need JSON operators")).toBeTruthy();
    expect(screen.getByText(/Alice · claude-laptop/)).toBeTruthy();
    expect(screen.getByText("Proposed")).toBeTruthy();

    // The earlier version and its text.
    expect(await screen.findByText("Use MySQL 5")).toBeTruthy();
    fireEvent.click(screen.getAllByRole("button", { name: "Show text" }).at(-1)!);
    expect(await screen.findByText("The old text")).toBeTruthy();

    // Nothing offers to delete a memory (docs/adr/0045).
    expect(screen.queryByRole("button", { name: /delete/i })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "Accept" }));
    await waitFor(() =>
      expect(
        calls.some(
          (c) => c.method === "POST" && c.url.endsWith("/memories/supersessions/s-1/accept"),
        ),
      ).toBe(true),
    );
  });

  it("replaces a memory only with a reason", async () => {
    const calls: Call[] = [];
    stub(calls);
    render(wrap());
    fireEvent.click(await screen.findByRole("button", { name: "Open" }));
    fireEvent.click(await screen.findByRole("button", { name: "Replace with a newer memory" }));
    // The only other memory is the one open, so there is nothing to pick.
    expect(await screen.findByText(/No other active memory can replace this one/)).toBeTruthy();
    expect(calls.some((c) => c.url.includes("/supersede"))).toBe(false);
  });
});
