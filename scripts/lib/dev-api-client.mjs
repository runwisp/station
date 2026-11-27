// dev-api-client.mjs: shared HTTP + cookie-jar + api client for the dev
// scripts (dev-seed.mjs, connect-daemon.ts, readme-screenshot.ts; all run under bun).

// --- output helpers --------------------------------------------------------
export const log = (m) => console.log(`\x1b[1;36m▶ ${m}\x1b[0m`);
export const ok = (m) => console.log(`\x1b[1;32m✓ ${m}\x1b[0m`);
export const warn = (m) => console.log(`\x1b[1;33m! ${m}\x1b[0m`);
export const fail = (m) => {
  console.error(`\x1b[1;31m✗ ${m}\x1b[0m`);
  process.exit(1);
};
export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// request(method, url, {headers, body}) -> {status, body, headers}.
export async function request(method, url, { headers = {}, body } = {}) {
  const res = await fetch(url, { method, headers, body, redirect: "manual" });
  return { status: res.status, body: await res.text(), headers: res.headers };
}

// createApiClient binds a tiny cookie jar (so the session rides subsequent
// calls) to apiBase. apiCall returns the parsed JSON body; on opts.allowFail it
// returns the raw {status, json} instead of throwing, so callers can branch on
// the code.
export function createApiClient(apiBase) {
  const jar = new Map();
  const cookieHeader = () => [...jar].map(([k, v]) => `${k}=${v}`).join("; ");
  const storeCookies = (res) => {
    for (const c of res.headers.getSetCookie()) {
      const [pair] = c.split(";");
      const eq = pair.indexOf("=");
      if (eq > 0) jar.set(pair.slice(0, eq).trim(), pair.slice(eq + 1).trim());
    }
  };

  async function apiCall(method, path, payload, { allowFail = false } = {}) {
    const headers = { Cookie: cookieHeader() };
    let body;
    if (payload !== undefined) {
      body = JSON.stringify(payload);
      headers["Content-Type"] = "application/json";
    }
    const res = await request(method, `${apiBase}${path}`, { headers, body });
    storeCookies(res);
    const json = res.body ? JSON.parse(res.body) : null;
    if (!allowFail && res.status >= 300) {
      fail(`${method} ${path} -> HTTP ${res.status}: ${res.body}`);
    }
    return allowFail ? { status: res.status, json } : json;
  }
  const apiGet = (path) => apiCall("GET", path);
  const apiPost = (path, payload) => apiCall("POST", path, payload);
  return { apiCall, apiGet, apiPost };
}
