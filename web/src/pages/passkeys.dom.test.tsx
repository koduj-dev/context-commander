import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import { I18nProvider } from "../i18n";
import { AuthProvider } from "../app/auth";
import { CrumbsProvider } from "../app/crumbs";
import { PrefsProvider } from "../app/prefs";
import { ThemeProvider } from "../app/theme";
import { fromBase64url, toBase64url } from "../lib/webauthn";
import { PasskeysPanel } from "./AccountSecurity";
import { SignIn } from "./SignIn";

// Passkeys in the interface (docs/adr/0047). The device is a stub; what is
// checked is that the screens ask for it only when they can, translate the
// server's options to what the browser takes, and send its answer back.

type Call = { url: string; method: string; body?: string };

const CHALLENGE = toBase64url(new Uint8Array([1, 2, 3, 4]).buffer);
const USER_ID = toBase64url(new Uint8Array([9, 9, 9]).buffer);

function bytes(s: string): number[] {
  return [...new Uint8Array(fromBase64url(s))];
}

function fakeCredential() {
  const buf = (n: number) => new Uint8Array([n, n]).buffer;
  return {
    id: "Y3JlZA",
    rawId: buf(7),
    type: "public-key",
    authenticatorAttachment: "platform",
    getClientExtensionResults: () => ({}),
    response: {
      clientDataJSON: buf(1),
      attestationObject: buf(2),
      authenticatorData: buf(3),
      signature: buf(4),
      userHandle: buf(5),
      getTransports: () => ["internal"],
    },
  };
}

function stubBrowser(supported: boolean) {
  const create = vi.fn(async () => fakeCredential());
  const get = vi.fn(async () => fakeCredential());
  if (supported) {
    vi.stubGlobal("PublicKeyCredential", function PublicKeyCredential() {});
    Object.defineProperty(navigator, "credentials", {
      value: { create, get },
      configurable: true,
    });
  } else {
    vi.stubGlobal("PublicKeyCredential", undefined);
  }
  return { create, get };
}

function stubServer(me: Record<string, unknown> | null, passkeys: unknown[] = []) {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? "GET";
      calls.push({ url, method, body: init?.body as string | undefined });
      const json = (b: unknown, status = 200) => new Response(JSON.stringify(b), { status });
      if (url.endsWith("/v1/me"))
        return me ? json(me) : json({ error: { code: "unauthorized" } }, 401);
      if (url.endsWith("/v1/auth/methods"))
        return json({ methods: [{ kind: "password" }, { kind: "passkey" }] });
      if (url.endsWith("/v1/setup/status")) return json({ needs_setup: false });
      const options = {
        publicKey: {
          challenge: CHALLENGE,
          rpId: "cc.example.test",
          rp: { id: "cc.example.test", name: "Context Commander" },
          user: { id: USER_ID, name: "ada@example.test", displayName: "Ada" },
          excludeCredentials: [{ id: CHALLENGE, type: "public-key" }],
        },
      };
      if (url.endsWith("/passkey/begin") || url.endsWith("/me/passkeys/begin"))
        return json({ ceremony: "cer-1", options });
      if (url.endsWith("/passkey/finish")) return json({ expires_at: "2026-12-01T20:00:00Z" });
      if (url.endsWith("/me/passkeys") && method === "POST")
        return json({ id: "pk-2", name: "Laptop", created_at: "2026-12-01T08:00:00Z" }, 201);
      if (url.endsWith("/me/passkeys")) return json(passkeys);
      if (method === "DELETE") return new Response(null, { status: 204 });
      return json({}, 404);
    }),
  );
  return calls;
}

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

const PERSON = {
  principal_id: "pr-1",
  kind: "user",
  email: "ada@example.test",
  display_name: "Ada",
  is_installation_admin: false,
  has_password: true,
  signed_in_with: "password",
  signed_in_as_person: true,
};

afterEach(() => vi.unstubAllGlobals());

