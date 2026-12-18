import type { User } from "./client";

function base64urlToBuffer(b64url: string): ArrayBuffer {
  const pad = "=".repeat((4 - (b64url.length % 4)) % 4);
  const b64 = (b64url + pad).replace(/-/g, "+").replace(/_/g, "/");
  const raw = atob(b64);
  const bytes = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i++) {
    bytes[i] = raw.charCodeAt(i);
  }
  return bytes.buffer;
}

function bufferToBase64url(buf: ArrayBuffer): string {
  const bytes = new Uint8Array(buf);
  let bin = "";
  for (let i = 0; i < bytes.byteLength; i++) {
    bin += String.fromCharCode(bytes[i]);
  }
  return btoa(bin).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

export function isPasskeySupported(): boolean {
  if (typeof window === "undefined") return false;
  if (!window.isSecureContext || !window.PublicKeyCredential || !navigator.credentials) {
    return false;
  }
  // WebAuthn rejects bare IPv4/IPv6 addresses as RPID
  const host = window.location.hostname;
  if (/^\d{1,3}(\.\d{1,3}){3}$/.test(host) || host.includes(":")) {
    return false;
  }
  return true;
}

export async function registerPasskey(name: string): Promise<void> {
  const beginRes = await fetch("/api/v1/auth/webauthn/register/begin", {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ name }),
  });
  if (!beginRes.ok) {
    const err = await beginRes.json().catch(() => ({}));
    throw new Error(err.error || "Failed to start passkey registration");
  }
  const { challengeId, options } = await beginRes.json();
  const pk = options.publicKey;

  const publicKey: PublicKeyCredentialCreationOptions = {
    ...pk,
    challenge: base64urlToBuffer(pk.challenge),
    user: {
      ...pk.user,
      id: base64urlToBuffer(pk.user.id),
    },
    excludeCredentials: (pk.excludeCredentials ?? []).map(
      (c: { id: string; type: PublicKeyCredentialType; transports?: AuthenticatorTransport[] }) => ({
        ...c,
        id: base64urlToBuffer(c.id),
      }),
    ),
  };

  const cred = (await navigator.credentials.create({ publicKey })) as PublicKeyCredential | null;
  if (!cred) {
    throw new Error("Passkey creation was cancelled");
  }
  const attResp = cred.response as AuthenticatorAttestationResponse;

  const payload = {
    id: cred.id,
    rawId: bufferToBase64url(cred.rawId),
    type: cred.type,
    response: {
      attestationObject: bufferToBase64url(attResp.attestationObject),
      clientDataJSON: bufferToBase64url(attResp.clientDataJSON),
      transports: typeof attResp.getTransports === "function" ? attResp.getTransports() : undefined,
    },
  };

  const finishRes = await fetch("/api/v1/auth/webauthn/register/finish", {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ challengeId, name, response: payload }),
  });
  if (!finishRes.ok) {
    const err = await finishRes.json().catch(() => ({}));
    throw new Error(err.error || "Passkey registration failed");
  }
}

export async function loginWithPasskey(): Promise<User> {
  const beginRes = await fetch("/api/v1/auth/webauthn/login/begin", {
    method: "POST",
    credentials: "same-origin",
  });
  if (!beginRes.ok) {
    const err = await beginRes.json().catch(() => ({}));
    throw new Error(err.error || "Failed to start passkey sign-in");
  }
  const { challengeId, options } = await beginRes.json();
  const pk = options.publicKey;

  const publicKey: PublicKeyCredentialRequestOptions = {
    ...pk,
    challenge: base64urlToBuffer(pk.challenge),
    allowCredentials: (pk.allowCredentials ?? []).map(
      (c: { id: string; type: PublicKeyCredentialType; transports?: AuthenticatorTransport[] }) => ({
        ...c,
        id: base64urlToBuffer(c.id),
      }),
    ),
  };

  const cred = (await navigator.credentials.get({ publicKey })) as PublicKeyCredential | null;
  if (!cred) {
    throw new Error("Passkey sign-in was cancelled");
  }
  const assertResp = cred.response as AuthenticatorAssertionResponse;

  const payload = {
    id: cred.id,
    rawId: bufferToBase64url(cred.rawId),
    type: cred.type,
    response: {
      authenticatorData: bufferToBase64url(assertResp.authenticatorData),
      clientDataJSON: bufferToBase64url(assertResp.clientDataJSON),
      signature: bufferToBase64url(assertResp.signature),
      userHandle: assertResp.userHandle ? bufferToBase64url(assertResp.userHandle) : null,
    },
  };

  const finishRes = await fetch("/api/v1/auth/webauthn/login/finish", {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ challengeId, response: payload }),
  });
  if (!finishRes.ok) {
    const err = await finishRes.json().catch(() => ({}));
    throw new Error(err.error || "Passkey verification failed");
  }
  const data = (await finishRes.json()) as { user: User };
  return data.user;
}
