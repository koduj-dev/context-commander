/**
 * Passkeys in the browser (docs/adr/0047).
 *
 * The server sends WebAuthn options as JSON with binary fields in base64url,
 * and wants the device's answer back the same way. The browser's API takes
 * and returns ArrayBuffers. These two functions translate, written out
 * rather than left to `PublicKeyCredential.parse…FromJSON`, which not every
 * browser this interface supports has yet.
 */

/** Whether this browser can use passkeys at all. */
export function passkeysSupported(): boolean {
  return (
    typeof window !== "undefined" &&
    typeof window.PublicKeyCredential === "function" &&
    typeof navigator !== "undefined" &&
    !!navigator.credentials
  );
}

export function fromBase64url(s: string): ArrayBuffer {
  const b64 = s
    .replace(/-/g, "+")
    .replace(/_/g, "/")
    .padEnd(Math.ceil(s.length / 4) * 4, "=");
  const bin = atob(b64);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out.buffer;
}

export function toBase64url(buf: ArrayBuffer): string {
  const bytes = new Uint8Array(buf);
  let bin = "";
  for (const b of bytes) bin += String.fromCharCode(b);
  return btoa(bin).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

type Descriptor = { id: string; type: string; transports?: string[] };

type ServerOptions = {
  publicKey: Record<string, unknown> & {
    challenge: string;
    user?: { id: string; name: string; displayName: string };
    excludeCredentials?: Descriptor[];
    allowCredentials?: Descriptor[];
  };
};

function descriptors(list?: Descriptor[]): PublicKeyCredentialDescriptor[] | undefined {
  return list?.map((d) => ({
    ...d,
    type: "public-key" as const,
    id: fromBase64url(d.id),
    transports: d.transports as AuthenticatorTransport[] | undefined,
  }));
}

function credentialJSON(cred: PublicKeyCredential): unknown {
  const r = cred.response as AuthenticatorAttestationResponse & AuthenticatorAssertionResponse;
  const response: Record<string, unknown> = { clientDataJSON: toBase64url(r.clientDataJSON) };
  if ("attestationObject" in r && r.attestationObject) {
    response.attestationObject = toBase64url(r.attestationObject);
    if (typeof r.getTransports === "function") response.transports = r.getTransports();
  }
  if ("authenticatorData" in r && r.authenticatorData) {
    response.authenticatorData = toBase64url(r.authenticatorData);
    response.signature = toBase64url(r.signature);
    if (r.userHandle) response.userHandle = toBase64url(r.userHandle);
  }
  return {
    id: cred.id,
    rawId: toBase64url(cred.rawId),
    type: cred.type,
    authenticatorAttachment: cred.authenticatorAttachment ?? undefined,
    clientExtensionResults: cred.getClientExtensionResults(),
    response,
  };
}

/** Asks the device to create a passkey; returns its answer as the server wants it. */
export async function createPasskey(options: unknown): Promise<unknown> {
  const pk = (options as ServerOptions).publicKey;
  const user = pk.user!;
  const cred = (await navigator.credentials.create({
    publicKey: {
      ...(pk as unknown as PublicKeyCredentialCreationOptions),
      challenge: fromBase64url(pk.challenge),
      user: { ...user, id: fromBase64url(user.id) },
      excludeCredentials: descriptors(pk.excludeCredentials),
    },
  })) as PublicKeyCredential | null;
  if (!cred) throw new DOMException("no passkey was created", "NotAllowedError");
  return credentialJSON(cred);
}

/** Asks the device to sign in with one of its passkeys. */
export async function getPasskey(options: unknown): Promise<unknown> {
  const pk = (options as ServerOptions).publicKey;
  const cred = (await navigator.credentials.get({
    publicKey: {
      ...(pk as unknown as PublicKeyCredentialRequestOptions),
      challenge: fromBase64url(pk.challenge),
      allowCredentials: descriptors(pk.allowCredentials),
    },
  })) as PublicKeyCredential | null;
  if (!cred) throw new DOMException("no passkey was chosen", "NotAllowedError");
  return credentialJSON(cred);
}
