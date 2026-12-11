document.addEventListener("click", async (event) => {
  if (!event.isTrusted || event.defaultPrevented || event.button !== 0 ||
      event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;

  const link = event.target.closest("#rows td.phone a.wa[data-lead-id]");
  if (!link) return;
  const url = new URL(link.href);
  const id = Number(link.dataset.leadId);
  const name = link.closest("tr")?.querySelector("td.name button, td.name strong")?.textContent.trim();
  if (!Number.isSafeInteger(id) || id < 1 || !name || url.origin !== location.origin ||
      url.pathname !== "/api/leads/" + id + "/whatsapp") return;

  event.preventDefault();
  try {
    const response = await fetch(url, { headers: { Accept: "application/json" }, cache: "no-store" });
    if (!response.ok) throw new Error("Kontak WhatsApp tidak dapat dibuka.");
    const { phone, phoneCountry } = await response.json();
    if (typeof phone !== "string" || !/^[1-9][0-9]{6,14}$/.test(phone)) throw new Error("Nomor WhatsApp tidak valid.");
    const { leadType, contactedAt, getcontactName } = link.dataset;
    const lead = { id, name, phone, phoneCountry, leadType, getcontactName, contactedAt: contactedAt === "" ? null : contactedAt };
    const result = await chrome.runtime.sendMessage({ type: "open-lead-whatsapp", lead });
    if (result?.opened) return;
  } catch (error) {
    console.error(error);
  }
  window.open(url.href, "_blank", "noopener,noreferrer");
});
