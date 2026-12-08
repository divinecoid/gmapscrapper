import { parseMapsUrl } from "./maps-url.js";
import { serverOrigin } from "./server-url.js";
import { login, logout, request } from "./session-api.js";
import { setupCompanion } from "./sidepanel-whatsapp.js";

const $ = (id) => document.getElementById(id);
const SETTING_FIELDS = ["queries", "max", "concurrency", "server-url"];

let area = null; // area peta yang dipakai untuk pencarian, atau null
let online = false;
let running = false;
let draining = false;
let shownJobId = "";
let streamAbort;
let refreshSeq = 0;
let signingIn = false;
const origin = () => serverOrigin($("server-url").value);

const api = (path, options) => request(origin(), path, options);
const companion = setupCompanion({ api, origin });

function showError(message) {
  $("error").textContent = message || "";
  $("error").hidden = !message;
}

// ---------- Pengaturan ----------

$("history-check").addEventListener("click", async () => {
  const button = $("history-check");
  const status = $("history-diagnostic-status");
  button.disabled = true;
  status.hidden = false;
  status.textContent = "Mengecek tab WhatsApp Web...";
  try {
    const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
    if (!tab?.url?.startsWith("https://web.whatsapp.com/")) {
      status.textContent = "Buka tab WhatsApp Web, lalu cek sinkronisasi lagi.";
      return;
    }
    const report = await chrome.tabs.sendMessage(tab.id, { type: "whatsapp-history-status" }, { frameId: 0 });
    status.textContent = [report?.status, report?.detail].filter(Boolean).join(" ");
  } catch {
    status.textContent = "Muat ulang tab WhatsApp Web setelah memperbarui ekstensi.";
  } finally {
    button.disabled = false;
  }
});

const appearance = $("appearance");
const systemDark = matchMedia("(prefers-color-scheme: dark)");
const appearanceOptions = new Set(["system", "light", "dark"]);
let appearanceChanged = false;

function applyAppearance() {
  document.documentElement.dataset.theme = appearance.value === "system"
    ? (systemDark.matches ? "dark" : "light")
    : appearance.value;
}

function appearanceStatus(text) {
  const status = $("appearance-status");
  status.textContent = text;
  status.hidden = !text;
}

applyAppearance();
systemDark.addEventListener("change", applyAppearance);
chrome.storage.local.get("appearance").then((saved) => {
  if (!appearanceChanged && appearanceOptions.has(saved.appearance)) {
    appearance.value = saved.appearance;
    applyAppearance();
  }
}).catch(() => appearanceStatus("Pengaturan tampilan belum bisa dimuat."));

appearance.addEventListener("change", async () => {
  appearanceChanged = true;
  const value = appearance.value;
  applyAppearance();
  appearanceStatus("");
  try {
    await chrome.storage.local.set({ appearance: value });
  } catch {
    if (appearance.value === value) appearanceStatus("Pilihan tampilan belum bisa disimpan.");
  }
});

async function loadSettings() {
  const { settings } = await chrome.storage.local.get("settings");
  if (!settings) return;
  // Versi sebelumnya menyimpan satu kata kunci di "query", dan hanya port.
  settings.queries ??= settings.query;
  if (settings.port) settings["server-url"] ??= `http://127.0.0.1:${settings.port}`;
  for (const id of SETTING_FIELDS) {
    if (settings[id] !== undefined) $(id).value = settings[id];
  }
  $("show-browser").checked = Boolean(settings.showBrowser);
  setArea(settings.area || null);
  if ("token" in settings) {
    delete settings.token;
    await chrome.storage.local.set({ settings });
  }
}

function saveSettings() {
  const settings = { showBrowser: $("show-browser").checked, area };
  for (const id of SETTING_FIELDS) settings[id] = $(id).value;
  return chrome.storage.local.set({ settings });
}

function setArea(next) {
  area = next;
  $("area").hidden = !area;
  if (area) {
    $("area-text").textContent =
      `Area untuk semua kata kunci: ${area.lat.toFixed(5)}, ${area.lng.toFixed(5)} (zoom ${area.zoom})`;
  }
}

// Satu kata kunci per baris; baris kosong dan yang sama dibuang.
function readQueries() {
  const unique = new Map();
  for (const line of $("queries").value.split("\n")) {
    const query = line.trim().replace(/\s+/g, " ");
    const key = query.toLowerCase();
    if (query && !unique.has(key)) unique.set(key, query);
  }
  return [...unique.values()];
}

async function useActiveTab() {
  showError("");
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  const parsed = tab?.url ? parseMapsUrl(tab.url) : null;
  if (!parsed) {
    showError("Tab aktif bukan halaman Google Maps.");
    return;
  }
  if (parsed.query) {
    const queries = readQueries();
    if (!queries.some((q) => q.toLowerCase() === parsed.query.toLowerCase())) {
      queries.push(parsed.query);
    }
    $("queries").value = queries.join("\n");
  } else {
    showError("Kata kunci tidak ada di tab ini, isi manual. Area peta sudah diambil.");
  }
  setArea(parsed.area);
  await saveSettings();
}

