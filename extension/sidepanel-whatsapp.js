const $ = (id) => document.getElementById(id);
const whatsappOrigin = "https://web.whatsapp.com/";

function phoneForWhatsApp(value) {
  return value.replace(/\D/g, "").replace(/^(0|620?)/, "62");
}

export function setupCompanion({ api, origin }) {
  const introButtons = Array.from($("whatsapp-intros").querySelectorAll("button"));
  let accessible = false;
  let showCompanion = false;
  let tabId;
  let chat;
  let loadingChat = false;
  let tabVersion = 0;
  let listVersion = 0;
  let page = 1;
  let contacts = [];
  let searchTimer;

  function renderPanels() {
    $("scraper-tab").setAttribute("aria-pressed", String(!showCompanion));
    $("whatsapp-tab").setAttribute("aria-pressed", String(showCompanion));
    $("whatsapp-tab").disabled = tabId === undefined;
    $("scraper").hidden = !accessible || showCompanion;
    $("whatsapp").hidden = !accessible || !showCompanion;
  }

  function renderChat(next) {
    chat = next && accessible && next.lead.origin === origin() ? next : null;
    $("whatsapp-chat").hidden = !chat;
    $("whatsapp-company").textContent = chat?.lead.name || "";
    $("whatsapp-phone").textContent = chat ? "+" + chat.lead.phone : "";
    for (const button of introButtons) button.disabled = !chat?.ready || loadingChat;
    const contact = $("whatsapp-contact");
    contact.classList.toggle("saved", Boolean(chat?.contactedAt));
    contact.classList.toggle("error", chat?.status === "error");
    contact.textContent = chat?.contactedAt ? "Sudah dihubungi" :
      chat?.status === "saving" ? "Menyimpan status lead…" :
      chat?.status === "error" ? chat.error : chat ? "Belum dihubungi" : "";
    contact.hidden = !contact.textContent;
    $("whatsapp-retry").hidden = chat?.status !== "error";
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

  function setAccess(allowed) {
    if (accessible === allowed) return;
    accessible = allowed;
    if (!allowed) {
      listVersion += 1;
      contacts = [];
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
      const active = chat?.ready && chat.lead.id === lead.id;
      button.setAttribute("aria-pressed", String(Boolean(active)));
      const company = document.createElement("strong");
      company.textContent = lead.name;
      const phone = document.createElement("span");
      phone.textContent = "+" + lead.phone;
      const status = document.createElement("span");
      status.className = "badge " + (lead.contactedAt ? "online" : "");
      status.textContent = lead.contactedAt ? "Sudah dihubungi" : "Belum dihubungi";
      button.append(company, phone, status);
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
      renderContacts();
      status.textContent = result.total
        ? "Halaman " + page + " dari " + pages + " · " + result.total.toLocaleString("id-ID") + " kontak"
        : "Tidak ada kontak yang cocok.";
      $("whatsapp-pages").hidden = pages < 2;
      $("whatsapp-prev").disabled = page <= 1;
      $("whatsapp-next").disabled = page >= pages;
    } catch (error) {
      if (version !== listVersion) return;
      contacts = [];
      renderContacts();
      $("whatsapp-pages").hidden = true;
      status.textContent = error.status === 401 ? "Masuk kembali untuk melihat kontak." : error.message;
    }
  }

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
  $("whatsapp-retry").addEventListener("click", () => {
    if (tabId !== undefined && chat?.status === "error") {
      chrome.tabs.sendMessage(tabId, { type: "retry-whatsapp-contact" }).catch(console.error);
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
    if (message.type === "whatsapp-contact-saved" && message.contactedAt && message.origin === origin()) loadContacts();
  });

  refresh();
  return { setAccess };
}