describe("signing in with a passkey", () => {
  it("asks the device with the server's challenge and sends its answer back", async () => {
    const device = stubBrowser(true);
    const calls = stubServer(null);
    render(wrap(<SignIn />));
    fireEvent.click(await screen.findByRole("button", { name: "Sign in with a passkey" }));
    await waitFor(() => expect(calls.some((c) => c.url.endsWith("/passkey/finish"))).toBe(true));

    const asked = (device.get.mock.calls[0] as unknown[])[0] as {
      publicKey: { challenge: ArrayBuffer };
    };
    expect([...new Uint8Array(asked.publicKey.challenge)]).toEqual([1, 2, 3, 4]);
    const sent = JSON.parse(calls.find((c) => c.url.endsWith("/passkey/finish"))!.body!);
    expect(sent.ceremony).toBe("cer-1");
    expect(bytes(sent.credential.rawId)).toEqual([7, 7]);
    expect(bytes(sent.credential.response.signature)).toEqual([4, 4]);
    expect(bytes(sent.credential.response.userHandle)).toEqual([5, 5]);
  });

  it("is not offered by a browser that cannot use passkeys", async () => {
    stubBrowser(false);
    stubServer(null);
    render(wrap(<SignIn />));
    await screen.findByLabelText(/Email/);
    expect(screen.queryByRole("button", { name: "Sign in with a passkey" })).toBeNull();
  });
});

describe("the passkeys panel", () => {
  it("adds a passkey under the name given", async () => {
    const device = stubBrowser(true);
    const calls = stubServer(PERSON);
    render(wrap(<PasskeysPanel />));
    fireEvent.change(await screen.findByLabelText("Passkey name"), { target: { value: "Laptop" } });
    fireEvent.click(screen.getByRole("button", { name: "Add a passkey" }));
    await waitFor(() =>
      expect(calls.some((c) => c.method === "POST" && c.url.endsWith("/me/passkeys"))).toBe(true),
    );
    const asked = (device.create.mock.calls[0] as unknown[])[0] as {
      publicKey: { user: { id: ArrayBuffer }; excludeCredentials: { id: ArrayBuffer }[] };
    };
    expect([...new Uint8Array(asked.publicKey.user.id)]).toEqual([9, 9, 9]);
    expect([...new Uint8Array(asked.publicKey.excludeCredentials[0]!.id)]).toEqual([1, 2, 3, 4]);
    const sent = JSON.parse(
      calls.find((c) => c.method === "POST" && c.url.endsWith("/me/passkeys"))!.body!,
    );
    expect(sent.name).toBe("Laptop");
    expect(bytes(sent.credential.response.attestationObject)).toEqual([2, 2]);
    expect(sent.credential.response.transports).toEqual(["internal"]);
  });

  it("lists passkeys and removes one", async () => {
    stubBrowser(true);
    const calls = stubServer(PERSON, [
      {
        id: "pk-1",
        name: "YubiKey",
        created_at: "2026-11-01T00:00:00Z",
        last_used_at: null,
        synced: false,
      },
    ]);
    render(wrap(<PasskeysPanel />));
    expect(await screen.findByText("YubiKey")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Remove" }));
    await waitFor(() =>
      expect(calls.some((c) => c.method === "DELETE" && c.url.endsWith("/me/passkeys/pk-1"))).toBe(
        true,
      ),
    );
  });

  it("explains why a token session cannot add or remove one", async () => {
    stubBrowser(true);
    stubServer({ ...PERSON, signed_in_with: "token", signed_in_as_person: false }, [
      {
        id: "pk-1",
        name: "YubiKey",
        created_at: "2026-11-01T00:00:00Z",
        last_used_at: null,
        synced: true,
      },
    ]);
    render(wrap(<PasskeysPanel />));
    expect(await screen.findByText(/not an access token/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Add a passkey" })).toBeNull();
    expect((screen.getByRole("button", { name: "Remove" }) as HTMLButtonElement).disabled).toBe(
      true,
    );
    expect(screen.getByText("synced")).toBeTruthy();
  });

  it("is absent where the installation has no passkeys", async () => {
    stubBrowser(true);
    const fetched: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string) => {
        fetched.push(url);
        return url.endsWith("/v1/me")
          ? new Response(JSON.stringify(PERSON), { status: 200 })
          : new Response(JSON.stringify({ error: { code: "not_found" } }), { status: 404 });
      }),
    );
    // Checked after the list was asked for and answered, not before the
    // person is known, when the panel is empty for another reason.
    const { container } = render(wrap(<PasskeysPanel />));
    await waitFor(() => expect(fetched.some((u) => u.endsWith("/me/passkeys"))).toBe(true));
    await new Promise((r) => setTimeout(r, 50));
    expect(container.textContent).toBe("");
  });
});

describe("base64url", () => {
  it("round-trips bytes, including the ones base64 spells + and /", () => {
    const raw = new Uint8Array([0xfb, 0xff, 0xbf, 0x00, 0x01]);
    const s = toBase64url(raw.buffer);
    expect(s).not.toMatch(/[+/=]/);
    expect([...new Uint8Array(fromBase64url(s))]).toEqual([...raw]);
  });
});
