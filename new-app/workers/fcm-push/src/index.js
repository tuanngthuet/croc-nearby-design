// Cloudflare Worker backend for Croc Chat FCM rendezvous push (HTTP v1).
// Keeps Firebase service-account credentials on the server as Worker Secrets
// and enforces Croc's strict 2-field { uuid, step } handshake payload contract.

const TOKEN_URL = "https://oauth2.googleapis.com/token";
const FCM_SCOPE = "https://www.googleapis.com/auth/firebase.messaging";
const PROJECT_RE = /^[a-z][a-z0-9-]{4,62}$/;
const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const VALID_STEPS = new Set(["HELLO", "READY", "ACK"]);
const VALID_PLATFORMS = new Set(["android", "desktop"]);

// Per-isolate OAuth2 access token cache (safe across requests for same service account).
let cachedAccessToken = "";
let cachedTokenExpiryMs = 0;
let cachedPrivateKey = null;
let cachedPrivateKeyPem = "";

function jsonResponse(body, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: {
      "content-type": "application/json; charset=utf-8",
      "cache-control": "no-store",
    },
  });
}

function base64UrlEncode(bytes) {
  let binary = "";
  const arr = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);
  for (let i = 0; i < arr.length; i++) {
    binary += String.fromCharCode(arr[i]);
  }
  return btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/g, "");
}

function pemToArrayBuffer(pem) {
  const normalized = pem.replace(/\\n/g, "\n");
  const body = normalized
    .replace(/-----BEGIN [A-Z0-9 ]+-----/g, "")
    .replace(/-----END [A-Z0-9 ]+-----/g, "")
    .replace(/\s+/g, "");
  const binary = atob(body);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) {
    bytes[i] = binary.charCodeAt(i);
  }
  return bytes.buffer;
}

async function importSigningKey(pem) {
  if (cachedPrivateKey && cachedPrivateKeyPem === pem) {
    return cachedPrivateKey;
  }
  const keyData = pemToArrayBuffer(pem);
  const key = await crypto.subtle.importKey(
    "pkcs8",
    keyData,
    { name: "RSASSA-PKCS1-v1_5", hash: "SHA-256" },
    false,
    ["sign"]
  );
  cachedPrivateKey = key;
  cachedPrivateKeyPem = pem;
  return key;
}

async function getAccessToken(env, forceRefresh = false) {
  const nowMs = Date.now();
  if (!forceRefresh && cachedAccessToken && nowMs < cachedTokenExpiryMs - 60_000) {
    return cachedAccessToken;
  }
  const key = await importSigningKey(env.FIREBASE_PRIVATE_KEY);
  const iat = Math.floor(nowMs / 1000);
  const exp = iat + 3600;
  const enc = new TextEncoder();
  const header = base64UrlEncode(enc.encode(JSON.stringify({ alg: "RS256", typ: "JWT" })));
  const claims = base64UrlEncode(
    enc.encode(
      JSON.stringify({
        iss: env.FIREBASE_CLIENT_EMAIL,
        scope: FCM_SCOPE,
        aud: TOKEN_URL,
        iat,
        exp,
      })
    )
  );
  const unsigned = `${header}.${claims}`;
  const sig = await crypto.subtle.sign("RSASSA-PKCS1-v1_5", key, enc.encode(unsigned));
  const assertion = `${unsigned}.${base64UrlEncode(sig)}`;

  const form = new URLSearchParams({
    grant_type: "urn:ietf:params:oauth:grant-type:jwt-bearer",
    assertion,
  });
  const res = await fetch(TOKEN_URL, {
    method: "POST",
    headers: { "content-type": "application/x-www-form-urlencoded" },
    body: form.toString(),
  });
  if (!res.ok) {
    throw new Error(`oauth_failed:${res.status}`);
  }
  const out = await res.json();
  if (!out || typeof out.access_token !== "string" || !out.access_token || !(out.expires_in > 0)) {
    throw new Error("oauth_invalid_response");
  }
  cachedAccessToken = out.access_token;
  cachedTokenExpiryMs = nowMs + out.expires_in * 1000;
  return cachedAccessToken;
}

function timingSafeEqualString(a, b) {
  const enc = new TextEncoder();
  const ab = enc.encode(a);
  const bb = enc.encode(b);
  if (ab.byteLength !== bb.byteLength) {
    return false;
  }
  return crypto.subtle.timingSafeEqual(ab, bb);
}