// ---------- Tampilan job ----------

function line(parent, text) {
  const div = document.createElement("div");
  div.textContent = text;
  parent.append(div);
  return div;
}

function link(parent, label, href) {
  if (!/^https?:\/\//i.test(href)) return;
  const a = document.createElement("a");
  a.textContent = label;
  a.href = href;
  a.target = "_blank";
  a.rel = "noreferrer";
  line(parent, "").append(a);
}

function resultItem(place) {
  const li = document.createElement("li");
  const name = document.createElement("strong");
  name.textContent = place.name;
  li.append(name);
  line(li, place.address || "Alamat: -");
  line(li, `Telp: ${place.phone || "-"}`);
  if (place.website) link(li, place.website, place.website);
  else line(li, "Website: -");
  line(li, `Created At: ${new Date(place.createdAt).toLocaleString("id-ID")}`);
  link(li, "Buka di Maps", place.mapsUrl);
  return li;
}

function renderDatabase({ total, database }) {
  $("db-total").textContent = `Database: ${total} data`;
  $("db-path").textContent = database;
}

function renderJob(job, next = 0, more = false) {
  $("job").hidden = !job;
  running = job?.status === "running";
  draining = more;
  updateButtons();
  if (!job) {
    shownJobId = "";
    $("results").replaceChildren();
    return;
  }

  if (job.id !== shownJobId) {
    shownJobId = job.id;
    $("results").replaceChildren();
  }
  // Hanya tambahkan hasil baru supaya posisi scroll tidak loncat.
  const list = $("results");
  const results = job.results ?? [];
  const offset = next - results.length;
  list.append(...results.slice(list.children.length - offset).map(resultItem));

  $("message").textContent = job.message;
  const progress = $("progress");
  progress.hidden = !running;
  const batch = job.queries.length > 1;
  if (batch && job.queriesDone > 0) {
    progress.max = job.queries.length;
    progress.value = job.queriesDone;
  } else if (!batch && job.processed > 0 && job.found > 0) {
    progress.max = job.found;
    progress.value = job.processed;
  } else {
    progress.removeAttribute("value"); // animasi "sedang mencari"
  }
  const counts = [
    `Disimpan ${next}`,
    `Duplikat dilewati ${job.skipped}`,
    `Gagal ${job.failed}`,
  ];
  if (batch) counts.unshift(`Kata kunci ${job.queriesDone}/${job.queries.length}`);
  $("counts").textContent = counts.join(" · ");
  $("warnings").replaceChildren(...job.warnings.map((text) => {
    const li = document.createElement("li");
    li.textContent = text;
    return li;
  }));
}

function updateButtons() {
  $("start").disabled = !online || running || draining;
  $("stop").disabled = !online || !running;
}

// problem kosong berarti server siap dipakai.
function setStatus(label, problem = "") {
  online = !problem;
  const badge = $("server-status");
  badge.textContent = label;
  badge.className = `badge ${online ? "online" : "offline"}`;
  $("offline").textContent = problem;
  $("offline").hidden = online;
  updateButtons();
}

async function loadState() {
  const account = await (await api("/api/auth/me")).json();
  if (!account.authenticated) return { account };
  const health = await (await api("/api/health")).json();
  return { account, health };
}

function showAccount(account) {
  const signedIn = Boolean(account?.authenticated);
  $("login").hidden = signedIn || !account?.extensionLogin || account.loginEnabled === false;
  $("logout").hidden = !signedIn || account.local;
  if (!signedIn) renderJob(null);
  companion.setAccess(signedIn, account?.leadTypes === true, account?.leadTypeFilter === true);
}

async function refreshDatabase(signal) {
  try {
    const database = await (await api("/api/places", { signal })).json();
    if (!signal.aborted) renderDatabase(database);
  } catch {
    if (!signal.aborted) $("db-total").textContent = "Total database belum bisa dimuat.";
  }
}

async function watchJobs(signal) {
  let retryDelay = 1000;
  while (!signal.aborted) {
    try {
      const query = new URLSearchParams({ job: shownJobId, after: $("results").children.length });
      const response = await api(`/api/jobs/stream?${query}`, { signal });
      if (!response.headers.get("Content-Type")?.startsWith("application/x-ndjson")) {
        const error = new Error("Perbarui backend agar mendukung pengiriman hasil scraping per 50 data.");
        error.status = 404;
        throw error;
      }
      let buffer = "";
      for await (const chunk of response.body.pipeThrough(new TextDecoderStream())) {
        if (signal.aborted) return;
        buffer += chunk;
        const lines = buffer.split("\n");
        buffer = lines.pop();
        for (const line of lines) {
          const { job, next, more } = JSON.parse(line);
          const finished = (running || draining) && job?.id === shownJobId &&
            job.status !== "running" && !more;
          renderJob(job, next, more);
          setStatus("Server aktif");
          if (finished) void refreshDatabase(signal);
          retryDelay = 1000;
        }
      }
    } catch (error) {
      if (signal.aborted) return;
      if (error.status === 401) {
        void refresh();
        return;
      }
      if (error.status === 403 || error.status === 404) {
        setStatus("Scraping tidak tersedia", error.message);
        return;
      }
    }
    if (signal.aborted) return;
    setStatus("Menyambung ulang", "Koneksi hasil scraping terputus.");
    await new Promise((resolve) => setTimeout(resolve, retryDelay));
    retryDelay = Math.min(retryDelay * 2, 30000);
  }
}

async function refresh() {
  streamAbort?.abort();
  const seq = ++refreshSeq;
  let state;
  let failure;
  try {
    state = await loadState();
  } catch (err) {
    failure = err;
  }
  // Hasil lama dibuang kalau refresh baru sudah dimulai (misalnya alamat
  // server baru saja diganti).
  if (seq !== refreshSeq) return;

  if (state?.account.authenticated) {
    showAccount(state.account);
    $("show-browser-row").hidden = !state.health.showBrowser;
    setStatus("Menghubungkan", "Memuat status scraping...");
    streamAbort = new AbortController();
    void refreshDatabase(streamAbort.signal);
    void watchJobs(streamAbort.signal);
  } else if (state?.account || failure?.status === 401) {
    const account = state?.account || { authenticated: false, extensionLogin: true };
    showAccount(account);
    if (!account.extensionLogin) {
      setStatus("Backend versi lama", "Perbarui backend agar server mendukung login ekstensi.");
    } else {
      setStatus("Perlu login", account.loginEnabled === false
        ? "Login belum dikonfigurasi di server."
        : "Masuk dengan akun dashboard lead.");
    }
  } else if (failure.status) {
    showAccount(null);
    setStatus("Server bermasalah", failure.message);
  } else if (failure instanceof TypeError) {
    showAccount(null);
    setStatus("Server mati", `Server tidak bisa dihubungi: ${$("server-url").value}`);
  } else {
    showAccount(null);
    setStatus("Cek alamat", failure.message);
  }
}

// ---------- Aksi ----------

async function start(event) {
  event.preventDefault();
  showError("");
  const body = {
    queries: readQueries(),
    max: Number($("max").value),
    concurrency: Number($("concurrency").value),
    showBrowser: $("show-browser").checked,
    ...(area || {}),
  };
  $("start").disabled = true;
  try {
    await saveSettings();
    await api("/api/jobs", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  } catch (err) {
    showError(err.message);
    updateButtons();
  }
}

async function stop() {
  showError("");
  $("stop").disabled = true;
  try {
    await api("/api/jobs/current/stop", { method: "POST" });
  } catch (err) {
    showError(err.message);
    updateButtons();
  }
}

$("form").addEventListener("submit", start);
$("form").addEventListener("change", saveSettings);
// Kolom tidak valid di dalam <details> yang tertutup tidak akan terlihat.
$("form").addEventListener("invalid", (event) => {
  if ($("server-settings").contains(event.target)) $("server-settings").open = true;
}, true);
$("stop").addEventListener("click", stop);
$("from-tab").addEventListener("click", () => useActiveTab().catch((e) => showError(e.message)));
$("area-clear").addEventListener("click", () => {
  setArea(null);
  saveSettings();
});
$("server-url").addEventListener("change", async () => {
  refreshSeq += 1;
  streamAbort?.abort();
  showError("");
  showAccount(null);
  await saveSettings();
  await refresh();
});
$("login").addEventListener("submit", async (event) => {
  event.preventDefault();
  if (signingIn) return;
  signingIn = true;
  const button = event.submitter || $("login").querySelector("button");
  button.disabled = true;
  $("login-error").hidden = true;
  try {
    await login(origin(), $("username").value.trim(), $("password").value);
    await refresh();
  } catch (error) {
    $("login-error").textContent = error.status === 404 ? "Backend perlu diperbarui untuk login ekstensi." : error.message;
    $("login-error").hidden = false;
  } finally {
    $("password").value = "";
    button.disabled = false;
    signingIn = false;
  }
});
$("logout").addEventListener("click", async () => {
  streamAbort?.abort();
  $("logout").disabled = true;
  try {
    await logout(origin());
  } catch (error) {
    console.error(error);
  } finally {
    $("logout").disabled = false;
    await refresh();
  }
});
loadSettings()
  .catch((e) => showError(e.message))
  .finally(refresh);
