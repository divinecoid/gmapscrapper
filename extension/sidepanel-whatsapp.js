const $ = (id) => document.getElementById(id);
const whatsappOrigin = "https://web.whatsapp.com/";

function phoneForWhatsApp(value) {
  return value.replace(/\D/g, "").replace(/^(0|620?)/, "62");
}

export function setupCompanion({ api, origin }) {
  const introButtons = Array.from($("whatsapp-intros").querySelectorAll("button"));
  const leadTypeButtons = Array.from($("whatsapp-lead-types").querySelectorAll("button"));
  const getcontactInput = $("whatsapp-getcontact-name");
  const getcontactEdits = new Map();
  let accessible = false;
  let leadTypesAvailable = false;
  let showCompanion = false;
  let tabId;
  let chat;
  let loadingChat = false;
  let savingLeadType = false;
  let tabVersion = 0;
  let listVersion = 0;
  let page = 1;
  let contacts = [];
  let searchTimer;

  const leadKey = (lead) => lead.origin + "/" + lead.id;
  const listedLead = (lead) => lead && contacts.find((item) => item.id === lead.id && item.origin === lead.origin);

  function renderPanels() {
    $("scraper-tab").setAttribute("aria-pressed", String(!showCompanion));
    $("whatsapp-tab").setAttribute("aria-pressed", String(showCompanion));
    $("whatsapp-tab").disabled = tabId === undefined;
    $("scraper").hidden = !accessible || showCompanion;
    $("whatsapp").hidden = !accessible || !showCompanion;
  }

  function leadTypeResult(text, failed = false) {
    const result = $("whatsapp-lead-type-result");
    result.textContent = text;
    result.hidden = !text;
    result.classList.toggle("error", failed);
  }

  function canSetLeadType(leadType) {
    return leadTypesAvailable && tabId !== undefined && !loadingChat && !savingLeadType &&
      (chat?.ready || (chat?.flagOnly && leadType === "INVALID"));
  }

  function renderLeadTypes() {
    const lead = chat?.lead;
    const listed = listedLead(lead);
    const current = listed?.leadType || lead?.leadType || "PENDING";
    for (const button of leadTypeButtons) {
      button.disabled = !canSetLeadType(button.textContent);
      button.setAttribute("aria-pressed", String(Boolean(lead) && current === button.textContent));
    }
    $("whatsapp-lead-type-unavailable").hidden = leadTypesAvailable;
  }

  function getcontactLead() {
    if (!chat?.ready && !chat?.flagOnly) return null;
    return listedLead(chat.lead) || chat.lead;
  }

  function renderGetcontact() {
    const lead = getcontactLead();
    const edit = lead && getcontactEdits.get(leadKey(lead));
    const value = edit?.value ?? lead?.getcontactName ?? "";
    $("whatsapp-getcontact").hidden = !lead;
    getcontactInput.disabled = !lead || loadingChat;
    if (value !== getcontactInput.value) getcontactInput.value = value;
    getcontactInput.classList.toggle("saved", edit
      ? !edit.saving && !edit.error && edit.value === edit.saved && (edit.confirmed || Boolean(edit.saved))
      : Boolean(value));
    getcontactInput.classList.toggle("failed", Boolean(edit?.error));
    const status = $("whatsapp-getcontact-result");
    status.textContent = edit?.error || (edit?.saving ? "Menyimpan nama Getcontact…" : "");
    status.hidden = !status.textContent;
  }

  async function saveGetcontact(edit) {
    clearTimeout(edit.timer);
    const key = leadKey(edit.lead);
    if (!accessible || edit.lead.origin !== origin() || edit.saving || getcontactEdits.get(key) !== edit) return;

    const raw = edit.value;
    const name = raw.trim();
    if (name === edit.saved) {
      edit.value = name;
      renderGetcontact();
      return;
    }
    edit.saving = true;
    edit.error = "";
    renderGetcontact();
    try {
      const response = await api("/api/leads/" + edit.lead.id, {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ getcontactName: name }),
      });
      const saved = await response.json();
      if (getcontactEdits.get(key) !== edit || edit.lead.origin !== origin()) return;
      edit.saved = saved.getcontactName;
      edit.confirmed = true;
      if (edit.value === raw) edit.value = edit.saved;
      const listed = listedLead(edit.lead);
      if (listed) listed.getcontactName = edit.saved;
      if (chat?.lead && leadKey(chat.lead) === key) chat.lead.getcontactName = edit.saved;
      chrome.tabs.sendMessage(edit.tabId, {
        type: "update-whatsapp-lead-details", id: edit.lead.id,
        origin: edit.lead.origin, getcontactName: edit.saved,
      }).catch(() => {});
    } catch (error) {
      if (edit.value.trim() === name) edit.error = error.message;
    } finally {
      edit.saving = false;
      renderGetcontact();
      if (edit.value.trim() !== name && edit.value.trim() !== edit.saved) saveGetcontact(edit);
    }
  }

  function renderChat(next) {
    const previous = chat?.lead;
    chat = next && accessible && next.lead.origin === origin() ? next : null;
    if (chat?.lead.id !== previous?.id || chat?.lead.origin !== previous?.origin) leadTypeResult("");
    $("whatsapp-chat").hidden = !chat;
    $("whatsapp-company").textContent = chat?.lead.name || "";
    $("whatsapp-phone").textContent = chat ? "+" + chat.lead.phone : "";
    for (const button of introButtons) button.disabled = !chat?.ready || loadingChat;
    const listed = listedLead(chat?.lead);
    const contacted = chat?.contactedAt === undefined ? listed?.contactedAt : chat.contactedAt;
    const contact = $("whatsapp-contact");
    contact.classList.toggle("error", chat?.status === "error");
    contact.textContent = chat?.status === "saving" ? "Menyimpan status kontak…" :
      chat?.status === "error" ? chat.error : "";
    contact.hidden = !contact.textContent;
    $("whatsapp-contact-toggle").hidden = !chat?.ready;
    const checkbox = $("whatsapp-contact-checkbox");
    checkbox.checked = Boolean(contacted);
    checkbox.disabled = !chat?.ready || loadingChat || chat?.status === "saving";
    renderGetcontact();
    renderLeadTypes();
    renderContacts();
  }

  async function updateTab() {
    const version = ++tabVersion;
    const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
    if (version !== tabVersion) return;
    const next = tab?.url?.startsWith(whatsappOrigin) ? tab.id : undefined;
    const entering = next !== undefined && tabId === undefined;
    const changed = next !== tabId;
    if (changed) {
      tabId = next;
      loadingChat = false;
      $("whatsapp-feedback").textContent = "";
      renderChat(null);
    }
    if (entering) showCompanion = true;
    if (tabId === undefined) showCompanion = false;
    renderPanels();
    if (accessible && tabId !== undefined) {
      const result = await chrome.tabs.sendMessage(tabId, { type: "get-whatsapp-state" }).catch(() => null);
      if (version === tabVersion) renderChat(result);
    }
    if (changed) loadContacts();
  }

  function setAccess(allowed, supportsLeadTypes) {
    if (leadTypesAvailable !== supportsLeadTypes) {
      leadTypesAvailable = supportsLeadTypes;
      renderLeadTypes();
    }
    if (accessible === allowed) return;
    accessible = allowed;
    if (!allowed) {
      listVersion += 1;
      contacts = [];
      for (const edit of getcontactEdits.values()) clearTimeout(edit.timer);
      getcontactEdits.clear();
      page = 1;
      renderChat(null);
      $("whatsapp-list-status").textContent = "";
      $("whatsapp-pages").hidden = true;
    }
    renderPanels();
    if (allowed) {
      updateTab().catch(console.error);
      loadContacts();
    }
  }

  async function choose(lead) {
    if (loadingChat || tabId === undefined || !accessible) return;
    const id = tabId;
    loadingChat = true;
    $("whatsapp-feedback").textContent = "Membuka chat " + lead.name + "…";
    renderChat(chat);
    let response;
    try {
      const data = await (await api("/api/leads/" + lead.id + "/whatsapp-drafts")).json();
      if (tabId !== id || !accessible || lead.origin !== origin()) return;
      response = await chrome.tabs.sendMessage(id, { type: "choose-whatsapp-lead", lead, drafts: data.drafts });
    } catch (error) {
      response = { error: error.status === 404
        ? "Template lead belum tersedia di server."
        : error.message };
    } finally {
      if (tabId === id) loadingChat = false;
    }
    if (tabId !== id || !accessible) return;
    $("whatsapp-feedback").textContent = response?.state?.ready
      ? "Pilih intro, lalu tekan Enter di kolom WhatsApp."
      : response?.error || "Muat ulang WhatsApp Web dan coba lagi.";
    renderChat(response?.state || chat);
  }

  function renderContacts() {
    $("whatsapp-leads").replaceChildren(...contacts.map((lead) => {
      const item = document.createElement("li");
      const button = document.createElement("button");
      button.type = "button";
      button.className = "secondary contact-item";
      button.disabled = loadingChat;
      const active = (chat?.ready || chat?.flagOnly) && chat.lead.id === lead.id;
      button.setAttribute("aria-pressed", String(Boolean(active)));
      const company = document.createElement("strong");
      company.textContent = lead.name;
      const phone = document.createElement("span");
      phone.textContent = "+" + lead.phone;
      const status = document.createElement("span");
      status.className = "badge " + (lead.contactedAt ? "online" : "");
      status.textContent = lead.contactedAt ? "Sudah dihubungi" : "Belum dihubungi";
      const leadType = document.createElement("span");
      leadType.className = "badge lead-type-badge";
      leadType.textContent = lead.leadType || "PENDING";
      button.append(company, phone, status, leadType);
      button.addEventListener("click", () => choose(lead));
      item.append(button);
      return item;
    }));
  }

  async function loadContacts() {
    const version = ++listVersion;
    if (!accessible || !showCompanion || tabId === undefined) return;
    const status = $("whatsapp-list-status");
    status.textContent = "Memuat kontak…";
    try {
      const params = new URLSearchParams({
        phone: "mobile",
        status: $("whatsapp-filter").value,
        page,
        q: $("whatsapp-search").value.trim(),
      });
      const server = origin();
      const response = await api("/api/leads?" + params);
      const result = await response.json();
      if (version !== listVersion) return;
      const pages = Math.max(1, Math.ceil(result.total / result.pageSize));
      if (page > pages) {
        page = pages;
        return loadContacts();
      }
      contacts = result.items.map((lead) => ({ ...lead, phone: phoneForWhatsApp(lead.phone), origin: server }))
        .filter((lead) => /^628\d{7,12}$/.test(lead.phone));
      renderChat(chat);
      status.textContent = result.total
        ? "Halaman " + page + " dari " + pages + " · " + result.total.toLocaleString("id-ID") + " kontak"
        : "Tidak ada kontak yang cocok.";
      $("whatsapp-pages").hidden = pages < 2;
      $("whatsapp-prev").disabled = page <= 1;
      $("whatsapp-next").disabled = page >= pages;
    } catch (error) {
      if (version !== listVersion) return;
      contacts = [];
      renderLeadTypes();
      renderContacts();
      $("whatsapp-pages").hidden = true;
      status.textContent = error.status === 401 ? "Masuk kembali untuk melihat kontak." : error.message;
    }
  }

  async function saveLeadType(leadType) {
    const lead = chat?.lead;
    const id = tabId;
    if (!canSetLeadType(leadType)) return;
    const isSelected = () => tabId === id && chat?.lead.id === lead.id && chat.lead.origin === lead.origin;
    savingLeadType = true;
    renderLeadTypes();
    leadTypeResult("Menyimpan tipe lead…");
    try {
      const response = await api("/api/leads/" + lead.id, {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ leadType }),
      });
      const saved = await response.json();
      if (isSelected()) {
        chat.lead.leadType = saved.leadType;
        leadTypeResult("Tipe lead disimpan.");
      }
      chrome.tabs.sendMessage(id, {
        type: "update-whatsapp-lead-details", id: lead.id, origin: lead.origin, leadType: saved.leadType,
      }).catch(() => {});
      if (accessible && lead.origin === origin()) {
        contacts = contacts.map((item) => item.id === lead.id && item.origin === lead.origin
          ? { ...item, leadType: saved.leadType } : item);
        renderContacts();
        loadContacts();
      }
    } catch (error) {
      if (isSelected()) leadTypeResult(error.message, true);
    } finally {
      savingLeadType = false;
      renderLeadTypes();
    }
  }

  for (const button of leadTypeButtons) {
    button.addEventListener("click", () => saveLeadType(button.textContent));
  }

  getcontactInput.addEventListener("input", () => {
    const lead = getcontactLead();
    if (!lead || tabId === undefined || loadingChat) return;
    const key = leadKey(lead);
    const edit = getcontactEdits.get(key) || { lead, saved: lead.getcontactName || "" };
    edit.value = getcontactInput.value;
    edit.tabId = tabId;
    edit.error = "";
    getcontactEdits.set(key, edit);
    clearTimeout(edit.timer);
    edit.timer = setTimeout(() => saveGetcontact(edit), 400);
    renderGetcontact();
  });
  getcontactInput.addEventListener("blur", () => {
    const lead = getcontactLead();
    const edit = lead && getcontactEdits.get(leadKey(lead));
    if (edit) saveGetcontact(edit);
  });
  getcontactInput.addEventListener("keydown", (event) => {
    if (event.key !== "Enter" || event.isComposing) return;
    event.preventDefault();
    getcontactInput.blur();
  });

  for (const [index, button] of introButtons.entries()) {
    button.addEventListener("click", async () => {
      const id = tabId;
      const lead = chat?.lead;
      if (!lead || !chat.ready || id === undefined) return;
      const result = await chrome.tabs.sendMessage(id, { type: "insert-whatsapp-intro", index, id: lead.id })
        .catch(() => null);
      if (tabId !== id || chat?.lead.id !== lead.id) return;
      $("whatsapp-feedback").textContent = result?.inserted
        ? "Intro " + (index + 1) + " siap. Tekan Enter di kolom WhatsApp."
        : result?.error || "Pilih kembali kontak di WA Companion.";
    });
  }
  $("whatsapp-contact-checkbox").addEventListener("change", async (event) => {
    const id = tabId;
    const lead = chat?.lead;
    if (!lead || !chat.ready || loadingChat || chat.status === "saving" || id === undefined) return;
    const checkbox = event.currentTarget;
    checkbox.disabled = true;
    const result = await chrome.tabs.sendMessage(id, {
      type: "set-whatsapp-contact", id: lead.id, origin: lead.origin, contacted: checkbox.checked,
    })
      .catch(() => null);
    if (tabId !== id || chat?.lead.id !== lead.id || chat.lead.origin !== lead.origin) return;
    if (result?.lead?.id === lead.id && result.lead.origin === lead.origin) renderChat(result);
    else {
      renderChat(chat);
      $("whatsapp-feedback").textContent = "Pilih ulang kontak di WA Companion, lalu coba simpan lagi.";
    }
  });
  $("whatsapp-filter").addEventListener("change", () => {
    page = 1;
    loadContacts();
  });
  $("whatsapp-search").addEventListener("input", () => {
    clearTimeout(searchTimer);
    page = 1;
    searchTimer = setTimeout(loadContacts, 250);
  });
  $("whatsapp-prev").addEventListener("click", () => {
    page -= 1;
    loadContacts();
  });
  $("whatsapp-next").addEventListener("click", () => {
    page += 1;
    loadContacts();
  });
  $("scraper-tab").addEventListener("click", () => {
    showCompanion = false;
    renderPanels();
  });
  $("whatsapp-tab").addEventListener("click", () => {
    if (tabId === undefined) return;
    showCompanion = true;
    renderPanels();
    loadContacts();
  });
  const refresh = () => updateTab().catch(console.error);
  chrome.tabs.onActivated.addListener(refresh);
  chrome.tabs.onUpdated.addListener((id, change, tab) => {
    if (tab.active && (change.url || change.status === "complete")) refresh();
  });
  chrome.runtime.onMessage.addListener((message, sender) => {
    if (!accessible || tabId === undefined || sender.tab?.id !== tabId) return;
    if (message.type === "whatsapp-state-changed") renderChat(message.state);
    if (message.type === "whatsapp-contact-saved" && message.origin === origin()) {
      contacts = contacts.map((lead) => lead.id === message.id && lead.origin === message.origin
        ? { ...lead, contactedAt: message.contactedAt } : lead);
      renderContacts();
      loadContacts();
    }
  });

  refresh();
  return { setAccess };
}
