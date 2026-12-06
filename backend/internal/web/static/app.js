"use strict";

const $ = (id) => document.getElementById(id);

const view = { status: "all", phone: "all", search: "", page: 1 };
const PHONE_LABELS = { mobile: "HP", landline: "Kantor", other: "Lainnya" };
let loadSeq = 0;
let searchTimer = 0;
// Nama Getcontact diedit langsung di tabel, per ID lead.
const drafts = new Map(); // ketikan yang belum tersimpan
const pending = new Map(); // penyimpanan yang sedang berjalan: {name, done}
const justSaved = new Map(); // hasil simpan terakhir: {name, seq}
const failed = new Set(); // ID yang gagal disimpan
let rendering = false; // true selagi baris tabel diganti
const introFields = ["template-intro-1", "template-intro-2", "template-intro-3"];
let templateID = null;
let templates = [];
let templateSeq = 0;
const historyPath = "/api/whatsapp-history";
const historyControls = ["history-days", "history-settings-save"];
let historySettingsBusy = false;
let historySession = 0;
let templateSaving = false;
let defaultTemplateID = "";
let defaultTemplateSaving = false;

async function api(path, options) {
  const res = await fetch(path, { cache: "no-store", ...options });
  if (!res.ok) {
    const body = await res.json().catch(() => ({}));
    const err = new Error(body.error || `Server membalas ${res.status}`);
    err.status = res.status;
    // Sesi habis: kembali ke halaman login.
    if (res.status === 401 && !path.startsWith("/api/auth/")) showLogin("Sesi berakhir, silakan masuk lagi.");
    throw err;
  }
  return res;
}

const json = (method, body) => ({
  method,
  headers: { "Content-Type": "application/json" },
  body: JSON.stringify(body),
});

function message(id, text) {
  $(id).textContent = text || "";
  $(id).hidden = !text;
}

// ---------- Login ----------

function showLogin(text) {
  $("app").hidden = true;
  $("login").hidden = false;
  renderRows([]); // data tidak boleh tertinggal di halaman
  ++templateSeq;
  ++historySession;
  historySettingsBusy = false;
  setHistoryControls(true);
  $("replies-refresh").disabled = false;
  message("replies-error", "");
  message("history-settings-error", "");
  message("history-settings-notice", "");
  for (const id of ["client-duration", "client-samples", "consultant-duration", "consultant-samples"]) $(id).textContent = "—";
  templates = [];
  defaultTemplateID = "";
  renderDefaultTemplate();
  closeTemplateForm();
  message("template-error", "");
  message("template-notice", "");
  message("login-error", text);
  $("username").focus();
}

function showApp(local) {
  $("login").hidden = true;
  $("app").hidden = false;
  $("logout").hidden = local;
  showDashboardPage("leads");
}

async function start() {
  try {
    const me = await (await api("/api/auth/me")).json();
    if (me.authenticated) {
      showApp(me.local);
      return;
    }
    showLogin(me.loginEnabled ? "" : "Login belum dikonfigurasi di server (ADMIN_PASSWORD).");
  } catch (err) {
    showLogin(`Server tidak bisa dihubungi: ${err.message}`);
  }
}

async function login(event) {
  event.preventDefault();
  message("login-error", "");
  $("login-button").disabled = true;
  try {
    await api("/api/auth/login", json("POST", {
      username: $("username").value.trim(),
      password: $("password").value,
    }));
    $("password").value = "";
    showApp(false);
  } catch (err) {
    message("login-error", err.message);
  } finally {
    $("login-button").disabled = false;
  }
}

async function logout() {
  try {
    await api("/api/auth/logout", { method: "POST" });
    drafts.clear();
    justSaved.clear();
    failed.clear();
    message("notice", "");
    showLogin();
  } catch (err) {
    message("error", `Gagal keluar: ${err.message}`);
  }
}

// ---------- Daftar lead ----------

const formatTime = (iso) =>
  new Date(iso).toLocaleString("id-ID", { dateStyle: "medium", timeStyle: "short" });

function cell(row, className, label) {
  const td = document.createElement("td");
  if (className) td.className = className;
  if (label) td.dataset.label = label;
  row.append(td);
  return td;
}

