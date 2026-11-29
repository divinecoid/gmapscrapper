// Memeriksa alamat server yang diisi pengguna.

const LOCAL_HOSTS = ["127.0.0.1", "localhost"];

/**
 * @param {string} raw
 * @returns {string} origin server, tanpa garis miring di akhir
 * @throws {Error} kalau alamat tidak valid atau tidak aman
 */
export function serverOrigin(raw) {
  let url;
  try {
    url = new URL(raw.trim());
  } catch {
    throw new Error("Alamat server tidak valid. Contoh: https://gmaps.divine.co.id");
  }
  if (url.protocol === "https:") return url.origin;
  // Tanpa HTTPS, token bisa dibaca orang lain di jaringan.
  if (url.protocol === "http:" && LOCAL_HOSTS.includes(url.hostname)) return url.origin;
  throw new Error("Server selain di komputer ini harus memakai https://");
}
