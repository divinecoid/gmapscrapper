const sessionKey = (origin) => `login:${origin}`;
export const defaultServer = "https://leads.divine.co.id";

export async function request(origin, path, options = {}) {
  const key = sessionKey(origin);
  const session = (await chrome.storage.session.get(key))[key];
  const response = await fetch(origin + path, {
    ...options,
    headers: { ...options.headers, ...(session && { Authorization: `Session ${session}` }) },
    credentials: "omit",
    redirect: "error",
    cache: "no-store",
  });
  if (!response.ok) {
    const body = await response.json().catch(() => ({}));
    const error = new Error(body.error || `Server membalas ${response.status}`);
    error.status = response.status;
    throw error;
  }
  return response;
}

export const json = (method, body) => ({
  method,
  headers: { "Content-Type": "application/json" },
  body: JSON.stringify(body),
});

export async function login(origin, username, password) {
  const response = await request(origin, "/api/auth/extension/login", json("POST", { username, password }));
  const { session } = await response.json();
  if (typeof session !== "string" || !/^[a-f0-9]{64}$/.test(session)) {
    throw new Error("Server belum mendukung login ekstensi.");
  }
  await chrome.storage.session.set({ [sessionKey(origin)]: session });
}

export async function logout(origin) {
  try {
    await request(origin, "/api/auth/extension/logout", { method: "POST" });
  } finally {
    await chrome.storage.session.remove(sessionKey(origin));
  }
}
