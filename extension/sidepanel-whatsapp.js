const $ = (id) => document.getElementById(id);
const whatsappOrigin = "https://web.whatsapp.com/";
const templateRefreshInterval = 3000;
const missingWhatsAppReceiver = (error) => /Receiving end does not exist/i.test(error?.message);
const unavailableWhatsApp = "WA Companion belum bisa tersambung. Muat ulang WhatsApp Web lalu coba lagi.";
const reselectWhatsAppContact = "WhatsApp Web sudah dimuat ulang. Pilih kembali kontak di WA Companion.";

function connectionStatus(text) {
  const status = $("whatsapp-connection");
  status.textContent = text;
  status.hidden = !text;
}

function reloadWhatsApp(id) {
  return new Promise((resolve, reject) => {
    const finish = (error) => {
      clearTimeout(timer);
      chrome.tabs.onUpdated.removeListener(updated);
      chrome.tabs.onRemoved.removeListener(removed);
      if (error) reject(error);
      else resolve();
    };
    const updated = (tabId, change, tab) => {
      if (tabId !== id) return;
      if (!tab.url?.startsWith(whatsappOrigin)) finish(new Error(unavailableWhatsApp));
      else if (change.status === "complete") finish();
    };
    const removed = (tabId) => {
      if (tabId === id) finish(new Error(unavailableWhatsApp));
    };
    const timer = setTimeout(() => finish(new Error(unavailableWhatsApp)), 30000);
    chrome.tabs.onUpdated.addListener(updated);
    chrome.tabs.onRemoved.addListener(removed);
    chrome.tabs.reload(id).catch(() => finish(new Error(unavailableWhatsApp)));
  });
}

function contactPhoneLabel(lead) {
  const number = "+" + lead.phone;
  if (lead.phoneType === "mobile") return number + " · HP";
  if (lead.phoneType === "landline") return number + " · Kantor";
  if (lead.phoneType === "voip") return number + " · VoIP";
  return number + " · Lainnya";
}

