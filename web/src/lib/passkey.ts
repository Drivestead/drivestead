// The browser side of passkeys (WebAuthn). The server sends options with
// binary fields as base64url; the browser's answer goes back the same way.
// Done by hand because parseCreationOptionsFromJSON isn't in every browser.
import { post } from "@/lib/api";
import { fromBase64url, toBase64url } from "@/lib/base64url";

type Ceremony = { challenge: string; options: { publicKey: Record<string, unknown> } };
type Descriptor = { id: string; type: string; transports?: string[] };

export const passkeysSupported = () => typeof window.PublicKeyCredential === "function" && !!navigator.credentials;

const descriptors = (list: unknown) =>
  ((list as Descriptor[] | undefined) ?? []).map((d) => ({ ...d, id: fromBase64url(d.id) })) as PublicKeyCredentialDescriptor[];

/** Turn the browser's "cancelled" errors into something readable. */
function explain(e: unknown): never {
  if (e instanceof DOMException) {
    if (e.name === "NotAllowedError" || e.name === "AbortError") throw new Error("The passkey request was cancelled or timed out.");
    if (e.name === "InvalidStateError") throw new Error("This device already has a passkey for your account.");
  }
  throw e;
}

async function assert(c: Ceremony) {
  const o = c.options.publicKey;
  const options = {
    ...o, challenge: fromBase64url(o.challenge as string), allowCredentials: descriptors(o.allowCredentials),
  } as PublicKeyCredentialRequestOptions;
  const cred = (await navigator.credentials.get({ publicKey: options }).catch(explain)) as PublicKeyCredential | null;
  if (!cred) throw new Error("No passkey was chosen.");
  const r = cred.response as AuthenticatorAssertionResponse;
  return {
    id: cred.id, rawId: toBase64url(cred.rawId), type: cred.type,
    response: {
      clientDataJSON: toBase64url(r.clientDataJSON),
      authenticatorData: toBase64url(r.authenticatorData),
      signature: toBase64url(r.signature),
      userHandle: r.userHandle ? toBase64url(r.userHandle) : undefined,
    },
  };
}

export async function registerPasskey(password: string, name: string): Promise<void> {
  const c = await post<Ceremony>("api/account/passkeys/register/begin", { password });
  const o = c.options.publicKey;
  const user = o.user as { id: string; name: string; displayName: string };
  const options = {
    ...o,
    challenge: fromBase64url(o.challenge as string),
    user: { ...user, id: fromBase64url(user.id) },
    excludeCredentials: descriptors(o.excludeCredentials),
  } as unknown as PublicKeyCredentialCreationOptions;
  const cred = (await navigator.credentials.create({ publicKey: options }).catch(explain)) as PublicKeyCredential | null;
  if (!cred) throw new Error("No passkey was created.");
  const r = cred.response as AuthenticatorAttestationResponse;
  await post("api/account/passkeys/register/finish", {
    challenge: c.challenge, name,
    credential: {
      id: cred.id, rawId: toBase64url(cred.rawId), type: cred.type,
      response: {
        clientDataJSON: toBase64url(r.clientDataJSON),
        attestationObject: toBase64url(r.attestationObject),
        transports: r.getTransports?.() ?? [],
      },
    },
  });
}

export async function passkeySignIn(remember: boolean): Promise<void> {
  const c = await post<Ceremony>("api/auth/passkey/begin");
  const credential = await assert(c);
  await post("api/auth/passkey/finish", { challenge: c.challenge, credential, remember });
}

/** Confirm an admin action with a passkey instead of the password. */
export async function passkeyStepUp(): Promise<void> {
  const c = await post<Ceremony>("api/admin/step-up/passkey/begin");
  const credential = await assert(c);
  await post("api/admin/step-up/passkey/finish", { challenge: c.challenge, credential });
}

/** Confirm one "Allow" on the app permission page with a passkey. */
export async function passkeyConsent(request: string): Promise<void> {
  const c = await post<Ceremony>("api/oauth/consent/passkey/begin");
  const credential = await assert(c);
  await post(`api/oauth/consent/passkey/finish?request=${encodeURIComponent(request)}`, { challenge: c.challenge, credential });
}