// Hanya link http/https yang dijadikan tautan; isinya berasal dari internet.
function link(parent, text, href) {
  if (!/^https?:\/\//i.test(href)) {
    parent.append(text);
    return;
  }
  const a = document.createElement("a");
  a.textContent = text;
  a.href = href;
  a.target = "_blank";
  a.rel = "noreferrer";
  parent.append(a);
}

function leadRow(lead) {
  const row = document.createElement("tr");
  row.classList.toggle("done", Boolean(lead.contactedAt));

  const status = cell(row, "status");
  const label = document.createElement("label");
  const box = document.createElement("input");
  box.type = "checkbox";
  box.checked = Boolean(lead.contactedAt);
  box.setAttribute("aria-label", `Sudah dihubungi: ${lead.name}`);
  box.addEventListener("change", () => setContacted(lead, box));
  label.append(box, lead.contactedAt ? "Sudah" : "Belum");
  status.append(label);
  if (lead.contactedAt) {
    const when = document.createElement("small");
    when.textContent = formatTime(lead.contactedAt);
    status.append(when);
  }

  const name = cell(row, "name");
  const strong = document.createElement("strong");
  strong.textContent = lead.name;
  name.append(strong);
  link(name, "Buka di Maps", lead.mapsUrl);

  cell(row, "address", "Alamat").append(lead.address || "-");

  const phone = cell(row, "phone", "Telepon");
  if (lead.phone) {
    const a = document.createElement("a");
    a.textContent = lead.phone;
    a.href = `tel:${lead.phone.replace(/[^\d+]/g, "")}`;
    phone.append(a);
    if (PHONE_LABELS[lead.phoneType]) {
      const badge = document.createElement("span");
      badge.className = `badge ${lead.phoneType}`;
      badge.textContent = PHONE_LABELS[lead.phoneType];
      phone.append(badge);
    }
    // Hanya nomor HP; membuka chat tidak mengirim pesan dan tidak mengubah status.
    if (lead.phoneType === "mobile") {
      const chat = document.createElement("a");
      chat.className = "wa";
      chat.dataset.leadId = lead.id;
      chat.dataset.leadType = lead.leadType;
      chat.dataset.contactedAt = lead.contactedAt || "";
      chat.dataset.getcontactName = lead.getcontactName;
      chat.textContent = "Chat WhatsApp";
      chat.href = whatsappURL(lead.phone);
      chat.target = "_blank";
      chat.rel = "noreferrer";
      chat.setAttribute("aria-label", `Chat WhatsApp: ${lead.name}`);
      phone.append(chat);
    }
  } else {
    phone.append("-");
  }

  cell(row, "getcontact", "Nama Getcontact").append(getcontactInput(lead));

  const site = cell(row, "website", "Website");
  if (lead.website) link(site, lead.website, lead.website);
  else site.append("-");

  cell(row, "created", "Created At").append(formatTime(lead.createdAt));
  return row;
}

// wa.me meminta nomor berkode negara tanpa tanda apa pun: 0812... menjadi 62812...
function whatsappURL(phone) {
  return `https://wa.me/${phone.replace(/\D/g, "").replace(/^(0|620?)/, "62")}`;
}

// Mengganti isi tabel tanpa kehilangan posisi ketik di kolom Nama Getcontact.
function renderRows(leads) {
  const active = document.activeElement;
  const id = active?.dataset?.leadId;
  const selection = id && [active.selectionStart, active.selectionEnd];
  // Menghapus input yang sedang aktif memicu "blur"; itu bukan selesai mengetik.
  rendering = true;
  $("rows").replaceChildren(...leads.map(leadRow));
  rendering = false;
  const next = id && nameInput(id);
  if (next) {
    next.focus({ preventScroll: true });
    next.setSelectionRange(...selection);
  }
}

// ---------- Nama Getcontact ----------

const nameInput = (id) => $("rows").querySelector(`input[data-lead-id="${id}"]`);

