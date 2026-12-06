import { defaultServer, json, request } from "./session-api.js";
import { serverOrigin } from "./server-url.js";

chrome.sidePanel.setPanelBehavior({ openPanelOnActionClick: true }).catch(console.error);

const whatsapp = "https://web.whatsapp.com";
const launchKey = (tabId) => "whatsapp-launch:" + tabId;

function dashboard(url) {
  return url.origin === defaultServer ||
    (url.protocol === "http:" && ["localhost", "127.0.0.1"].includes(url.hostname));
}

async function launchChat(lead, sender, origin) {
  const tab = await chrome.tabs.create({ windowId: sender.tab.windowId, url: "about:blank" });
  const key = launchKey(tab.id);
  try {
    const url = new URL("/send", whatsapp);
    url.searchParams.set("phone", lead.phone);
    await chrome.storage.session.set({ [key]: { ...lead, origin } });
    await chrome.tabs.update(tab.id, { url: url.href });
    return { opened: true };
  } catch (error) {
    await Promise.allSettled([chrome.storage.session.remove(key), chrome.tabs.remove(tab.id)]);
    throw error;
  }
}

async function claimLaunch(tabId, url) {
  const key = launchKey(tabId);
  const { [key]: lead } = await chrome.storage.session.get(key);
  if (!lead || lead.phone !== url.searchParams.get("phone")) return null;
  await chrome.storage.session.remove(key);
  return lead;
}

async function setContacted(id, origin, contacted, completeIntro) {
  const { settings } = await chrome.storage.local.get("settings");
  if (origin !== serverOrigin(settings?.["server-url"] || defaultServer)) {
    return { error: "Ganti alamat server ke server lead ini, lalu coba simpan lagi." };
  }
  try {
    const path = "/api/leads/" + id;
    const res = completeIntro
      ? await request(origin, path + "/complete-whatsapp-intro", { method: "POST" })
      : await request(origin, path, json("PATCH", { contacted }));
    const lead = await res.json();
    return { contactedAt: lead.contactedAt, leadType: lead.leadType };
  } catch (err) {
    if (completeIntro && err.status === 404) {
      return { error: "Status Pesan 3 belum tersimpan. Cek lead dan pastikan backend sudah diperbarui." };
    }
    return { error: err.status === 401 ? "Masuk kembali di ekstensi, lalu coba simpan lagi." : err.message };
  }
}

async function whatsappHistory(message) {
  const { settings } = await chrome.storage.local.get("settings");
  const origin = serverOrigin(settings?.["server-url"] || defaultServer);
  const path = "/api/whatsapp-history";
  try {
    if (message.type === "get-whatsapp-history-settings") {
      const response = await request(origin, path + "/settings");
      return { ...(await response.json()), origin, available: true };
    }
    if (message.origin !== origin) return { available: false };
    const response = await request(origin, path + "/messages",
      json("POST", { chat: message.chat, ...(message.phone && { phone: message.phone }), messages: message.messages }));
    return response.json();
  } catch (error) {
    if (error.status === 401) return { available: false, error: "Masuk kembali di ekstensi. Sesi situs dan sesi ekstensi terpisah." };
    if (error.status === 403) return { available: false, error: "Peran akun tidak memiliki akses sinkronisasi WhatsApp." };
    if (error.status === 404) return { available: false, error: "Server belum menyediakan API riwayat WhatsApp." };
    throw error;
  }
}

chrome.runtime.onMessage.addListener((message, sender, reply) => {
  if (sender.frameId !== 0 || !sender.tab || !sender.url) return;
  const url = new URL(sender.url);
  let work;

  if (message?.type === "open-lead-whatsapp" && dashboard(url)) {
    const lead = message.lead;
    if (!Number.isSafeInteger(lead?.id) || lead.id < 1 || !/^628\d{7,12}$/.test(lead.phone) ||
        typeof lead.name !== "string" || !lead.name.trim()) return;
    chrome.sidePanel.open?.({ windowId: sender.tab.windowId }).catch(() => {});
    work = launchChat(lead, sender, url.origin);
  } else if (url.origin === whatsapp && ["get-whatsapp-history-settings", "save-whatsapp-history"].includes(message?.type)) {
    work = whatsappHistory(message);
  } else if (url.origin === whatsapp && message?.type === "claim-whatsapp-launch" && url.pathname === "/send") {
    work = claimLaunch(sender.tab.id, url);
  } else if (url.origin === whatsapp && message?.type === "set-whatsapp-contacted" &&
             Number.isSafeInteger(message.id) && message.id > 0 && typeof message.origin === "string" &&
             typeof message.contacted === "boolean") {
    const completeIntro = message.completeIntro === true && message.contacted;
    work = setContacted(message.id, message.origin, message.contacted, completeIntro);
  } else {
    return;
  }

  work.then(reply, (err) => reply({ error: err.message, status: err.status }));
  return true;
});

chrome.tabs.onRemoved.addListener((tabId) => {
  chrome.storage.session.remove(launchKey(tabId)).catch(console.error);
});
