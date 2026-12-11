"use strict";

const $ = (id) => document.getElementById(id);

const view = { status: "all", phone: "all", country: "all", search: "", origin: "", columns: {}, page: 1 };
const leadOrigins = ["Google Maps", "Business Meeting", "Expo", "Relasi", "Website", "Media Sosial", "Lainnya"];
const roleNames = { admin: "Admin", consultant: "Business Consultant", viewer: "Viewer" };
const pages = ["leads", "new-lead", "templates", "replies", "history-settings", "users"];
let account = {};
let conversation = null;
const isAdmin = () => account.role === "admin";
const canEdit = () => isAdmin() || account.role === "consultant";
const PHONE_LABELS = { mobile: "HP", landline: "Kantor", voip: "VoIP", other: "Lainnya" };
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
  resetConversation();
  account = {};
  ++loadSeq;
  $("users-list").replaceChildren();
  $("users-form").reset();
  $("new-lead-form").reset();
  for (const id of ["users-error", "users-notice", "lead-create-error"]) message(id, "");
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
  document.querySelectorAll("[data-metric]").forEach(el => { el.textContent = "—"; });
  templates = [];
  defaultTemplateID = "";
  renderDefaultTemplate();
  closeTemplateForm();
  message("template-error", "");
  message("template-notice", "");
  message("login-error", text);
  $("username").focus();
}

function showApp(me) {
  account = me;
  $("account-name").textContent = me.username;
  $("account-role").textContent = roleNames[me.role] || "";
  for (const id of ["templates-menu", "users-menu", "export-csv", "export-xlsx"]) $(id).hidden = !isAdmin();
  $("history-retention-settings").hidden = !isAdmin();
  $("new-lead-menu").hidden = !canEdit();
  $("login").hidden = true;
  $("app").hidden = false;
  $("logout").hidden = me.local;
  showDashboardPage("replies");
}