// Tersimpan otomatis saat pindah dari kolom atau menekan Enter; Esc membatalkan.
function getcontactInput(lead) {
  const input = document.createElement("input");
  input.type = "text";
  input.maxLength = 200;
  input.autocomplete = "off";
  input.spellcheck = false;
  input.placeholder = "Isi nama";
  input.setAttribute("aria-label", `Nama Getcontact: ${lead.name}`);
  input.dataset.leadId = lead.id;
  input.dataset.saved = lead.getcontactName;
  input.value = drafts.get(lead.id) ?? lead.getcontactName;
  input.classList.toggle("failed", failed.has(lead.id));
  input.addEventListener("input", () => {
    drafts.set(lead.id, input.value);
    failed.delete(lead.id);
    input.classList.remove("saved", "failed");
  });
  input.addEventListener("keydown", (event) => {
    if (event.isComposing) return;
    if (event.key === "Escape") {
      event.preventDefault();
      drafts.delete(lead.id);
      failed.delete(lead.id);
      input.value = pending.get(lead.id)?.name ?? input.dataset.saved;
      input.classList.remove("failed");
      input.blur();
    } else if (event.key === "Enter") {
      input.blur();
    }
  });
  input.addEventListener("blur", () => {
    if (!rendering) saveName(lead, input);
  });
  return input;
}

function saveName(lead, input) {
  const name = input.value.trim();
  const previous = pending.get(lead.id);
  if (name === (previous?.name ?? input.dataset.saved)) {
    drafts.delete(lead.id);
    failed.delete(lead.id);
    input.classList.remove("failed");
    return;
  }
  const request = { name };
  pending.set(lead.id, request);
  // Berurutan per lead supaya nilai lama tidak menimpa yang lebih baru.
  request.done = Promise.resolve(previous?.done).then(async () => {
    try {
      const res = await api(`/api/leads/${lead.id}`, json("PATCH", { getcontactName: name }));
      const saved = (await res.json()).getcontactName;
      // Daftar yang diminta sebelum ini bisa masih membawa nama lama.
      justSaved.set(lead.id, { name: saved, seq: loadSeq });
      const current = nameInput(lead.id);
      if (current) current.dataset.saved = saved;
      if (pending.get(lead.id) !== request) return; // ada nilai yang lebih baru
      message("error", "");
      if (drafts.has(lead.id) && drafts.get(lead.id).trim() !== name) return; // masih diketik
      drafts.delete(lead.id);
      failed.delete(lead.id);
      if (current) {
        current.value = saved;
        current.classList.remove("failed");
        current.classList.add("saved");
        setTimeout(() => current.classList.remove("saved"), 1500);
      }
    } catch (err) {
      if (pending.get(lead.id) !== request) return;
      // Ketikan dipertahankan; pindah dari kolom sekali lagi untuk mencoba ulang.
      if (!drafts.has(lead.id)) drafts.set(lead.id, name);
      failed.add(lead.id);
      nameInput(lead.id)?.classList.add("failed");
      message("error", `Gagal menyimpan nama Getcontact ${lead.name}: ${err.message}`);
    } finally {
      if (pending.get(lead.id) === request) pending.delete(lead.id);
    }
  });
}

function query(extra) {
  return new URLSearchParams({
    status: view.status, phone: view.phone, q: view.search, ...extra,
  }).toString();
}

async function load() {
  const seq = ++loadSeq;
  try {
    const data = await (await api(`/api/leads?${query({ page: view.page })}`)).json();
    if (seq !== loadSeq) return; // sudah ada permintaan yang lebih baru
    const pages = Math.max(1, Math.ceil(data.total / data.pageSize));
    if (view.page > pages) {
      view.page = pages;
      load();
      return;
    }
    message("error", "");
    for (const key of ["all", "new", "contacted"]) {
      $(`count-${key}`).textContent = data.counts[key].toLocaleString("id-ID");
    }
    for (const [key, count] of Object.entries(data.phoneCounts)) {
      $(`phone-${key}`).textContent = count.toLocaleString("id-ID");
    }
    for (const lead of data.items) {
      const recent = justSaved.get(lead.id);
      if (recent && seq <= recent.seq) lead.getcontactName = recent.name;
    }
    renderRows(data.items);
    const unfiltered = view.status === "all" && view.phone === "all";
    message("empty", data.items.length ? ""
      : view.search ? "Tidak ada lead yang cocok dengan pencarian."
      : unfiltered ? "Belum ada data. Scrape lewat extension atau klik Import CSV."
      : "Tidak ada lead dengan saringan ini.");
    $("page-info").textContent = `Halaman ${view.page} dari ${pages} · ${data.total.toLocaleString("id-ID")} lead`;
    $("prev").disabled = view.page <= 1;
    $("next").disabled = view.page >= pages;
    $("export-csv").disabled = $("export-xlsx").disabled = data.total === 0;
  } catch (err) {
    if (seq === loadSeq) message("error", `Gagal memuat data: ${err.message}`);
  }
}

