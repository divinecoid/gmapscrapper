"use strict";

(() => {
  const key = "leads-appearance";
  const choices = new Set(["system", "light", "dark"]);
  const systemDark = matchMedia("(prefers-color-scheme: dark)");
  let appearance = "system";
  try {
    const saved = localStorage.getItem(key);
    if (choices.has(saved)) appearance = saved;
  } catch {
    // Browsers may block storage.
  }

  function apply() {
    document.documentElement.dataset.theme = appearance === "system"
      ? (systemDark.matches ? "dark" : "light")
      : appearance;
  }

  apply();
  systemDark.addEventListener("change", apply);
  document.addEventListener("DOMContentLoaded", () => {
    const select = document.getElementById("dashboard-appearance");
    select.value = appearance;
    select.addEventListener("change", () => {
      if (!choices.has(select.value)) return;
      appearance = select.value;
      apply();
      try {
        localStorage.setItem(key, appearance);
      } catch {
        // The selection still applies to this page.
      }
    });
  });
})();
