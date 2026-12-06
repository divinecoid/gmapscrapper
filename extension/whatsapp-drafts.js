(() => {
  const outgoing = '#main .message-out, #main [data-id^="true_"]';
  const messageText = '.selectable-text, [data-testid="msg-text"], [data-testid="message-text"], .copyable-text[dir]';
  const read = (element) => element.innerText.replace(/\u00a0/g, " ").trim();
  const comparable = (text) => text.replace(/[\u200e\u200f\u2066-\u2069]/g, "").replace(/\s+/g, " ").trim();
  const validDrafts = (templateId, drafts) => typeof templateId === "string" && Array.isArray(drafts) &&
    (templateId ? drafts.length === 3 && drafts.every((draft) => typeof draft === "string" && draft.trim()) : drafts.length === 0);
  let selected;
  let opening = false;
  let interaction = 0;
  let pending;

  function sameChat(header = document.querySelector(chatHeader)) {
    return selected && !selected.left && header && selected.title === chatTitle(header) &&
      (selected.header === header || matchesPhone(header, selected.lead.phone));
  }

  function currentChat() {
    return sameChat() ? document.querySelector(chatComposer) : null;
  }

  function state() {
    if (!selected) return null;
    const { lead, status, error, contactedAt, templateId, followsDefault } = selected;
    const ready = Boolean(currentChat());
    return { lead, status, error, contactedAt, ready, templateId, followsDefault,
      retryIntro: status !== "saving" && selected.introCompletionPending === true,
      flagOnly: selected.flagOnly === true };
  }

  function announce() {
    chrome.runtime.sendMessage({ type: "whatsapp-state-changed", state: state() }).catch(() => {});
  }

  function bindChat(lead, drafts, templateId = "", followsDefault = true) {
    const header = document.querySelector(chatHeader);
    selected = { lead, drafts, templateId, followsDefault, header, title: chatTitle(header),
      placedText: "", contactedAt: lead.contactedAt };
    pending = null;
    announce();
  }

  async function chooseLead(lead, drafts, templateId, followsDefault) {
    if (opening) return { error: "Tunggu WhatsApp membuka chat sebelumnya." };
    if (!Number.isSafeInteger(lead?.id) || !/^628\d{7,12}$/.test(lead.phone) ||
        typeof lead.name !== "string" || typeof lead.origin !== "string") {
      return { error: "Nomor WhatsApp lead tidak valid." };
    }
    if (!validDrafts(templateId, drafts)) {
      return { error: "Template WhatsApp belum tersedia untuk lead ini." };
    }
    if (currentChat() && selected.lead.id === lead.id && selected.lead.origin === lead.origin) {
      selected.drafts = drafts;
      selected.templateId = templateId;
      selected.followsDefault = followsDefault;
      selected.lead.leadType = lead.leadType;
      selected.lead.getcontactName = lead.getcontactName;
      if (selected.status !== "saving" && lead.contactedAt !== undefined) {
        selected.contactedAt = lead.contactedAt;
      }
      return { state: state() };
    }
    opening = true;
    const operation = ++interaction;
    const cancelled = () => operation !== interaction;
    try {
      await openWhatsAppChat(lead.phone, cancelled);
      if (cancelled()) return { error: "Pemilihan chat dibatalkan." };
      bindChat(lead, drafts, templateId, followsDefault);
      return { state: state() };
    } catch (err) {
      if (cancelled()) return { error: "Pemilihan chat dibatalkan." };
      // Chat lama tidak boleh dipakai untuk mengirim pesan ke lead yang gagal dibuka.
      selected = { lead, left: true, flagOnly: true, contactedAt: lead.contactedAt };
      pending = null;
      announce();
      return { error: err.message, state: state() };
    } finally {
      opening = false;
    }
  }

  function insertIntro(index, id) {
    const composer = currentChat();
    if (!composer || selected.lead.id !== id) return { error: "Pilih kembali kontak di WA Companion." };
    if (!selected.templateId) return { error: "Pilih Template chat terlebih dahulu." };
    const { drafts } = selected;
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
    selected.placedIntro = { index };
    return { inserted: true };
  }

  function saveContact(chat, contacted, completeIntro = false) {
    if (!completeIntro && chat.status === "saving") return Promise.resolve();
    const previous = chat.contactSave;
    if (completeIntro) chat.introCompletionPending = true;
    chat.status = "saving";
    announce();
    const task = (async () => {
      await previous;
      await writeContact(chat, contacted, completeIntro);
      if (chat.contactSave === task) {
        chat.contactSave = null;
        chat.status = chat.error ? "error" : "";
        announce();
      }
    })();
    chat.contactSave = task;
    return task;
  }

  async function writeContact(chat, contacted, completeIntro) {
    const result = await chrome.runtime.sendMessage({
      type: "set-whatsapp-contacted", id: chat.lead.id, origin: chat.lead.origin, contacted, completeIntro,
    }).catch((err) => ({ error: err.message }));
    const saved = result && !result.error && Object.hasOwn(result, "contactedAt") &&
      Boolean(result.contactedAt) === contacted && (!completeIntro || result.leadType === "COLD");
    chat.error = saved ? "" : result?.error || "Status belum bisa disimpan.";
    if (saved) {
      chat.contactedAt = result.contactedAt;
      if (completeIntro) {
        chat.lead.leadType = result.leadType;
        chat.introCompletionPending = false;
      }
      chrome.runtime.sendMessage({
        type: "whatsapp-contact-saved", id: chat.lead.id, origin: chat.lead.origin, contactedAt: chat.contactedAt,
        leadType: completeIntro ? result.leadType : undefined,
      }).catch(() => {});
    }
  }

  const outgoingKey = (bubble) => bubble.closest('[data-id^="true_"]')?.getAttribute("data-id") || bubble;

  function leaveChat() {
    if (!selected) return;
    if (selected.flagOnly) {
      selected = null;
      announce();
      return;
    }
    if (selected.left) return;
    selected.left = true;
    pending = null;
    announce();
  }

  function trackSend() {
    const composer = currentChat();
    if (!composer) return;
    const { placedIntro } = selected;
    const completeIntro = placedIntro?.index === 2;
    if (!completeIntro && (selected.contactedAt || selected.status === "saving")) return;
    const text = comparable(read(composer));
    if (!text) return;
    if (pending?.text === text && pending.completeIntro === completeIntro && Date.now() < pending.until) return;
    const before = new Set(Array.from(document.querySelectorAll(outgoing), outgoingKey));
    pending = { text, before, completeIntro, placedIntro, until: Date.now() + 15000 };
  }

  new MutationObserver(() => {
    if (!selected || selected.left) return;
    const header = document.querySelector(chatHeader);
    if (!header) return;
    if (!sameChat(header)) {
      leaveChat();
      return;
    }
    if (!pending) return;
    if (Date.now() > pending.until) {
      pending = null;
      return;
    }
    for (const bubble of document.querySelectorAll(outgoing)) {
      if (pending.before.has(outgoingKey(bubble))) continue;
      const texts = bubble.querySelectorAll(messageText);
      if (!Array.from(texts).some((element) => comparable(read(element)) === pending.text)) continue;
      const { completeIntro, placedIntro } = pending;
      pending = null;
      if (selected.placedIntro === placedIntro) selected.placedIntro = undefined;
      saveContact(selected, true, completeIntro);
      break;
    }
  }).observe(document, { childList: true, subtree: true, characterData: true, attributes: true, attributeFilter: ["title", "data-id"] });

  window.addEventListener("keydown", (event) => {
    if (!event.isTrusted || event.key !== "Enter" || event.isComposing || event.shiftKey ||
        event.ctrlKey || event.metaKey || event.altKey || !currentChat()?.contains(event.target)) return;
    trackSend();
  }, true);

  document.addEventListener("input", (event) => {
    const composer = currentChat();
    if (composer?.contains(event.target) && !read(composer)) selected.placedIntro = undefined;
  }, true);

  document.addEventListener("pointerdown", (event) => {
    if (!event.isTrusted) return;
    interaction += 1;
    if (event.target.closest("#side, #pane-side")) leaveChat();
    if (sendButton(event.target)) trackSend();
  }, true);

  document.addEventListener("click", (event) => {
    if (event.isTrusted && sendButton(event.target)) trackSend();
  }, true);

  function sendButton(target) {
    const button = target.closest("#main footer button, #main footer [role='button']");
    return button?.querySelector('[data-icon="send"], [data-icon="wds-ic-send-filled"]') ||
      button?.matches('[aria-label="Send" i], [aria-label="Kirim" i]') ||
      target.closest('#main footer [data-icon="send"], #main footer [data-icon="wds-ic-send-filled"]');
  }

  chrome.runtime.onMessage.addListener((message, sender, reply) => {
    if (message.type === "get-whatsapp-state") reply(state());
    if (message.type === "insert-whatsapp-intro") reply(insertIntro(message.index, message.id));
    if (message.type === "set-whatsapp-template") {
      if (!currentChat() || selected.lead.id !== message.id || selected.lead.origin !== message.origin) {
        reply({ error: "Pilih ulang kontak di WA Companion." });
      } else if (!validDrafts(message.templateId, message.drafts)) {
        reply({ error: "Template WhatsApp belum siap." });
      } else {
        selected.drafts = message.drafts;
        selected.templateId = message.templateId;
        selected.followsDefault = message.followsDefault === true;
        reply({ updated: true });
      }
    }
    if (message.type === "update-whatsapp-lead-details" && selected?.lead.id === message.id &&
        selected.lead.origin === message.origin) {
      for (const field of ["leadType", "getcontactName"]) {
        if (typeof message[field] === "string") selected.lead[field] = message[field];
      }
      if (message.contactedAt === null || typeof message.contactedAt === "string") {
        selected.contactedAt = selected.lead.contactedAt = message.contactedAt;
        if (selected.status !== "saving" && !selected.introCompletionPending) selected.status = "";
      }
      reply(state());
    }
    if (message.type === "choose-whatsapp-lead") {
      chooseLead(message.lead, message.drafts, message.templateId || "", message.followsDefault === true).then(reply);
      return true;
    }
    if (message.type === "set-whatsapp-contact" && currentChat() && typeof message.contacted === "boolean" &&
        selected.lead.id === message.id && selected.lead.origin === message.origin) {
      saveContact(selected, message.contacted).then(() => reply(state()));
      return true;
    }
    if (message.type === "retry-whatsapp-intro-completion" && currentChat() &&
        selected.lead.id === message.id && selected.lead.origin === message.origin &&
        selected.status !== "saving" && selected.introCompletionPending) {
      saveContact(selected, true, true).then(() => reply(state()));
      return true;
    }
  });

  if (location.pathname === "/send") {
    const launchInteraction = interaction;
    chrome.runtime.sendMessage({ type: "claim-whatsapp-launch" }).then(async (lead) => {
      if (!lead?.id) return;
      const cancelled = () => interaction !== launchInteraction || Boolean(selected);
      const ready = await waitForChatUI(() => {
        const header = document.querySelector(chatHeader);
        return header && document.querySelector(chatComposer) && matchesPhone(header, lead.phone);
      }, cancelled, 600000);
      if (ready && !cancelled()) bindChat(lead, []);
    }).catch(console.error);
  }
})();
