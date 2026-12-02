import { defaultServer, json, request } from "./session-api.js";
import { serverOrigin } from "./server-url.js";

chrome.sidePanel.setPanelBehavior({ openPanelOnActionClick: true }).catch(console.error);

const whatsapp = "https://web.whatsapp.com";
const launchKey = (tabId) => "whatsapp-launch:" + tabId;
const validDrafts = (drafts) => Array.isArray(drafts) && drafts.length === 3 &&
  drafts.every((draft) => typeof draft === "string" && draft.trim());

function dashboard(url) {
  return url.origin === defaultServer ||
    (url.protocol === "http:" && ["localhost", "127.0.0.1"].includes(url.hostname));
}

async function launchChat(lead, sender, origin) {
  let { drafts } = await chrome.tabs.sendMessage(sender.tab.id, {
    type: "get-dashboard-whatsapp-drafts", id: lead.id,
  }, { frameId: 0 }).catch(() => null) || {};
  if (!validDrafts(drafts)) {
    const response = await request(origin, `/api/leads/${lead.id}/whatsapp-drafts`)
      .then((res) => res.json()).catch(() => null);
    drafts = response?.drafts;
  }
  if (!validDrafts(drafts)) {
    await chrome.tabs.create({ windowId: sender.tab.windowId, url: "https://wa.me/" + lead.phone });
    return { opened: true };
  }

  const tab = await chrome.tabs.create({ windowId: sender.tab.windowId, url: "about:blank" });
  const key = launchKey(tab.id);
  try {
    const url = new URL("/send", whatsapp);
    url.search = new URLSearchParams({ phone: lead.phone, text: drafts[0] });
    await chrome.storage.session.set({ [key]: { ...lead, origin, drafts } });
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
  if (!lead?.drafts || lead.phone !== url.searchParams.get("phone") || url.searchParams.get("text") !== lead.drafts[0]) return null;
  await chrome.storage.session.remove(key);
  return lead;
}

async function setContacted(id, origin, contacted) {
  const { settings } = await chrome.storage.local.get("settings");
  if (origin !== serverOrigin(settings?.["server-url"] || defaultServer)) {
    return { error: "Ganti alamat server ke server lead ini, lalu coba simpan lagi." };
  }
  try {
    const res = await request(origin, "/api/leads/" + id, json("PATCH", { contacted }));
    const lead = await res.json();
    return { contactedAt: lead.contactedAt };
  } catch (err) {
    return { error: err.status === 401 ? "Masuk kembali di ekstensi, lalu coba simpan lagi." : err.message };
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
  } else if (url.origin === whatsapp && message?.type === "claim-whatsapp-launch" && url.pathname === "/send") {
    work = claimLaunch(sender.tab.id, url);
  } else if (url.origin === whatsapp && message?.type === "set-whatsapp-contacted" &&
             Number.isSafeInteger(message.id) && message.id > 0 && typeof message.origin === "string" &&
             typeof message.contacted === "boolean") {
    work = setContacted(message.id, message.origin, message.contacted);
  } else {
    return;
  }

  work.then(reply, (err) => reply({ error: err.message }));
  return true;
});

chrome.tabs.onRemoved.addListener((tabId) => {
  chrome.storage.session.remove(launchKey(tabId)).catch(console.error);
});
