// Membaca kata kunci dan posisi peta dari URL Google Maps.

const DEFAULT_ZOOM = 15;

function decode(part) {
  try {
    return decodeURIComponent(part.replace(/\+/g, " ")).trim();
  } catch {
    return "";
  }
}

/**
 * @param {string} raw
 * @returns {{query: string, area: {lat: number, lng: number, zoom: number} | null} | null}
 *          null kalau bukan URL Google Maps.
 */
export function parseMapsUrl(raw) {
  let url;
  try {
    url = new URL(raw);
  } catch {
    return null;
  }
  if (!/^(www\.|maps\.)?google\.[a-z.]+$/.test(url.hostname) || !url.pathname.startsWith("/maps")) {
    return null;
  }

  const path = url.pathname;
  // Urutan penting: saat satu tempat dibuka dari hasil pencarian, URL-nya
  // /maps/place/... tapi kata kunci aslinya ada di "!2m1!1s<kata kunci>".
  const search = path.match(/^\/maps\/search\/([^/@][^/]*)/);
  const context = path.match(/!2m1!1s([^!/]+)/);
  const place = path.match(/^\/maps\/place\/([^/@][^/]*)/);

  let query = "";
  if (search) query = decode(search[1]);
  else if (context) query = decode(context[1]);
  else if (place) query = decode(place[1]);
  else query = (url.searchParams.get("query") || url.searchParams.get("q") || "").trim();

  let area = null;
  const at = path.match(/\/@(-?\d+(?:\.\d+)?),(-?\d+(?:\.\d+)?)(?:,(\d+(?:\.\d+)?)z)?/);
  if (at) {
    // Zoom dibatasi supaya area pencarian tidak terlalu sempit/lebar. Mode
    // satelit memakai satuan meter, jadi dipakai zoom default.
    const zoom = at[3] ? Math.min(17, Math.max(10, Math.round(Number(at[3])))) : DEFAULT_ZOOM;
    area = { lat: Number(at[1]), lng: Number(at[2]), zoom };
  }

  return { query, area };
}
