import * as crypto from "node:crypto";
import { createRemoteJWKSet, jwtVerify } from "jose";
import { z } from "zod";

export const SessionUserSchema = z.object({
  sub: z.string().min(1),
  email: z.email().optional(),
  name: z.string().optional(),
  exp: z.number(),
});

export type SessionUser = z.infer<typeof SessionUserSchema>;

export interface PocketIdConfig {
  readonly issuerUrl: string;
  readonly clientId: string;
  readonly clientSecret?: string | undefined;
  readonly redirectUri: string;
  readonly sessionSecret: string;
  readonly devBypassAuth: boolean;
}

export interface OidcTokenVerifier {
  verifyIdToken(idToken: string): Promise<SessionUser>;
}

const TokenExchangeResponseSchema = z.object({
  id_token: z.string().min(1),
});

export function createJoseIdTokenVerifier(issuerUrl: string, clientId: string): OidcTokenVerifier {
  const normalizedIssuer = issuerUrl.replace(/\/+$/, "");
  const jwks = createRemoteJWKSet(new URL(`${normalizedIssuer}/.well-known/jwks.json`));

  return {
    async verifyIdToken(idToken: string): Promise<SessionUser> {
      const { payload } = await jwtVerify(idToken, jwks, {
        issuer: normalizedIssuer,
        audience: clientId,
      });

      return SessionUserSchema.parse({
        sub: payload.sub,
        email: payload["email"],
        name: payload["name"],
        exp: payload.exp,
      });
    },
  };
}

export interface PkcePair {
  readonly verifier: string;
  readonly challenge: string;
}

export function createPkcePair(): PkcePair {
  const verifier = crypto.randomBytes(32).toString("base64url");
  const challenge = crypto.createHash("sha256").update(verifier, "utf8").digest("base64url");

  return { verifier, challenge };
}

export function buildAuthorizeUrl(
  config: PocketIdConfig,
  state: string,
  codeChallenge: string,
): string {
  const normalizedIssuer = config.issuerUrl.replace(/\/+$/, "");
  const url = new URL(`${normalizedIssuer}/authorize`);
  url.searchParams.set("response_type", "code");
  url.searchParams.set("client_id", config.clientId);
  url.searchParams.set("redirect_uri", config.redirectUri);
  url.searchParams.set("scope", "openid profile email");
  url.searchParams.set("state", state);
  url.searchParams.set("code_challenge", codeChallenge);
  url.searchParams.set("code_challenge_method", "S256");

  return url.toString();
}

export async function exchangeAuthorizationCode(
  config: PocketIdConfig,
  code: string,
  codeVerifier: string,
  fetchFn: typeof fetch = fetch,
): Promise<string> {
  const normalizedIssuer = config.issuerUrl.replace(/\/+$/, "");

  const body = new URLSearchParams({
    grant_type: "authorization_code",
    client_id: config.clientId,
    redirect_uri: config.redirectUri,
    code,
    code_verifier: codeVerifier,
  });

  if (config.clientSecret !== undefined && config.clientSecret.length > 0) {
    body.set("client_secret", config.clientSecret);
  }

  const response = await fetchFn(`${normalizedIssuer}/api/oidc/token`, {
    method: "POST",
    headers: { "content-type": "application/x-www-form-urlencoded" },
    body: body.toString(),
  });

  if (!response.ok) {
    throw new Error(`Pocket ID token exchange failed with status ${String(response.status)}`);
  }

  const json = TokenExchangeResponseSchema.parse(await response.json());

  return json.id_token;
}

export function signSessionCookie(user: SessionUser, secret: string): string {
  const payloadB64 = Buffer.from(JSON.stringify(user), "utf8").toString("base64url");
  const sig = crypto.createHmac("sha256", secret).update(payloadB64, "utf8").digest("base64url");

  return `${payloadB64}.${sig}`;
}

export function verifySessionCookie(
  cookieValue: string | undefined,
  secret: string,
  nowEpochSeconds: number = Math.floor(Date.now() / 1000),
): SessionUser | null {
  if (cookieValue === undefined) {
    return null;
  }

  const dotIdx = cookieValue.indexOf(".");

  if (dotIdx <= 0) {
    return null;
  }

  const payloadB64 = cookieValue.slice(0, dotIdx);
  const providedSig = cookieValue.slice(dotIdx + 1);

  const expectedSig = crypto
    .createHmac("sha256", secret)
    .update(payloadB64, "utf8")
    .digest("base64url");

  const providedBuf = Buffer.from(providedSig, "utf8");
  const expectedBuf = Buffer.from(expectedSig, "utf8");

  if (providedBuf.length !== expectedBuf.length) {
    return null;
  }

  if (!crypto.timingSafeEqual(providedBuf, expectedBuf)) {
    return null;
  }

  try {
    const rawJson = Buffer.from(payloadB64, "base64url").toString("utf8");
    const parsed = SessionUserSchema.safeParse(JSON.parse(rawJson));

    if (!parsed.success || parsed.data.exp <= nowEpochSeconds) {
      return null;
    }

    return parsed.data;
  } catch (error) {
    console.warn("Invalid session cookie payload", error);

    return null;
  }
}