function validatePushBody(body) {
  if (!body || typeof body !== "object") {
    return "Invalid JSON body";
  }
  const { token, platform, data } = body;
  if (typeof token !== "string" || token.length === 0 || token.length > 2048) {
    return "Invalid FCM device token";
  }
  const normalizedPlatform = typeof platform === "string" && platform ? platform : "desktop";
  if (!VALID_PLATFORMS.has(normalizedPlatform)) {
    return "Invalid platform (must be android or desktop)";
  }
  if (!data || typeof data !== "object" || Array.isArray(data)) {
    return "Missing data object";
  }
  const keys = Object.keys(data);
  if (keys.length !== 2 || !keys.includes("uuid") || !keys.includes("step")) {
    return "FCM only accepts uuid and step fields";
  }
  if (typeof data.uuid !== "string" || !UUID_RE.test(data.uuid)) {
    return "Invalid uuid";
  }
  if (typeof data.step !== "string" || !VALID_STEPS.has(data.step)) {
    return "Invalid step (must be HELLO, READY, or ACK)";
  }
  return null;
}

async function sendFcmMessage(env, token, platform, data, forceRefresh = false) {
  const accessToken = await getAccessToken(env, forceRefresh);
  const message = {
    token,
    data: { uuid: data.uuid, step: data.step },
  };
  if (platform === "android") {
    message.android = { priority: "high", ttl: "30s" };
  } else {
    message.webpush = { headers: { TTL: "30", Urgency: "high" } };
  }
  const sendUrl = `https://fcm.googleapis.com/v1/projects/${env.FIREBASE_PROJECT_ID}/messages:send`;
  return fetch(sendUrl, {
    method: "POST",
    headers: {
      authorization: `Bearer ${accessToken}`,
      "content-type": "application/json",
    },
    body: JSON.stringify({ message }),
  });
}

export default {
  async fetch(request, env) {
    const url = new URL(request.url);

    if (request.method === "GET" && url.pathname === "/health") {
      const configured =
        typeof env.FIREBASE_PROJECT_ID === "string" &&
        PROJECT_RE.test(env.FIREBASE_PROJECT_ID) &&
        typeof env.FIREBASE_CLIENT_EMAIL === "string" &&
        env.FIREBASE_CLIENT_EMAIL.length > 0 &&
        typeof env.FIREBASE_PRIVATE_KEY === "string" &&
        env.FIREBASE_PRIVATE_KEY.length > 0;
      return jsonResponse({
        ok: true,
        service: "croc-fcm-push",
        configured,
        auth_required: Boolean(env.PUSH_API_SECRET),
      });
    }

    if (request.method !== "POST" || url.pathname !== "/v1/push") {
      return jsonResponse({ error: "not_found" }, 404);
    }

    if (env.PUSH_API_SECRET) {
      const authHeader = request.headers.get("authorization") || "";
      const keyHeader = request.headers.get("x-croc-push-key") || "";
      const supplied = authHeader.startsWith("Bearer ")
        ? authHeader.slice(7).trim()
        : keyHeader.trim();
      if (!supplied || !timingSafeEqualString(supplied, env.PUSH_API_SECRET)) {
        return jsonResponse({ error: "unauthorized" }, 401);
      }
    }

    const contentLength = Number(request.headers.get("content-length") || "0");
    if (contentLength > 8192) {
      return jsonResponse({ error: "payload_too_large" }, 413);
    }

    let body;
    try {
      const raw = await request.text();
      if (raw.length > 8192) {
        return jsonResponse({ error: "payload_too_large" }, 413);
      }
      body = JSON.parse(raw);
    } catch {
      return jsonResponse({ error: "invalid_json" }, 400);
    }

    const validationErr = validatePushBody(body);
    if (validationErr) {
      return jsonResponse({ error: "invalid_argument", message: validationErr }, 400);
    }

    if (
      !env.FIREBASE_PROJECT_ID ||
      !PROJECT_RE.test(env.FIREBASE_PROJECT_ID) ||
      !env.FIREBASE_CLIENT_EMAIL ||
      !env.FIREBASE_PRIVATE_KEY
    ) {
      return jsonResponse({ error: "server_misconfigured" }, 500);
    }

    const platform = body.platform || "desktop";
    try {
      let fcmRes = await sendFcmMessage(env, body.token, platform, body.data, false);
      if (fcmRes.status === 401) {
        cachedAccessToken = "";
        cachedTokenExpiryMs = 0;
        fcmRes = await sendFcmMessage(env, body.token, platform, body.data, true);
      }
      const fcmStatus = fcmRes.status;
      if (!fcmRes.ok) {
        console.error(
          JSON.stringify({
            event: "fcm_rejected",
            status: fcmStatus,
            platform,
            step: body.data.step,
          })
        );
        return jsonResponse({ error: "fcm_rejected", status: fcmStatus }, 502);
      }
      console.log(
        JSON.stringify({
          event: "fcm_sent",
          platform,
          step: body.data.step,
        })
      );
      return jsonResponse({ ok: true });
    } catch (err) {
      console.error(
        JSON.stringify({
          event: "fcm_error",
          message: err instanceof Error ? err.message : "unknown",
        })
      );
      return jsonResponse({ error: "fcm_error" }, 502);
    }
  },
};
