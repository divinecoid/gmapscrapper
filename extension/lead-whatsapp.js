document.addEventListener("click", async (event) => {
  if (!event.isTrusted || event.defaultPrevented || event.button !== 0 ||
      event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;

  const link = event.target.closest("#rows td.phone a.wa[data-lead-id]");
  if (!link) return;
  const url = new URL(link.href);
  const phone = url.pathname.slice(1);
  const name = link.closest("tr").querySelector("td.name strong")?.textContent.trim();
  const id = Number(link.dataset.leadId);
  if (url.origin !== "https://wa.me" || !/^628\d{7,12}$/.test(phone) || !name || !id) return;

  event.preventDefault();
  try {
    const result = await chrome.runtime.sendMessage({ type: "open-lead-whatsapp", lead: { id, name, phone } });
    if (result?.opened) return;
  } catch (error) {
    console.error(error);
  }
  window.open(url.href, "_blank", "noopener,noreferrer");
});

chrome.runtime.onMessage.addListener((message, _sender, reply) => {
  if (message.type !== "get-dashboard-whatsapp-drafts" || !Number.isSafeInteger(message.id) || message.id < 1) return;
  fetch("/api/leads/" + message.id + "/whatsapp-drafts", { cache: "no-store", redirect: "error" })
    .then((response) => response.ok ? response.json() : null)
    .then(reply, () => reply(null));
  return true;
});
