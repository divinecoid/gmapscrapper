(() => {
  const pattern = /^(true|false)_([0-9]+@(?:c\.us|s\.whatsapp\.net|lid))_([^_]+)(?:_.*)?$/;
  const saved = new Set();
  const queued = new Set();
  const pending = [];
  let settings = null;
  let polling = false;
  let flushing = false;
  let timer;

  function sentAt(bubble) {
    const metadata = bubble.querySelector("[data-pre-plain-text]") || bubble;
    const raw = bubble.getAttribute("data-timestamp") || metadata.getAttribute("data-timestamp");
    if (/^\d{10}(?:\d{3})?$/.test(raw || "")) {
      return new Date(Number(raw) * (raw.length === 10 ? 1000 : 1));
    }
    const label = metadata.getAttribute("data-pre-plain-text")?.match(/^\[([^\]]+)\]/)?.[1];
    const parts = label?.replace(/[\u200e\u200f\u202f\u00a0]/g, " ")
      .match(/^(\d{1,2})[.:](\d{2})(?:\s*([AP])\.?M\.?)?\s*,?\s+(\d{1,4})[/.-](\d{1,2})[/.-](\d{1,4})$/i);
    if (!parts) return null;
    const [, hour, minute, meridiem, first, second, third] = parts;
    const locale = document.documentElement.lang || navigator.language;
    const order = new Intl.DateTimeFormat(locale, { year: "numeric", month: "numeric", day: "numeric" })
      .formatToParts(new Date(2000, 10, 22))
      .map(({ type }) => type).filter((type) => ["year", "month", "day"].includes(type));
    const date = first.length === 4
      ? { year: +first, month: +second, day: +third }
      : Object.fromEntries(order.map((type, index) => [type, Number([first, second, third][index])]));
    if (date.year < 100) date.year += 2000;
    const hours = meridiem ? Number(hour) % 12 + (meridiem.toUpperCase() === "P" ? 12 : 0) : Number(hour);
    const result = new Date(date.year, date.month - 1, date.day, hours, Number(minute));
    if (result.getDate() !== date.day || result.getMonth() !== date.month - 1 ||
        result.getHours() !== hours || result.getMinutes() !== Number(minute)) return null;
    return result;
  }

  function scan() {
    if (!settings) return;
    const chats = new Map();
    const cutoff = Date.now() - settings.retentionDays * 86400000 - 60000;
    for (const bubble of document.querySelectorAll("#main [data-id]")) {
      const id = bubble.getAttribute("data-id").match(pattern);
      if (!id || bubble.closest("footer, header")) continue;
      const date = sentAt(bubble);
      if (!date || date.getTime() < cutoff || date.getTime() > Date.now() + 300000) continue;
      const chat = id[2].replace("@s.whatsapp.net", "@c.us");
      const body = [...bubble.querySelectorAll(".selectable-text.copyable-text")]
        .filter((node) => !node.parentElement.closest(".selectable-text.copyable-text, [data-testid*='quoted']"))
        .map((node) => node.innerText || node.textContent).join("\n").replaceAll("\0", "").slice(0, 16000);
      const media = bubble.querySelector("audio, video, img:not([data-plain-text]):not(.emoji), [data-icon*='document'], [data-testid*='audio']");
      const messages = chats.get(chat) || new Map();
      if (!messages.has(id[3])) {
        messages.set(id[3], {
          id: id[3], outgoing: id[1] === "true", sentAt: date.toISOString(),
          body, kind: media ? "media" : body ? "text" : "other",
        });
      }
      chats.set(chat, messages);
    }
    for (const [chat, bubbles] of chats) {
      const messages = [...bubbles.values()];
      for (let start = 0; start < messages.length; start += 48) {
        // Keep neighbouring messages as anchors when older bubbles load later.
        const batch = messages.slice(Math.max(0, start - 1), start + 49);
        const ids = batch.map(({ id }) => chat + "/" + id)
          .filter((id) => !saved.has(id) && !queued.has(id));
        if (!ids.length) continue;
        ids.forEach((id) => queued.add(id));
        pending.push({ chat, messages: batch, ids });
      }
    }
    void flush();
  }

  function resetCapture() {
    settings = null;
    pending.length = 0;
    queued.clear();
    saved.clear();
  }

  async function flush() {
    if (flushing || !settings) return;
    flushing = true;
    try {
      while (pending.length && settings) {
        const batch = pending[0];
        const response = await chrome.runtime.sendMessage({
          type: "save-whatsapp-history", origin: settings.origin, chat: batch.chat, messages: batch.messages,
        });
        if (pending[0] !== batch) break;
        if (response?.available === false) {
          resetCapture();
          break;
        }
        if (response?.saved !== true) break;
        pending.shift();
        batch.ids.forEach((id) => {
          queued.delete(id);
          saved.add(id);
        });
        while (saved.size > 20000) saved.delete(saved.values().next().value);
      }
    } catch {
      // The poll retries if Chrome restarted the service worker.
    } finally {
      flushing = false;
    }
  }

  async function poll() {
    if (polling) return;
    polling = true;
    try {
      const response = await chrome.runtime.sendMessage({ type: "get-whatsapp-history-settings" });
      if (response?.available === true) {
        if (settings?.origin !== response.origin) resetCapture();
        if (settings?.retentionDays < response.retentionDays) saved.clear();
        settings = response;
        scan();
      } else if (response?.available === false) {
        resetCapture();
      }
    } catch {
      // The next poll retries if the worker is unavailable.
    } finally {
      polling = false;
    }
  }

  new MutationObserver((mutations) => {
    if (!settings || timer || !mutations.some(({ target }) =>
      (target.nodeType === Node.ELEMENT_NODE ? target : target.parentElement)?.closest("#main"))) return;
    timer = setTimeout(() => {
      timer = null;
      scan();
    }, 200);
  }).observe(document, {
    childList: true, subtree: true, characterData: true, attributes: true,
    attributeFilter: ["data-id", "data-pre-plain-text", "data-timestamp"],
  });
  void poll();
  setInterval(poll, 10000);
})();