export function setupCompanion({ api, origin }) {
  const introButtons = Array.from($("whatsapp-intros").querySelectorAll("button"));
  const leadTypeButtons = Array.from($("whatsapp-lead-types").querySelectorAll("button"));
  const getcontactInput = $("whatsapp-getcontact-name");
  const templateSelect = $("whatsapp-template");
  const getcontactEdits = new Map();
  const contactCards = new Map();
  const pendingFields = new Set();
  const whatsappReloads = new Map();
  const attemptedReloads = new Set();
  let accessible = false;
  let leadTypesAvailable = false;
  let leadTypeFilterAvailable = false;
  let activePanel = "scraper";
  let tabId;
  let chat;
  let loadingChat = false;
  let changingTemplate = false;
  let templateVersion = 0;
  let templateChoice = "";
  let defaultTemplateId = "";
  let templateOverride = null;
  let templateLoad;
  let templateRefreshTimer;
  let templatesReady = false;
  let savingLeadType = false;
  let tabVersion = 0;
  let listVersion = 0;
  let page = 1;
  let contacts = [];
  let searchTimer;

  const leadKey = (lead) => lead.origin + "/" + lead.id;
  const fieldKey = (lead, field) => leadKey(lead) + "/" + field;
  const listedLead = (lead) => lead && contacts.find((item) => item.id === lead.id && item.origin === lead.origin);
  const patchLead = async (lead, change) => {
    const response = await api("/api/leads/" + lead.id, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(change),
    });
    return response.json();
  };

  async function sendWhatsApp(id, message, retry = false) {
    const send = async () => {
      if (tabId !== id || !accessible || (message.lead && message.lead.origin !== origin())) {
        throw new Error(unavailableWhatsApp);
      }
      const result = await chrome.tabs.sendMessage(id, message, { frameId: 0 });
      attemptedReloads.delete(id);
      return result;
    };
    if (!whatsappReloads.has(id)) {
      try {
        return await send();
      } catch (error) {
        if (!missingWhatsAppReceiver(error)) throw error;
      }
    }

    let recovery = whatsappReloads.get(id);
    if (!recovery) {
      if (attemptedReloads.has(id)) throw new Error(unavailableWhatsApp);
      attemptedReloads.add(id);
      recovery = (async () => {
        const tab = await chrome.tabs.get(id).catch(() => null);
        if (tabId !== id || !accessible || !tab?.active || !tab.url?.startsWith(whatsappOrigin)) {
          attemptedReloads.delete(id);
          throw new Error(unavailableWhatsApp);
        }
        connectionStatus("Menyambungkan kembali ke WhatsApp Web…");
        await reloadWhatsApp(id);
      })().finally(() => {
        whatsappReloads.delete(id);
        if (tabId === id) connectionStatus("");
      });
      whatsappReloads.set(id, recovery);
    }
    await recovery;
    if (!retry) throw new Error(reselectWhatsAppContact);
    return send().catch((error) => {
      if (missingWhatsAppReceiver(error)) throw new Error(unavailableWhatsApp);
      throw error;
    });
  }

  function renderPanels() {
    for (const panel of ["scraper", "whatsapp", "settings"]) {
      $(panel + "-tab").setAttribute("aria-pressed", String(activePanel === panel));
    }
    $("whatsapp-tab").disabled = tabId === undefined;
    $("scraper").hidden = !accessible || activePanel !== "scraper";
    $("whatsapp").hidden = !accessible || activePanel !== "whatsapp";
    $("settings-panel").hidden = activePanel !== "settings";
    watchTemplates();
  }

  function templateStatus(text) {
    const status = $("whatsapp-template-status");
    status.textContent = text;
    status.hidden = !text;
  }

  function renderTemplateControl() {
    templateSelect.disabled = !accessible || loadingChat || changingTemplate;
    if (templateSelect.value !== templateChoice) templateSelect.value = templateChoice;
  }

  function canWatchTemplates() {
    return accessible && activePanel === "whatsapp" && tabId !== undefined && !document.hidden;
  }

  function watchTemplates() {
    if (!canWatchTemplates()) {
      clearInterval(templateRefreshTimer);
      templateRefreshTimer = undefined;
    } else if (templateRefreshTimer === undefined) {
      templateRefreshTimer = setInterval(() => loadTemplates(true), templateRefreshInterval);
      loadTemplates();
    }
  }

  function loadTemplates(silent = false) {
    if (!canWatchTemplates() || templateLoad) return;
    const load = refreshTemplates(silent).finally(() => {
      if (templateLoad === load) templateLoad = undefined;
    });
    templateLoad = load;
  }

  async function refreshTemplates(silent) {
    const version = ++templateVersion;
    const server = origin();
    try {
      const { templates, defaultTemplateId: savedDefault } = await (await api("/api/whatsapp-templates")).json();
      if (version !== templateVersion || !canWatchTemplates() || origin() !== server) return;
      const ids = new Set(templates.map((template) => String(template.id)));
      const options = templateSelect.options;
      if (options.length !== templates.length + 1 || templates.some((template, i) =>
        options[i + 1].value !== String(template.id) || options[i + 1].textContent !== template.name)) {
        templateSelect.replaceChildren(new Option("Pilih template…", ""), ...templates.map((template) =>
          new Option(template.name, String(template.id))));
      }
      if (!templatesReady && !changingTemplate) templateStatus("");
      templatesReady = true;
      defaultTemplateId = ids.has(String(savedDefault)) ? String(savedDefault) : "";
      if (templateChoice && !ids.has(templateChoice)) templateChoice = "";
      if (templateOverride && !ids.has(templateOverride)) templateOverride = null;
      renderTemplateControl();
      applyDefaultTemplate();
    } catch (error) {
      if (!silent && version === templateVersion) templateStatus("Daftar template belum bisa dimuat. " + error.message);
    }
  }

  async function readDrafts(lead, templateId) {
    if (!templateId) return [];
    const { templates } = await (await api("/api/whatsapp-templates")).json();
    const template = templates.find((item) => String(item.id) === templateId);
    if (!template) throw new Error("Template pilihan sudah tidak tersedia.");
    return template.intros.map((intro) => intro.replaceAll("<COMPANY>", () => lead.name.trim()));
  }

  function applyDefaultTemplate() {
    if (!canWatchTemplates() || !templatesReady || loadingChat || changingTemplate) return;
    if (chat?.ready && chat.followsDefault === false &&
        Array.from(templateSelect.options).some((option) => option.value === chat.templateId)) return;
    changeTemplate(templateOverride ?? defaultTemplateId, templateOverride === null);
  }

  async function changeTemplate(templateId, followsDefault, manual = false) {
    if (!accessible || loadingChat || changingTemplate) return;
    const previousOverride = templateOverride;
    if (manual) templateOverride = templateId;
    if (!chat?.ready) {
      if (templateChoice === templateId) return;
      templateChoice = templateId;
      renderTemplateControl();
      templateStatus("");
      return;
    }
    if (chat.templateId === templateId && chat.followsDefault === followsDefault) {
      templateChoice = templateId;
      renderTemplateControl();
      return;
    }
    const lead = chat.lead;
    const id = tabId;
    const stillSelected = () => tabId === id && chat?.ready && leadKey(chat.lead) === leadKey(lead);
    changingTemplate = true;
    templateChoice = templateId;
    renderChat(chat);
    try {
      const drafts = await readDrafts(lead, templateId);
      if (!stillSelected()) return;
      const result = await sendWhatsApp(id, {
        type: "set-whatsapp-template", id: lead.id, origin: lead.origin, drafts, templateId, followsDefault,
      });
      if (!stillSelected()) return;
      if (!result?.updated) throw new Error(result?.error || "Pilih ulang kontak di WA Companion.");
      chat.templateId = templateId;
      chat.followsDefault = followsDefault;
      templateStatus("");
      $("whatsapp-feedback").textContent = templateInstructions(templateId);
    } catch (error) {
      if (stillSelected()) {
        if (manual) templateOverride = previousOverride;
        templateChoice = chat.templateId || "";
        templateStatus(error.message);
      }
    } finally {
      changingTemplate = false;
      renderChat(chat);
    }
  }

  function templateInstructions(templateId) {
    return templateId ? "Pilih pesan, lalu tekan Enter di WhatsApp." : "Pilih Template chat untuk menyiapkan pesan.";
  }

  function leadTypeResult(text, failed = false) {
    const result = $("whatsapp-lead-type-result");
    result.textContent = text;
    result.hidden = !text;
    result.classList.toggle("error", failed);
  }

  function canSetLeadType(leadType) {
    return leadTypesAvailable && tabId !== undefined && !loadingChat && !savingLeadType &&
      chat?.lead && !pendingFields.has(fieldKey(chat.lead, "leadType")) &&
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

  function renderGetcontactField(lead, input, status) {
    const edit = lead && getcontactEdits.get(leadKey(lead));
    const value = edit?.value ?? lead?.getcontactName ?? "";
    if (value !== input.value) input.value = value;
    input.classList.toggle("saved", edit
      ? !edit.saving && !edit.error && edit.value === edit.saved && (edit.confirmed || Boolean(edit.saved))
      : Boolean(value));
    input.classList.toggle("failed", Boolean(edit?.error));
    status.textContent = edit?.error || (edit?.saving ? "Menyimpan nama Getcontact…" : "");
    status.hidden = !status.textContent;
  }

  function renderGetcontact() {
    const lead = getcontactLead();
    $("whatsapp-getcontact").hidden = !lead;
    getcontactInput.disabled = !lead || loadingChat;
    renderGetcontactField(lead, getcontactInput, $("whatsapp-getcontact-result"));
  }

  function refreshGetcontact(lead) {
    renderGetcontact();
    const card = contactCards.get(leadKey(lead));
    if (card) renderGetcontactField(card.lead, card.name, card.nameStatus);
  }

  async function saveGetcontact(edit) {
    clearTimeout(edit.timer);
    const key = leadKey(edit.lead);
    if (!accessible || edit.lead.origin !== origin() || edit.saving || getcontactEdits.get(key) !== edit) return;

    const raw = edit.value;
    const name = raw.trim();
    if (name === edit.saved) {
      edit.value = name;
      refreshGetcontact(edit.lead);
      return;
    }
    edit.saving = true;
    edit.error = "";
    refreshGetcontact(edit.lead);
    try {
      const saved = await patchLead(edit.lead, { getcontactName: name });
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
      refreshGetcontact(edit.lead);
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
    for (const button of introButtons) {
      button.disabled = !chat?.ready || !chat.templateId || !templateChoice || loadingChat || changingTemplate;
    }
    renderTemplateControl();
    const listed = listedLead(chat?.lead);
    const contacted = chat?.contactedAt === undefined ? listed?.contactedAt : chat.contactedAt;
    const contact = $("whatsapp-contact");
    contact.classList.toggle("error", chat?.status === "error");
    contact.textContent = chat?.status === "saving" ? "Menyimpan status kontak…" :
      chat?.status === "error" ? chat.error : "";
    contact.hidden = !contact.textContent;
    $("whatsapp-retry-intro").hidden = !chat?.ready || !chat.retryIntro;
    $("whatsapp-contact-toggle").hidden = !chat?.ready;
    const checkbox = $("whatsapp-contact-checkbox");
    checkbox.checked = Boolean(contacted);
    checkbox.disabled = !chat?.ready || loadingChat || chat?.status === "saving" ||
      pendingFields.has(fieldKey(chat.lead, "contacted"));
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
      connectionStatus("");
      $("whatsapp-feedback").textContent = "";
      renderChat(null);
    }
    if (entering && activePanel === "scraper") activePanel = "whatsapp";
    if (tabId === undefined && activePanel === "whatsapp") activePanel = "scraper";
    renderPanels();
    if (changed) {
      loadContacts();
      loadTemplates();
    }
    if (accessible && tabId !== undefined && tab.status !== "loading") {
      try {
        const result = await sendWhatsApp(tabId, { type: "get-whatsapp-state" }, true);
        if (version === tabVersion) {
          connectionStatus("");
          if (result?.ready && (changed || !chat)) templateChoice = result.templateId || "";
          renderChat(result);
          if (result?.ready) applyDefaultTemplate();
        }
      } catch {
        if (version === tabVersion) {
          connectionStatus(unavailableWhatsApp);
          renderChat(null);
        }
      }
    }
  }

  function setAccess(allowed, supportsLeadTypes, supportsLeadTypeFilter) {
    if (leadTypesAvailable !== supportsLeadTypes) {
      leadTypesAvailable = supportsLeadTypes;
      renderLeadTypes();
      renderContacts();
    }
    const showLeadTypeFilter = allowed && supportsLeadTypeFilter;
    const filterChanged = leadTypeFilterAvailable !== showLeadTypeFilter;
    if (filterChanged) {
      leadTypeFilterAvailable = showLeadTypeFilter;
      $("whatsapp-type-filter-group").hidden = !showLeadTypeFilter;
      if (!showLeadTypeFilter) $("whatsapp-type-filter").value = "";
      page = 1;
    }
    if (accessible === allowed) {
      if (accessible && filterChanged) loadContacts();
      return;
    }
    accessible = allowed;
    if (!allowed) {
      listVersion += 1;
      templateVersion += 1;
      templateLoad = undefined;
      templateChoice = "";
      defaultTemplateId = "";
      templateOverride = null;
      templatesReady = false;
      while (templateSelect.options.length > 1) templateSelect.remove(1);
      templateStatus("");
      contacts = [];
      for (const edit of getcontactEdits.values()) clearTimeout(edit.timer);
      getcontactEdits.clear();
      pendingFields.clear();
      page = 1;
      renderChat(null);
      $("whatsapp-list-status").textContent = "";
      $("whatsapp-pages").hidden = true;
    }
    renderPanels();
    if (allowed) {
      updateTab().catch(console.error);
      loadContacts();
      loadTemplates();
    }
  }

  async function choose(lead) {
    if (loadingChat || changingTemplate || tabId === undefined || !accessible) return;
    const id = tabId;
    loadingChat = true;
    $("whatsapp-feedback").textContent = "Membuka chat " + lead.name + "…";
    renderChat(chat);
    let response;
    try {
      await templateLoad;
      if (tabId !== id || !accessible || lead.origin !== origin()) return;
      const followsDefault = templateOverride === null;
      const templateId = templateOverride ?? defaultTemplateId;
      const drafts = await readDrafts(lead, templateId);
      if (tabId !== id || !accessible || lead.origin !== origin()) return;
      response = await sendWhatsApp(id, { type: "choose-whatsapp-lead", lead, drafts, templateId, followsDefault }, true);
    } catch (error) {
      response = { error: error.status === 404
        ? "Template lead belum tersedia di server."
        : error.message };
    } finally {
      if (tabId === id) loadingChat = false;
    }
    if (tabId !== id || !accessible) return;
    if (response?.state?.ready) templateChoice = response.state.templateId || "";
    $("whatsapp-feedback").textContent = response?.state?.ready
      ? templateInstructions(response.state.templateId)
      : response?.error || "Muat ulang WhatsApp Web dan coba lagi.";
    renderChat(response?.state || chat);
    if (response?.state?.ready) applyDefaultTemplate();
  }

  async function saveListFields(card, change) {
    const { lead } = card;
    const keys = Object.keys(change).map(field => fieldKey(lead, field));
    if (!accessible || lead.origin !== origin() || keys.some(key => pendingFields.has(key))) return;
    for (const key of keys) pendingFields.add(key);
    card.result.textContent = "";
    card.result.hidden = true;
    renderChat(chat);
    try {
      let saved;
      let partialError = "";
      try {
        saved = await patchLead(lead, change);
      } catch (error) {
        const singleFieldOnly = error.status === 400 && error.message === "Pilih satu dari contacted, getcontactName, atau leadType.";
        if (!singleFieldOnly || change.leadType !== "INVALID" || change.contacted !== true) throw error;
        if (!accessible || lead.origin !== origin()) return;
        saved = await patchLead(lead, { leadType: "INVALID" });
        if (!accessible || lead.origin !== origin()) return;
        if (!saved.contactedAt) {
          try {
            saved = await patchLead(lead, { contacted: true });
          } catch (contactError) {
            partialError = "Tipe INVALID tersimpan. Status kontak belum terkonfirmasi. Klik silang lagi untuk mencoba kembali. " + contactError.message;
          }
        }
      }
      if (!accessible || lead.origin !== origin()) return;
      const updates = {};
      if ("leadType" in change) updates.leadType = saved.leadType;
      if ("contacted" in change) updates.contactedAt = saved.contactedAt;
      const current = listedLead(lead);
      if (current) Object.assign(current, updates);
      if (chat?.lead && leadKey(chat.lead) === leadKey(lead)) {
        Object.assign(chat.lead, updates);
        if ("contactedAt" in updates) {
          chat.contactedAt = saved.contactedAt;
          chat.status = "";
        }
      }
      if (tabId !== undefined) {
        chrome.tabs.sendMessage(tabId, {
          type: "update-whatsapp-lead-details", id: lead.id, origin: lead.origin,
          ...updates,
        }).catch(() => {});
      }
      if (partialError) {
        card.result.textContent = partialError;
        card.result.hidden = false;
      }
      loadContacts();
    } catch (error) {
      card.result.textContent = error.message;
      card.result.hidden = false;
    } finally {
      for (const key of keys) pendingFields.delete(key);
      renderChat(chat);
    }
  }

  function makeContactCard() {
    const item = document.createElement("li");
    item.className = "contact-card";
    const open = document.createElement("button");
    open.type = "button";
    open.className = "secondary contact-item";
    const company = document.createElement("strong");
    const phone = document.createElement("span");
    open.append(company, phone);

    const controls = document.createElement("div");
    controls.className = "contact-card-controls";
    const contactedLabel = document.createElement("label");
    contactedLabel.className = "check";
    const contacted = document.createElement("input");
    contacted.type = "checkbox";
    contactedLabel.append(contacted, "Sudah dihubungi");
    const type = document.createElement("select");
    for (const button of leadTypeButtons) {
      const option = document.createElement("option");
      option.value = option.textContent = button.textContent;
      type.append(option);
    }
    const invalid = document.createElement("button");
    invalid.type = "button";
    invalid.className = "danger contact-invalid";
    invalid.textContent = "×";
    invalid.title = "Tandai INVALID dan sudah dihubungi";
    controls.append(contactedLabel, type, invalid);

    const name = document.createElement("input");
    name.type = "text";
    name.className = "contact-getcontact";
    name.placeholder = "Nama Getcontact";
    name.maxLength = 200;
    const nameStatus = document.createElement("p");
    nameStatus.className = "muted";
    nameStatus.setAttribute("role", "status");
    const result = document.createElement("p");
    result.className = "error";
    result.setAttribute("role", "status");
    result.hidden = true;
    item.append(open, controls, name, nameStatus, result);

    const card = { item, open, company, phone, contacted, type, invalid, name, nameStatus, result, lead: null };
    open.addEventListener("click", () => choose(card.lead));
    contacted.addEventListener("change", () => saveListFields(card, { contacted: contacted.checked }));
    type.addEventListener("change", () => saveListFields(card, { leadType: type.value }));
    invalid.addEventListener("click", () => saveListFields(card, { leadType: "INVALID", contacted: true }));
    bindGetcontactInput(name, () => card.lead);
    return card;
  }

  function renderContacts() {
    const list = $("whatsapp-leads");
    const keys = new Set(contacts.map(leadKey));
    for (const [key, card] of contactCards) {
      if (!keys.has(key)) {
        card.item.remove();
        contactCards.delete(key);
      }
    }
    for (const [index, lead] of contacts.entries()) {
      const key = leadKey(lead);
      const card = contactCards.get(key) || makeContactCard();
      contactCards.set(key, card);
      card.lead = lead;
      const selected = chat?.lead && leadKey(chat.lead) === key;
      card.open.disabled = loadingChat || changingTemplate;
      card.open.setAttribute("aria-pressed", String(Boolean(selected && (chat.ready || chat.flagOnly))));
      card.company.textContent = lead.name;
      card.phone.textContent = contactPhoneLabel(lead);
      card.contacted.checked = Boolean(lead.contactedAt);
      card.contacted.disabled = pendingFields.has(fieldKey(lead, "contacted")) || Boolean(selected && chat.status === "saving");
      card.contacted.setAttribute("aria-label", "Sudah dihubungi — " + lead.name);
      card.type.value = lead.leadType || "PENDING";
      card.type.disabled = !leadTypesAvailable || pendingFields.has(fieldKey(lead, "leadType")) || Boolean(selected && savingLeadType);
      card.type.setAttribute("aria-label", "Tipe lead — " + lead.name);
      card.invalid.disabled = card.type.disabled || card.contacted.disabled || (lead.leadType === "INVALID" && Boolean(lead.contactedAt));
      card.invalid.setAttribute("aria-label", card.invalid.title + " - " + lead.name);
      card.name.setAttribute("aria-label", "Nama Getcontact — " + lead.name);
      renderGetcontactField(lead, card.name, card.nameStatus);
      if (list.children[index] !== card.item) list.insertBefore(card.item, list.children[index] || null);
    }
  }

  async function loadContacts() {
    const version = ++listVersion;
    if (!accessible || activePanel !== "whatsapp" || tabId === undefined) return;
    const status = $("whatsapp-list-status");
    status.textContent = "Memuat kontak…";
    try {
      const params = new URLSearchParams({
        country: $("whatsapp-country-filter").value,
        phone: $("whatsapp-phone-filter").value,
        status: $("whatsapp-filter").value,
        page,
        q: $("whatsapp-search").value.trim(),
      });
      const leadType = $("whatsapp-type-filter").value;
      if (leadTypeFilterAvailable && leadType) params.set("leadType", leadType);
      const server = origin();
      const list = async () => (await api("/api/leads/contacts?" + params)).json();
      let result = await list();
      if (version !== listVersion) return;
      const legacy = result.country !== params.get("country");
      if (legacy) {
        const country = params.get("country");
        const phone = params.get("phone");
        if ((country !== "all" && country !== "62") || (phone !== "all" && phone !== "mobile")) {
          throw new Error("Perbarui server untuk memakai filter negara dan jenis nomor.");
        }
        if (phone !== "mobile") {
          params.set("phone", "mobile");
          result = await list();
          if (version !== listVersion) return;
        }
      }
      const pages = Math.max(1, Math.ceil(result.total / result.pageSize));
      if (page > pages) {
        page = pages;
        return loadContacts();
      }
      contacts = result.items.map((lead) => ({
        ...lead,
        phone: legacy ? lead.phone.replace(/\D/g, "").replace(/^(0|620?)/, "62") : lead.phone,
        origin: server,
      })).filter((lead) => /^[1-9]\d{6,14}$/.test(lead.phone));
      renderChat(chat);
      status.textContent = result.total
        ? "Halaman " + page + " dari " + pages + " · " + result.total.toLocaleString("id-ID") + " kontak"
        : "Tidak ada kontak yang cocok.";
      if (legacy) status.textContent += " · Server lama: hanya HP Indonesia.";
      $("whatsapp-pages").hidden = pages < 2;
      $("whatsapp-prev").disabled = page <= 1;
      $("whatsapp-next").disabled = page >= pages;
    } catch (error) {
      if (version !== listVersion) return;
      contacts = [];
      renderLeadTypes();
      renderContacts();
      $("whatsapp-pages").hidden = true;
      status.textContent = error.status === 403 ? "Daftar kontak WhatsApp hanya tersedia untuk Admin."
        : error.status === 401 ? "Masuk kembali untuk melihat kontak." : error.message;
    }
  }

  async function saveLeadType(leadType) {
    const lead = chat?.lead;
    const id = tabId;
    if (!canSetLeadType(leadType)) return;
    const isSelected = () => tabId === id && chat?.lead.id === lead.id && chat.lead.origin === lead.origin;
    savingLeadType = true;
    renderLeadTypes();
    renderContacts();
    leadTypeResult("Menyimpan tipe lead…");
    try {
      const saved = await patchLead(lead, { leadType });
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
      renderContacts();
    }
  }

  for (const button of leadTypeButtons) {
    button.addEventListener("click", () => saveLeadType(button.textContent));
  }

  function bindGetcontactInput(input, getLead) {
    input.addEventListener("input", () => {
      const lead = getLead();
      if (!lead || tabId === undefined || input.disabled) return;
      const key = leadKey(lead);
      const edit = getcontactEdits.get(key) || { lead, saved: lead.getcontactName || "" };
      edit.value = input.value;
      edit.tabId = tabId;
      edit.error = "";
      getcontactEdits.set(key, edit);
      clearTimeout(edit.timer);
      edit.timer = setTimeout(() => saveGetcontact(edit), 400);
      refreshGetcontact(lead);
    });
    input.addEventListener("blur", () => {
      const lead = getLead();
      const edit = lead && getcontactEdits.get(leadKey(lead));
      if (edit) saveGetcontact(edit);
    });
    input.addEventListener("keydown", (event) => {
      if (event.key !== "Enter" || event.isComposing) return;
      event.preventDefault();
      input.blur();
    });
  }

  bindGetcontactInput(getcontactInput, getcontactLead);

  for (const [index, button] of introButtons.entries()) {
    button.addEventListener("click", async () => {
      const id = tabId;
      const lead = chat?.lead;
      if (!lead || !chat.ready || !chat.templateId || !templateChoice || loadingChat || changingTemplate || id === undefined) return;
      const result = await sendWhatsApp(id, { type: "insert-whatsapp-intro", index, id: lead.id, origin: lead.origin })
        .catch((error) => ({ error: error.message }));
      if (tabId !== id || chat?.lead.id !== lead.id || chat.lead.origin !== lead.origin) return;
      const draftFeedback = result?.inserted
        ? "Pesan " + (index + 1) + " siap. Tekan Enter di kolom WhatsApp."
        : result?.error || "Pilih kembali kontak di WA Companion.";
      const saved = index === 0 ? "Tipe COLD tersimpan." : index === 2 ? "Status Sudah dihubungi tersimpan." : "";
      const status = result && Object.hasOwn(result, "saveError") ? result.saveError || saved : "";
      $("whatsapp-feedback").textContent = [status, draftFeedback].filter(Boolean).join(" ");
    });
  }
  $("whatsapp-contact-checkbox").addEventListener("change", async (event) => {
    const id = tabId;
    const lead = chat?.lead;
    if (!lead || !chat.ready || loadingChat || chat.status === "saving" || id === undefined) return;
    const checkbox = event.currentTarget;
    checkbox.disabled = true;
    const result = await sendWhatsApp(id, {
      type: "set-whatsapp-contact", id: lead.id, origin: lead.origin, contacted: checkbox.checked,
    })
      .catch((error) => ({ error: error.message }));
    if (tabId !== id || chat?.lead.id !== lead.id || chat.lead.origin !== lead.origin) return;
    if (result?.lead?.id === lead.id && result.lead.origin === lead.origin) renderChat(result);
    else {
      renderChat(chat);
      $("whatsapp-feedback").textContent = result?.error || "Pilih ulang kontak di WA Companion, lalu coba simpan lagi.";
    }
  });
  $("whatsapp-retry-intro").addEventListener("click", async (event) => {
    const id = tabId;
    const lead = chat?.lead;
    if (!lead || !chat.ready || !chat.retryIntro || loadingChat || id === undefined) return;
    const button = event.currentTarget;
    button.disabled = true;
    const result = await sendWhatsApp(id, {
      type: "retry-whatsapp-intro-completion", id: lead.id, origin: lead.origin,
    }).catch((error) => ({ error: error.message }));
    button.disabled = false;
    if (tabId !== id || chat?.lead.id !== lead.id || chat.lead.origin !== lead.origin) return;
    if (result?.lead?.id === lead.id && result.lead.origin === lead.origin) renderChat(result);
    else $("whatsapp-feedback").textContent = result?.error || "Pilih ulang kontak di WA Companion, lalu coba simpan lagi.";
  });
  for (const id of ["whatsapp-filter", "whatsapp-type-filter", "whatsapp-country-filter", "whatsapp-phone-filter"]) {
    $(id).addEventListener("change", () => {
      page = 1;
      loadContacts();
    });
  }
  templateSelect.addEventListener("change", () => changeTemplate(templateSelect.value, false, true));
  document.addEventListener("visibilitychange", watchTemplates);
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
    activePanel = "scraper";
    renderPanels();
  });
  $("whatsapp-tab").addEventListener("click", () => {
    if (tabId === undefined) return;
    activePanel = "whatsapp";
    renderPanels();
    loadContacts();
    loadTemplates();
  });
  $("settings-tab").addEventListener("click", () => {
    activePanel = "settings";
    renderPanels();
  });
  const refresh = () => updateTab().catch(console.error);
  chrome.tabs.onActivated.addListener(refresh);
  chrome.tabs.onRemoved.addListener((id) => attemptedReloads.delete(id));
  chrome.tabs.onUpdated.addListener((id, change, tab) => {
    if (tab.active && (change.url || change.status === "complete")) refresh();
  });
  chrome.runtime.onMessage.addListener((message, sender) => {
    if (!accessible || tabId === undefined || sender.tab?.id !== tabId) return;
    if (message.type === "whatsapp-state-changed") renderChat(message.state);
    if (message.type === "whatsapp-contact-saved" && message.origin === origin()) {
      contacts = contacts.map((lead) => lead.id === message.id && lead.origin === message.origin
        ? { ...lead, ...(message.leadType ? { leadType: message.leadType } : { contactedAt: message.contactedAt }) } : lead);
      renderLeadTypes();
      renderContacts();
      loadContacts();
    }
  });

  refresh();
  return { setAccess };
}