async function setContacted(lead, box) {
  box.disabled = true;
  message("error", "");
  try {
    await api(`/api/leads/${lead.id}`, json("PATCH", { contacted: box.checked }));
    message("notice", `${lead.name} ditandai ${box.checked ? "sudah" : "belum"} dihubungi.`);
    await load();
  } catch (err) {
    box.checked = !box.checked; // kembalikan karena tidak tersimpan
    box.disabled = false;
    message("error", `Gagal menyimpan status: ${err.message}`);
  }
}

async function download(format) {
  message("error", "");
  try {
    const res = await api(`/api/leads/export?${query({ format })}`);
    const url = URL.createObjectURL(await res.blob());
    const a = document.createElement("a");
    a.href = url;
    a.download = `leads-${new Date().toISOString().slice(0, 10)}.${format}`;
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 10_000);
  } catch (err) {
    message("error", err.message);
  }
}

// Import dijalankan satu per satu, urut nama supaya data terlama masuk dulu.
async function importFiles(files) {
  message("error", "");
  const total = { read: 0, inserted: 0, duplicate: 0, invalid: 0 };
  $("import").disabled = true;
  try {
    for (const file of [...files].sort((a, b) => a.name.localeCompare(b.name))) {
      message("notice", `Mengimport ${file.name}...`);
      const res = await api(`/api/places/import?name=${encodeURIComponent(file.name)}`, {
        method: "POST",
        headers: { "Content-Type": "text/csv" },
        body: file,
      });
      const summary = await res.json();
      for (const key of Object.keys(total)) total[key] += summary[key];
    }
    message("notice",
      `Import selesai: ${total.read} baris, ${total.inserted} disimpan, ` +
      `${total.duplicate} duplikat dilewati, ${total.invalid} tidak valid.`);
  } catch (err) {
    message("notice", "");
    message("error", `Import gagal: ${err.message}`);
  } finally {
    $("import").disabled = false;
  }
  await load();
}

// ---------- Template WhatsApp ----------

function showDashboardPage(page) {
  for (const view of ["leads", "templates", "replies", "history-settings"]) {
    $(view + "-view").hidden = view !== page;
    $(view + "-menu").setAttribute("aria-pressed", String(view === page));
  }
  $("import").hidden = page !== "leads";
  if (page === "templates") void loadTemplates();
  if (page === "replies") void loadReplyStats();
  if (page === "history-settings") void loadHistorySettings();
}

function renderDefaultTemplate() {
  const select = $("template-default");
  select.replaceChildren(new Option("Tanpa template default", ""), ...templates.map((template) =>
    new Option(template.name, String(template.id))));
  select.value = defaultTemplateID;
  select.disabled = defaultTemplateSaving || templateSaving || !templates.length;
}

function renderTemplates() {
  if (!templates.length) {
    const empty = document.createElement("li");
    empty.className = "muted";
    empty.textContent = "Belum ada template.";
    $("template-list").replaceChildren(empty);
    return;
  }
  $("template-list").replaceChildren(...templates.map((template) => {
    const row = document.createElement("li");
    const button = document.createElement("button");
    button.type = "button";
    button.className = "secondary";
    button.textContent = template.name;
    button.setAttribute("aria-label", "Edit " + template.name);
    button.setAttribute("aria-pressed", String(template.id === templateID));
    button.addEventListener("click", () => openTemplateForm(template));
    row.append(button);
    return row;
  }));
}

async function loadTemplates() {
  const seq = ++templateSeq;
  message("template-error", "");
  try {
    const data = await (await api("/api/whatsapp-templates")).json();
    if (seq !== templateSeq) return;
    templates = data.templates;
    if (!defaultTemplateSaving) defaultTemplateID = String(data.defaultTemplateId ?? "");
    renderDefaultTemplate();
    renderTemplates();
  } catch (err) {
    if (seq === templateSeq) message("template-error", err.message);
  }
}

