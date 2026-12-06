import { parseMapsUrl } from "./maps-url.js";
import { serverOrigin } from "./server-url.js";
import { login, logout, request } from "./session-api.js";
import { setupCompanion } from "./sidepanel-whatsapp.js";

const $ = (id) => document.getElementById(id);
const SETTING_FIELDS = ["queries", "max", "concurrency", "server-url"];

let area = null; // area peta yang dipakai untuk pencarian, atau null
let online = false;
let running = false;
let shownJobId = "";
let refreshTimer = 0;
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
  $("all-csv").disabled = $("all-xlsx").disabled = total === 0;
}

function renderJob(job) {
  $("job").hidden = !job;
  running = job?.status === "running";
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
  list.append(...job.results.slice(list.children.length).map(resultItem));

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
    `Disimpan ${job.results.length}`,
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
  $("export-csv").disabled = $("export-xlsx").disabled = job.results.length === 0;
}

function updateButtons() {
  $("start").disabled = !online || running;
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
  if (!online) {
    $("all-csv").disabled = $("all-xlsx").disabled = true;
  }
  $("import").disabled = !online;
  updateButtons();
}

async function loadState() {
  const account = await (await api("/api/auth/me")).json();
  if (!account.authenticated) return { account };
  const health = await (await api("/api/health")).json();
  const database = await (await api("/api/places")).json();
  // 404 berarti belum ada job.
  const job = await api("/api/jobs/current")
    .then((res) => res.json())
    .catch((err) => {
      if (err.status === 404) return null;
      throw err;
    });
  return { account, health, database, job };
}

function showAccount(account) {
  const signedIn = Boolean(account?.authenticated);
  $("login").hidden = signedIn || !account?.extensionLogin || account.loginEnabled === false;
  $("logout").hidden = !signedIn || account.local;
  if (!signedIn) renderJob(null);
  companion.setAccess(signedIn, account?.leadTypes === true, account?.leadTypeFilter === true);
}

// Satu loop polling: cepat saat job berjalan, santai saat diam.
async function refresh() {
  clearTimeout(refreshTimer);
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
    renderDatabase(state.database);
    setStatus("Server aktif");
    renderJob(state.job);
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
  refreshTimer = setTimeout(refresh, running && online ? 1500 : 4000);
}

// Import dijalankan satu per satu, urut nama supaya data terlama masuk dulu.
async function importFiles(files) {
  showError("");
  const result = $("import-result");
  result.hidden = false;
  const total = { read: 0, inserted: 0, duplicate: 0, invalid: 0 };
  $("import").disabled = true;
  try {
    for (const file of [...files].sort((a, b) => a.name.localeCompare(b.name))) {
      result.textContent = `Mengimport ${file.name}...`;
      const res = await api(`/api/places/import?name=${encodeURIComponent(file.name)}`, {
        method: "POST",
        headers: { "Content-Type": "text/csv" },
        body: file,
      });
      const summary = await res.json();
      for (const key of Object.keys(total)) total[key] += summary[key];
    }
    result.textContent =
      `Import selesai: ${total.read} baris, ${total.inserted} disimpan, ` +
      `${total.duplicate} duplikat dilewati, ${total.invalid} tidak valid.`;
  } catch (err) {
    result.hidden = true;
    showError(`Import gagal: ${err.message}`);
  }
  await refresh();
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
  }
  await refresh();
}

async function stop() {
  showError("");
  $("stop").disabled = true;
  try {
    await api("/api/jobs/current/stop", { method: "POST" });
  } catch (err) {
    showError(err.message);
  }
  await refresh();
}

async function download(path, name, format) {
  showError("");
  try {
    const res = await api(`${path}?format=${format}`);
    const url = URL.createObjectURL(await res.blob());
    const a = document.createElement("a");
    a.href = url;
    a.download = `${name}.${format}`;
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 10_000);
  } catch (err) {
    showError(err.message);
  }
}

$("form").addEventListener("submit", start);
$("form").addEventListener("change", saveSettings);
// Kolom tidak valid di dalam <details> yang tertutup tidak akan terlihat.
$("form").addEventListener("invalid", (event) => {
  if ($("server-settings").contains(event.target)) $("server-settings").open = true;
}, true);
$("import").addEventListener("click", () => $("import-file").click());
$("import-file").addEventListener("change", async (event) => {
  await importFiles(event.target.files);
  event.target.value = ""; // supaya file yang sama bisa dipilih lagi
});
$("stop").addEventListener("click", stop);
$("from-tab").addEventListener("click", () => useActiveTab().catch((e) => showError(e.message)));
$("area-clear").addEventListener("click", () => {
  setArea(null);
  saveSettings();
});
$("server-url").addEventListener("change", async () => {
  refreshSeq += 1;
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
for (const format of ["csv", "xlsx"]) {
  $(`export-${format}`).addEventListener("click", () =>
    download("/api/jobs/current/export", `gmaps-${shownJobId.replace(".", "-")}`, format));
  $(`all-${format}`).addEventListener("click", () =>
    download("/api/places/export", `gmaps-semua-${new Date().toISOString().slice(0, 10)}`, format));
}

loadSettings()
  .catch((e) => showError(e.message))
  .finally(refresh);
