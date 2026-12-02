(() => {
  const outgoing = "#main .message-out";
  const read = (element) => element.innerText.replace(/\u00a0/g, " ").trim();
  let selected;
  let opening = false;
  let interaction = 0;
  let pending;

  function currentChat() {
    return selected && !selected.left && selected.header === document.querySelector(chatHeader) &&
      selected.composer === document.querySelector(chatComposer) &&
      selected.title === chatTitle(selected.header);
  }

  function state() {
    if (!selected) return null;
    const { lead, status, error, contactedAt } = selected;
    return { lead, status, error, contactedAt, ready: Boolean(currentChat()) };
  }

  function announce() {
    chrome.runtime.sendMessage({ type: "whatsapp-state-changed", state: state() }).catch(() => {});
  }

  function bindChat(lead, drafts, placedText = "") {
    const composer = document.querySelector(chatComposer);
    const header = document.querySelector(chatHeader);
    selected = { lead, drafts, composer, header, title: chatTitle(header), placedText, contactedAt: lead.contactedAt };
    pending = null;
    announce();
  }

  async function chooseLead(lead, drafts) {
    if (opening) return { error: "Tunggu WhatsApp membuka chat sebelumnya." };
    if (!Number.isSafeInteger(lead?.id) || !/^628\d{7,12}$/.test(lead.phone) ||
        typeof lead.name !== "string" || typeof lead.origin !== "string") {
      return { error: "Nomor WhatsApp lead tidak valid." };
    }
    if (!Array.isArray(drafts) || drafts.length !== 3 || !drafts.every((draft) => typeof draft === "string" && draft.trim())) {
      return { error: "Template WhatsApp belum tersedia untuk lead ini." };
    }
    if (currentChat() && selected.lead.id === lead.id && selected.lead.origin === lead.origin) {
      selected.drafts = drafts;
      return { state: state() };
    }
    opening = true;
    const operation = ++interaction;
    const cancelled = () => operation !== interaction;
    try {
      await openWhatsAppChat(lead.phone, cancelled);
      if (cancelled()) return { error: "Pemilihan chat dibatalkan." };
      bindChat(lead, drafts);
      return { state: state() };
    } catch (err) {
      return { error: cancelled() ? "Pemilihan chat dibatalkan." : err.message };
    } finally {
      opening = false;
    }
  }

  function insertIntro(index, id) {
    if (!currentChat() || selected.lead.id !== id) return { error: "Pilih kembali kontak di WA Companion." };
    const { composer, drafts } = selected;
    const draft = drafts[index];
    if (typeof draft !== "string") return null;
    const current = read(composer);
    if (current && current !== selected.placedText) {
      return { error: "Kolom WhatsApp berisi draf lain. Kosongkan kolom sebelum memilih intro." };
    }
    if (current !== draft) placeWhatsAppText(composer, draft);
    else composer.focus();
    if (read(composer) !== draft) return { error: "Draf belum bisa diisi. Klik kolom WhatsApp lalu coba lagi." };
    selected.placedText = draft;
    return { inserted: true };
  }

  async function saveContact(chat) {
    chat.status = "saving";
    announce();
    const result = await chrome.runtime.sendMessage({
      type: "mark-whatsapp-contacted", id: chat.lead.id, origin: chat.lead.origin,
    }).catch((err) => ({ error: err.message }));
    chat.contactedAt = result?.contactedAt;
    chat.status = chat.contactedAt ? "contacted" : "error";
    chat.error = result?.error || "Status belum bisa disimpan.";
    announce();
    chrome.runtime.sendMessage({
      type: "whatsapp-contact-saved", id: chat.lead.id, origin: chat.lead.origin, contactedAt: chat.contactedAt,
    }).catch(() => {});
  }

  const outgoingKey = (bubble) => bubble.closest("[data-id]")?.getAttribute("data-id") || bubble;

  function leaveChat() {
    if (!selected || selected.left) return;
    selected.left = true;
    pending = null;
    announce();
  }

  function trackSend() {
    if (!currentChat() || selected.contactedAt || selected.status) return;
    const text = read(selected.composer);
    if (!text) return;
    const before = new Set(Array.from(document.querySelectorAll(outgoing), outgoingKey));
    pending = { text, before, until: Date.now() + 5000 };
  }

  new MutationObserver(() => {
    if (!selected) return;
    if (!currentChat()) {
      leaveChat();
      return;
    }
    if (selected.left || !pending) return;
    if (Date.now() > pending.until) {
      pending = null;
      return;
    }
    if (read(selected.composer)) return;
    for (const bubble of document.querySelectorAll(outgoing)) {
      if (pending.before.has(outgoingKey(bubble))) continue;
      const texts = bubble.querySelectorAll(".selectable-text");
      if (!Array.from(texts).some((element) => read(element) === pending.text)) continue;
      pending = null;
      saveContact(selected);
      break;
    }
  }).observe(document, { childList: true, subtree: true, characterData: true, attributes: true, attributeFilter: ["title"] });

  window.addEventListener("keydown", (event) => {
    if (!event.isTrusted || event.key !== "Enter" || event.isComposing || event.shiftKey ||
        event.ctrlKey || event.metaKey || event.altKey || !selected?.composer.contains(event.target)) return;
    trackSend();
  }, true);

  document.addEventListener("pointerdown", (event) => {
    if (!event.isTrusted) return;
    interaction += 1;
    if (event.target.closest("#side, #pane-side")) leaveChat();
  }, true);

  document.addEventListener("click", (event) => {
    if (!event.isTrusted) return;
    const button = event.target.closest("#main footer button, #main footer [role='button']");
    if (button?.querySelector('[data-icon="send"], [data-icon="wds-ic-send-filled"]') ||
        button?.matches('[aria-label="Send"], [aria-label="Kirim"]')) trackSend();
  }, true);

  chrome.runtime.onMessage.addListener((message, sender, reply) => {
    if (message.type === "get-whatsapp-state") reply(state());
    if (message.type === "insert-whatsapp-intro") reply(insertIntro(message.index, message.id));
    if (message.type === "choose-whatsapp-lead") {
      chooseLead(message.lead, message.drafts).then(reply);
      return true;
    }
    if (message.type === "retry-whatsapp-contact" && selected?.status === "error") saveContact(selected);
  });

  if (location.pathname === "/send") {
    const launchInteraction = interaction;
    chrome.runtime.sendMessage({ type: "claim-whatsapp-launch" }).then(async (launch) => {
      if (!launch?.id || !launch.drafts) return;
      const { drafts, ...lead } = launch;
      const cancelled = () => interaction !== launchInteraction || Boolean(selected);
      const ready = await waitForChatUI(() => {
        const composer = document.querySelector(chatComposer);
        return composer && document.querySelector(chatHeader) && read(composer) === drafts[0];
      }, cancelled, 600000);
      if (ready && !cancelled()) bindChat(lead, drafts, drafts[0]);
    }).catch(console.error);
  }
})();