async function saveDefaultTemplate() {
  if (defaultTemplateSaving || templateSaving) return;
  const select = $("template-default");
  const templateId = select.value === "" ? null : Number(select.value);
  defaultTemplateSaving = true;
  select.disabled = true;
  message("template-error", "");
  message("template-notice", "");
  try {
    const saved = await (await api("/api/whatsapp-templates/default", json("PATCH", { templateId }))).json();
    defaultTemplateID = String(saved.defaultTemplateId ?? "");
    message("template-notice", "Pilihan template default disimpan.");
  } catch (err) {
    message("template-error", err.message);
  } finally {
    defaultTemplateSaving = false;
    renderDefaultTemplate();
  }
}

function openTemplateForm(template) {
  if (templateSaving) return;
  templateID = template?.id ?? null;
  $("template-form-title").textContent = template ? "Edit template" : "Tambah template";
  $("template-delete").hidden = !template;
  $("template-name").value = template?.name || "";
  introFields.forEach((id, i) => { $(id).value = template?.intros[i] || ""; });
  $("template-form").hidden = false;
  message("template-error", "");
  message("template-notice", "");
  renderTemplates();
  $("template-name").focus();
}

function closeTemplateForm() {
  templateID = null;
  $("template-form").reset();
  $("template-form").hidden = true;
  renderTemplates();
}

function setTemplateSaving(active) {
  templateSaving = active;
  for (const id of ["template-save", "template-cancel", "template-delete"]) $(id).disabled = active;
  $("template-default").disabled = active || defaultTemplateSaving || !templates.length;
}

async function saveTemplate(event) {
  event.preventDefault();
  if (templateSaving) return;
  setTemplateSaving(true);
  message("template-error", "");
  message("template-notice", "");
  const editing = templateID !== null;
  const path = "/api/whatsapp-templates" + (editing ? "/" + templateID : "");
  const body = {
    name: $("template-name").value,
    intros: introFields.map((id) => $(id).value),
  };
  try {
    await api(path, json(editing ? "PATCH" : "POST", body));
    if ($("app").hidden) return;
    closeTemplateForm();
    message("template-notice", "Template disimpan.");
    await loadTemplates();
  } catch (err) {
    if (!$("app").hidden) message("template-error", err.message);
  } finally {
    setTemplateSaving(false);
  }
}

async function deleteTemplate() {
  if (templateSaving || defaultTemplateSaving) return;
  const template = templates.find((item) => item.id === templateID);
  if (!template) return;
  const clearsDefault = String(template.id) === defaultTemplateID;
  const detail = clearsDefault ? " Pilihan default WA Companion juga akan dikosongkan." : "";
  if (!window.confirm(`Hapus template “${template.name}” secara permanen?${detail}`)) return;
  setTemplateSaving(true);
  message("template-error", "");
  message("template-notice", "");
  try {
    await api("/api/whatsapp-templates/" + template.id, { method: "DELETE" });
    if ($("app").hidden) return;
    templates = templates.filter((item) => item.id !== template.id);
    if (clearsDefault) defaultTemplateID = "";
    closeTemplateForm();
    message("template-notice", "Template dihapus.");
    await loadTemplates();
  } catch (err) {
    if (!$("app").hidden) message("template-error", err.message);
  } finally {
    setTemplateSaving(false);
    renderDefaultTemplate();
  }
}

// ---------- Aksi ----------