async function start() {
  try {
    const me = await (await api("/api/auth/me")).json();
    if (me.authenticated) {
      showApp(me);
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
    showApp(await (await api("/api/auth/me")).json());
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
  new Date(iso).toLocaleString("id-ID", { dateStyle: "medium", timeStyle: "short", timeZone: "Asia/Jakarta" });

const followUpDay = new Intl.DateTimeFormat("en-CA", {
  year: "numeric", month: "numeric", day: "numeric", timeZone: "Asia/Jakarta",
});
function calendarDay(date) {
  const parts = followUpDay.formatToParts(date);
  const part = (name) => Number(parts.find(({ type }) => type === name).value);
  return Date.UTC(part("year"), part("month") - 1, part("day"));
}

function lastContact(iso) {
  const date = new Date(iso);
  const days = Math.max(0, (calendarDay(new Date()) - calendarDay(date)) / 86_400_000);
  const level = days === 0 ? "today" : days <= 2 ? "yellow" : days <= 4 ? "amber" : days <= 7 ? "orange" : "red";
  const badge = document.createElement("span");
  badge.className = "follow-up follow-up-" + level;
  badge.textContent = days === 0 ? "Hari ini" : days + " hari lalu";
  const when = document.createElement("time");
  when.dateTime = iso;
  when.textContent = formatTime(iso);
  const detail = document.createElement("div");
  detail.className = "last-contact";
  detail.append(badge, when);
  return detail;
}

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
  box.disabled = !canEdit();
  box.setAttribute("aria-label", `Sudah dihubungi: ${lead.name}`);
  box.addEventListener("change", () => setContacted(lead, box));
  label.append(box, lead.contactedAt ? "Sudah" : "Belum");
  status.append(label);
  const last = lead.lastContactedAt || lead.contactedAt;
  if (last) status.append(lastContact(last));
  if (canEdit() && last) {
    const record = document.createElement("button");
    record.type = "button";
    record.className = "secondary record-contact";
    record.textContent = "Catat kontak";
    record.setAttribute("aria-label", "Catat kontak baru untuk " + lead.name);
    record.addEventListener("click", async () => {
      record.disabled = true;
      message("error", "");
      try {
        await api("/api/leads/" + lead.id + "/record-contact", { method: "POST" });
        message("notice", "Kontak terbaru untuk " + lead.name + " dicatat.");
        await load();
      } catch (error) {
        message("error", error.message);
      } finally {
        record.disabled = false;
      }
    });
    status.append(record);
  }

  const name = cell(row, "name");
  const title = document.createElement(canEdit() ? "button" : "strong");
  title.textContent = lead.name;
  if (canEdit()) {
    title.type = "button";
    title.className = "lead-conversation-link";
    title.setAttribute("aria-label", "Lihat percakapan WhatsApp untuk " + lead.name);
    title.addEventListener("click", () => openConversation(lead));
  }
  name.append(title);
  if (lead.mapsUrl) link(name, "Buka di Maps", lead.mapsUrl);
  cell(row, "lead-type", "Tipe lead").textContent = lead.leadType || "PENDING";
  cell(row, "lead-origin", "Asal lead").append(canEdit() ? originControl(lead) : lead.origin);

  cell(row, "address", "Alamat").append(lead.address || "-");

  const phone = cell(row, "phone", "Telepon");
  if (lead.phone) {
    const details = document.createElement("div");
    details.className = "phone-details";
    const number = document.createElement("span");
    number.textContent = lead.phone;
    const country = document.createElement("span");
    country.className = "badge";
    country.textContent = lead.phoneCountry || "Negara tidak diketahui";
    details.append(number, country);
    if (PHONE_LABELS[lead.phoneType]) {
      const badge = document.createElement("span");
      badge.className = `badge ${lead.phoneType}`;
      badge.textContent = PHONE_LABELS[lead.phoneType];
      details.append(badge);
    }
    phone.append(details);
    // Hanya nomor HP; membuka chat tidak mengirim pesan dan tidak mengubah status.
    if (lead.phoneType === "mobile" && isAdmin()) {
      const chat = document.createElement("a");
      chat.className = "wa";
      chat.dataset.leadId = lead.id;
      chat.dataset.leadType = lead.leadType;
      chat.dataset.contactedAt = lead.contactedAt || "";
      chat.dataset.getcontactName = lead.getcontactName;
      chat.textContent = "Chat WhatsApp";
      chat.href = "/api/leads/" + lead.id + "/whatsapp";
      chat.target = "_blank";
      chat.rel = "noreferrer";
      chat.setAttribute("aria-label", `Chat WhatsApp: ${lead.name}`);
      phone.append(chat);
    }
  } else {
    phone.append("-");
  }

  cell(row, "getcontact", "Nama Getcontact").append(canEdit() ? getcontactInput(lead) : (lead.getcontactName || "-"));

  const site = cell(row, "website", "Website");
  if (lead.website) link(site, lead.website, lead.website);
  else site.append("-");

  cell(row, "created", "Tanggal dibuat").append(formatTime(lead.createdAt));
  return row;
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
    status: view.status, phone: view.phone, country: view.country, origin: view.origin, q: view.search, ...view.columns, ...extra,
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
    for (const key of ["all", "mobile", "landline", "voip", "other", "none"]) {
      $(`phone-${key}`).textContent = (data.phoneCounts[key] ?? 0).toLocaleString("id-ID");
    }
    for (const lead of data.items) {
      const recent = justSaved.get(lead.id);
      if (recent && seq <= recent.seq) lead.getcontactName = recent.name;
    }
    renderRows(data.items);
    const unfiltered = view.status === "all" && view.phone === "all" && view.country === "all" &&
      !view.origin && !Object.values(view.columns).some(Boolean);
    message("empty", data.items.length ? ""
      : view.search ? "Tidak ada lead yang cocok dengan pencarian."
      : unfiltered ? "Belum ada lead."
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

// ---------- Template WhatsApp ----------

function showDashboardPage(page) {
  if (!pages.includes(page) || $(page + "-menu").hidden) return;
  for (const view of pages) {
    $(view + "-view").hidden = view !== page;
    $(view + "-menu").setAttribute("aria-pressed", String(view === page));
  }
  $("add-lead").hidden = page !== "leads" || !canEdit();
  $("page-title").textContent = $(page + "-menu").textContent.trim();
  setMenu(false);
  if (page === "leads") void load();
  if (page === "users") void loadUsers();
  if (page === "new-lead") $("lead-name").focus();
  if (page === "templates") void loadTemplates();
  if (page === "replies") void loadReplyStats();
  if (page === "history-settings" && isAdmin()) void loadHistorySettings();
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
// Tombol dan pilihan saringan memakai nilai yang sama.
for (const key of ["status", "phone", "country"]) {
  const buttons = document.querySelectorAll(`[data-${key}]`);
  const select = $(key + "-filter");
  function apply(value) {
    view[key] = select.value = value;
    view.page = 1;
    for (const button of buttons) {
      button.setAttribute("aria-pressed", String(button.dataset[key] === value));
    }
    message("notice", "");
    load();
  }
  select.addEventListener("change", () => apply(select.value));
  for (const button of buttons) button.addEventListener("click", () => apply(button.dataset[key]));
}
const columnInputs = document.querySelectorAll("[data-column]");
function applyTextFilters() {
  view.search = $("search").value.trim();
  for (const input of columnInputs) view.columns[input.dataset.column] = input.value.trim();
  view.page = 1;
  clearTimeout(searchTimer);
  searchTimer = setTimeout(load, 300);
}
$("search").addEventListener("input", applyTextFilters);
for (const input of columnInputs) input.addEventListener("input", applyTextFilters);
$("prev").addEventListener("click", () => { view.page--; load(); });
$("next").addEventListener("click", () => { view.page++; load(); });
$("export-csv").addEventListener("click", () => download("csv"));
$("export-xlsx").addEventListener("click", () => download("xlsx"));
// Data bisa berubah oleh scraping atau pengguna lain selagi tab tidak dilihat.
document.addEventListener("visibilitychange", () => {
  if (!document.hidden && !$("app").hidden && !$("leads-view").hidden) load();
});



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
    for (const el of document.querySelectorAll("[data-metric]")) {
      el.textContent = data[el.dataset.metric].toLocaleString("id-ID");
    }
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

function setMenu(open) {
  $("app").classList.toggle("menu-open", open);
  $("menu-toggle").setAttribute("aria-expanded", String(open));
}

function originOptions() {
  return leadOrigins.map((name) => new Option(name, name));
}

function originControl(lead) {
  const input = document.createElement("select");
  input.setAttribute("aria-label", "Asal lead " + lead.name);
  input.replaceChildren(...originOptions());
  input.value = lead.origin;
  input.addEventListener("change", async () => {
    input.disabled = true;
    message("error", "");
    try {
      const result = await api("/api/leads/" + lead.id, json("PATCH", { origin: input.value }));
      lead.origin = (await result.json()).origin;
      await load();
    } catch (error) {
      input.value = lead.origin;
      message("error", error.message);
    } finally {
      input.disabled = false;
    }
  });
  return input;
}

async function createLead(event) {
  event.preventDefault();
  const form = event.currentTarget;
  const current = account;
  $("lead-create-submit").disabled = true;
  message("lead-create-error", "");
  try {
    await api("/api/leads", json("POST", Object.fromEntries(new FormData(form))));
    if (current !== account) return;
    form.reset();
    view.page = 1;
    showDashboardPage("leads");
    message("notice", "Lead berhasil disimpan.");
  } catch (error) {
    if (current === account) message("lead-create-error", error.message);
  } finally {
    $("lead-create-submit").disabled = false;
  }
}

function userRow(user) {
  const row = document.createElement("li");
  const name = document.createElement("strong");
  name.textContent = user.username;
  const role = document.createElement("select");
  role.setAttribute("aria-label", "Peran " + user.username);
  role.replaceChildren(...Object.entries(roleNames).map(([key, value]) => new Option(value, key)));
  role.value = user.role;
  const label = document.createElement("label");
  const active = document.createElement("input");
  active.type = "checkbox";
  active.checked = user.active;
  label.append(active, " Aktif");
  const button = document.createElement("button");
  button.type = "button";
  button.className = "secondary";
  button.textContent = "Simpan";
  const controls = [role, active, button];
  const setDisabled = (disabled) => controls.forEach((control) => { control.disabled = disabled; });
  setDisabled(user.username === account.username);
  button.addEventListener("click", async () => {
    const current = account;
    setDisabled(true);
    message("users-error", "");
    message("users-notice", "");
    try {
      await api("/api/users/" + encodeURIComponent(user.username), json("PATCH", { role: role.value, active: active.checked }));
      if (current === account) message("users-notice", "Akses " + user.username + " disimpan.");
    } catch (error) {
      if (current === account) message("users-error", error.message);
    } finally {
      setDisabled(false);
    }
  });
  row.append(name, role, label, button);
  return row;
}

async function loadUsers() {
  const current = account;
  message("users-error", "");
  try {
    const users = await (await api("/api/users")).json();
    if (current === account) $("users-list").replaceChildren(...users.map(userRow));
  } catch (error) {
    if (current === account) message("users-error", error.message);
  }
}

async function createUser(event) {
  event.preventDefault();
  const form = event.currentTarget;
  const current = account;
  $("users-create").disabled = true;
  message("users-error", "");
  message("users-notice", "");
  try {
    await api("/api/users", json("POST", Object.fromEntries(new FormData(form))));
    if (current !== account) return;
    form.reset();
    message("users-notice", "Akun berhasil dibuat.");
    await loadUsers();
  } catch (error) {
    if (current === account) message("users-error", error.message);
  } finally {
    $("users-create").disabled = false;
  }
}

$("origin-filter").replaceChildren(new Option("Semua asal", ""), ...originOptions());
$("lead-origin").replaceChildren(new Option("Pilih asal lead", ""), ...originOptions());
$("origin-filter").addEventListener("change", (event) => {
  view.origin = event.target.value;
  view.page = 1;
  void load();
});
$("menu-toggle").addEventListener("click", () => setMenu(!$("app").classList.contains("menu-open")));
document.addEventListener("keydown", (event) => {
  if (event.key === "Escape" && $("app").classList.contains("menu-open")) {
    setMenu(false);
    $("menu-toggle").focus();
  }
});
for (const id of ["users", "new-lead"]) $(id + "-menu").addEventListener("click", () => showDashboardPage(id));
$("add-lead").addEventListener("click", () => showDashboardPage("new-lead"));
$("lead-create-cancel").addEventListener("click", () => {
  $("new-lead-form").reset();
  message("lead-create-error", "");
  showDashboardPage("leads");
});
$("new-lead-form").addEventListener("submit", createLead);
$("users-form").addEventListener("submit", createUser);

function resetConversation() {
  conversation = null;
  if ($("conversation").open) $("conversation").close();
  $("conversation-messages").replaceChildren();
  $("conversation-phone").textContent = "";
  $("conversation-title").textContent = "Percakapan WhatsApp";
  $("conversation-older").hidden = true;
  message("conversation-error", "");
  message("conversation-status", "");
}

function openConversation(lead) {
  resetConversation();
  conversation = { id: lead.id, before: "", busy: false };
  $("conversation-title").textContent = lead.name;
  $("conversation").showModal();
  void loadConversation();
}

function chatBubble(msg) {
  const item = document.createElement("li");
  item.className = msg.outgoing ? "conversation-outgoing" : "conversation-incoming";
  const meta = document.createElement("div");
  meta.className = "conversation-meta";
  const time = document.createElement("time");
  time.dateTime = msg.sentAt;
  time.textContent = formatTime(msg.sentAt);
  meta.append(msg.outgoing ? "Business Consultant" : "Klien", time);
  item.append(meta);
  if (msg.kind === "media" || !msg.body) {
    const kind = document.createElement("div");
    kind.className = "muted";
    kind.textContent = msg.kind === "media" ? "Lampiran WhatsApp" : "Pesan tanpa teks tersimpan";
    item.append(kind);
  }
  if (msg.body) {
    const body = document.createElement("div");
    body.className = "conversation-body";
    body.textContent = msg.body;
    item.append(body);
  }
  return item;
}

async function loadConversation() {
  const current = conversation;
  if (!current || current.busy) return;
  const before = current.before;
  const scroll = $("conversation-scroll");
  const older = $("conversation-older");
  const messages = $("conversation-messages");
  current.busy = true;
  older.disabled = true;
  message("conversation-error", "");
  message("conversation-status", "Memuat percakapan...");
  try {
    const path = "/api/leads/" + current.id + "/conversation" + (before ? "?before=" + encodeURIComponent(before) : "");
    const data = await (await api(path)).json();
    if (conversation !== current) return;
    $("conversation-title").textContent = data.name;
    $("conversation-phone").textContent = data.phone || "";
    const anchor = messages.firstElementChild;
    const anchorTop = anchor?.getBoundingClientRect().top;
    messages.prepend(...data.messages.map(chatBubble));
    current.before = data.nextBefore || "";
    older.hidden = !current.before;
    message("conversation-status", messages.childElementCount ? "" : "Belum ada pesan WhatsApp tersimpan untuk nomor lead ini.");
    if (anchor) scroll.scrollTop += anchor.getBoundingClientRect().top - anchorTop;
    else scroll.scrollTop = scroll.scrollHeight;
  } catch (error) {
    if (conversation !== current) return;
    message("conversation-status", "");
    message("conversation-error", error.message);
  } finally {
    if (conversation === current) {
      current.busy = false;
      older.disabled = false;
    }
  }
}

$("conversation").addEventListener("close", () => {
  if (!$("conversation").open) resetConversation();
});
$("conversation-older").addEventListener("click", loadConversation);
start();
