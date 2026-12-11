const chatSearch = '[contenteditable="true"], input[type="text"], input[type="search"]';
const chatComposer = '#main footer [contenteditable="true"][role="textbox"]';
const chatHeader = "#main header";
const chatTitle = (header) => {
  const title = header?.querySelector("span[title], [data-testid='conversation-info-header-chat-title']");
  return title?.getAttribute("title") || title?.textContent.trim() || "";
};
const visible = (element) => element.getClientRects().length > 0;

function phoneAppears(value, phone) {
  return (value.match(/\+?\d[\d\s().-]{6,}\d/g) || []).some((part) => {
    const digits = part.replace(/\D/g, "");
    if (digits === phone || digits.startsWith("00") && digits.slice(2) === phone) return true;
    if (part.startsWith("+")) return false;
    return digits.startsWith("0") && "62" + digits.slice(1) === phone ||
      /^[3689]\d{7}$/.test(digits) && "65" + digits === phone;
  });
}

function matchesPhone(element, phone) {
  const values = [element.innerText, element.getAttribute("title"), element.getAttribute("aria-label")];
  for (const part of [element, ...element.querySelectorAll("[title], [data-id], [aria-label]")]) {
    values.push(part.getAttribute("title"), part.getAttribute("aria-label"));
    const id = part.getAttribute("data-id");
    if (id?.split("@")[0] === phone && /@(c\.us|s\.whatsapp\.net)$/.test(id)) return true;
  }
  return values.some((value) => value && phoneAppears(value, phone));
}

async function waitForChatUI(check, cancelled = () => false, timeout = 6500) {
  const deadline = Date.now() + timeout;
  while (!cancelled()) {
    const result = check();
    if (result || Date.now() >= deadline) return result;
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
}

function placeWhatsAppText(element, text) {
  window.focus();
  element.focus();
  if (element instanceof HTMLInputElement) {
    element.select();
  } else {
    const range = document.createRange();
    range.selectNodeContents(element);
    const selection = window.getSelection();
    selection.removeAllRanges();
    selection.addRange(range);
  }
  document.execCommand("insertText", false, text);
}

async function openWhatsAppChat(phone, cancelled) {
  const before = document.querySelector(chatHeader);
  const beforeComposer = document.querySelector(chatComposer);
  if (before && beforeComposer && matchesPhone(before, phone)) return;
  const previousTitle = chatTitle(before);
  const search = await openContactSearch(cancelled);
  placeWhatsAppText(search, "+" + phone);

  const result = await waitForChatUI(() => {
    const drawer = search.closest('[role="dialog"], [data-testid="drawer-left"], #side') || document;
    const rows = Array.from(drawer.querySelectorAll('[role="listitem"], [role="row"], [role="option"], button, [role="button"]'));
    return rows.reverse().find((row) => !row.closest("#main") && !row.contains(search) && visible(row) && matchesPhone(row, phone));
  }, cancelled);
  if (!result) throw new Error("Nomor ini belum muncul sebagai hasil yang cocok di WhatsApp.");

  result.click();
  const ready = await waitForChatUI(() => {
    const header = document.querySelector(chatHeader);
    const composer = document.querySelector(chatComposer);
    const title = chatTitle(header);
    return header && composer && (matchesPhone(header, phone) ||
      (!visible(search) && title && (header !== before || composer !== beforeComposer || title !== previousTitle)));
  }, cancelled, 4500);
  if (!ready) throw new Error("WhatsApp belum membuka chat untuk nomor ini.");
}

async function openContactSearch(cancelled) {
  const existing = Array.from(document.querySelectorAll(chatSearch)).find((element) => {
    const label = element.getAttribute("aria-label") || element.getAttribute("placeholder") || "";
    return !element.closest("#main") && visible(element) && /search name or number|cari nama atau nomor/i.test(label);
  });
  if (existing) return existing;

  const newChat = await waitForChatUI(() =>
    Array.from(document.querySelectorAll('[aria-label="New chat" i], [aria-label="Chat baru" i], [title="New chat" i], [title="Chat baru" i], [data-icon="new-chat-outline"], [data-icon="new-chat"], [data-icon="wds-ic-chat-compose"], [data-icon="wds-ic-chat-compose-filled"]')).find(visible),
    cancelled, 3000);
  if (!newChat) throw new Error("Tombol Chat baru belum tersedia. Pastikan WhatsApp Web sudah login dan tampilkan daftar chat.");

  const previousInputs = new Set(Array.from(document.querySelectorAll(chatSearch)).filter(visible));
  (newChat.closest("button, [role='button']") || newChat).click();
  const search = await waitForChatUI(() =>
    Array.from(document.querySelectorAll(chatSearch))
      .find((element) => !element.closest("#main") && visible(element) && !previousInputs.has(element)),
    cancelled, 3500);
  if (!search) throw new Error("Kolom pencarian kontak WhatsApp belum tersedia.");
  return search;
}