$("login-form").addEventListener("submit", login);
$("logout").addEventListener("click", logout);
$("leads-menu").addEventListener("click", () => showDashboardPage("leads"));
$("templates-menu").addEventListener("click", () => showDashboardPage("templates"));
$("template-new").addEventListener("click", () => openTemplateForm());
$("template-default").addEventListener("change", saveDefaultTemplate);
$("template-form").addEventListener("submit", saveTemplate);
$("template-cancel").addEventListener("click", closeTemplateForm);
$("template-delete").addEventListener("click", deleteTemplate);
$("refresh").addEventListener("click", load);
// Dua kelompok tombol saringan: status kontak dan jenis nomor.
for (const key of ["status", "phone"]) {
  const buttons = document.querySelectorAll(`[data-${key}]`);
  for (const button of buttons) {
    button.addEventListener("click", () => {
      view[key] = button.dataset[key];
      view.page = 1;
      for (const other of buttons) {
        other.setAttribute("aria-pressed", String(other === button));
      }
      message("notice", "");
      load();
    });
  }
}
$("search").addEventListener("input", () => {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(() => {
    view.search = $("search").value.trim();
    view.page = 1;
    load();
  }, 300);
});
$("prev").addEventListener("click", () => { view.page--; load(); });
$("next").addEventListener("click", () => { view.page++; load(); });
$("export-csv").addEventListener("click", () => download("csv"));
$("export-xlsx").addEventListener("click", () => download("xlsx"));
$("import").addEventListener("click", () => $("import-file").click());
$("import-file").addEventListener("change", async (event) => {
  await importFiles(event.target.files);
  event.target.value = "";
});
// Data bisa berubah oleh scraping atau pengguna lain selagi tab tidak dilihat.
document.addEventListener("visibilitychange", () => {
  if (!document.hidden && !$("app").hidden && !$("leads-view").hidden) load();
});

start();

function replyDuration(seconds) {
  if (seconds === null) return "—";
  if (seconds < 60) return "Kurang dari 1 menit";
  const minutes = Math.round(seconds / 60);
  const days = Math.floor(minutes / 1440);
  const hours = Math.floor(minutes / 60) % 24;
  return [days && days + " hari", hours && hours + " jam", minutes % 60 && minutes % 60 + " menit"]
    .filter(Boolean).join(" ");
}

async function loadReplyStats() {
  const refresh = $("replies-refresh");
  if (refresh.disabled) return;
  const session = historySession;
  refresh.disabled = true;
  message("replies-error", "");
  try {
    const data = await (await api(historyPath + "/stats")).json();
    if (session !== historySession) return;
    for (const who of ["client", "consultant"]) {
      $(who + "-duration").textContent = replyDuration(data[who + "Seconds"]);
      $(who + "-samples").textContent = Number(data[who + "Replies"]).toLocaleString("id-ID");
    }
  } catch (err) {
    if (session === historySession && !$("app").hidden) message("replies-error", err.message);
  } finally {
    if (session === historySession) refresh.disabled = false;
  }
}

function setHistoryControls(disabled) {
  historyControls.forEach((id) => { $(id).disabled = disabled; });
}

async function loadHistorySettings() {
  if (historySettingsBusy) return;
  const session = historySession;
  historySettingsBusy = true;
  setHistoryControls(true);
  message("history-settings-error", "");
  message("history-settings-notice", "");
  try {
    const data = await (await api(historyPath + "/settings")).json();
    if (session !== historySession) return;
    $("history-days").value = String(data.retentionDays);
    setHistoryControls(false);
  } catch (err) {
    if (session === historySession && !$("app").hidden) message("history-settings-error", err.message);
  } finally {
    if (session === historySession) historySettingsBusy = false;
  }
}

async function saveHistorySettings(event) {
  event.preventDefault();
  if (historySettingsBusy || $("history-settings-save").disabled) return;
  const retentionDays = Number($("history-days").value);
  if (!window.confirm(`Simpan pengaturan dan hapus permanen pesan yang lebih lama dari ${retentionDays} hari?`)) return;
  const session = historySession;
  historySettingsBusy = true;
  setHistoryControls(true);
  message("history-settings-error", "");
  message("history-settings-notice", "");
  try {
    const data = await (await api(historyPath + "/settings", json("PATCH", { retentionDays }))).json();
    if (session === historySession) message("history-settings-notice", `Pengaturan disimpan. ${data.deleted} pesan dihapus.`);
  } catch (err) {
    if (session === historySession && !$("app").hidden) message("history-settings-error", err.message);
  } finally {
    if (session === historySession) {
      historySettingsBusy = false;
      setHistoryControls(false);
    }
  }
}

$("replies-menu").addEventListener("click", () => showDashboardPage("replies"));
$("history-settings-menu").addEventListener("click", () => showDashboardPage("history-settings"));
$("replies-refresh").addEventListener("click", loadReplyStats);
$("history-settings-form").addEventListener("submit", saveHistorySettings);
