package scraper

// Semua selector DOM Google Maps dikumpulkan di file ini. Kalau suatu saat
// Google mengubah tampilannya, cukup perbaiki di sini.

// jsPageState mendeteksi halaman apa yang sedang tampil setelah pencarian.
// String kosong artinya halaman belum siap.
const jsPageState = `(() => {
  if (location.pathname.startsWith('/sorry')) return 'captcha';
  if (location.hostname.startsWith('consent.')) return 'consent';
  const notice = document.querySelector('[role="main"] .Q2vNVc');
  if (notice && /tidak dapat menemukan|can.t find/i.test(notice.textContent)) return 'empty';
  if (document.querySelector('div[role="feed"] a[href*="/maps/place/"]')) return 'feed';
  const title = document.querySelector('h1.DUwDvf');
  if (title && title.textContent.trim() && location.pathname.includes('/maps/place/')) return 'place';
  return '';
})()`

// jsRejectConsent menekan tombol "Tolak semua" di halaman persetujuan cookie.
const jsRejectConsent = `(() => {
  const btn = [...document.querySelectorAll('button')].find(b =>
    /tolak semua|reject all/i.test(b.textContent + ' ' + (b.getAttribute('aria-label') || '')));
  if (btn) btn.click();
  return !!btn;
})()`

// jsCollectAndScroll mengambil link tempat di daftar hasil lalu scroll ke bawah.
const jsCollectAndScroll = `(() => {
  const feed = document.querySelector('div[role="feed"]');
  if (!feed) return { links: [], end: false };
  const links = [...feed.querySelectorAll('a[href*="/maps/place/"]')].map(a => a.href);
  const tail = feed.lastElementChild ? feed.lastElementChild.textContent : '';
  const end = !!feed.querySelector('span.HlvSq') ||
    /akhir daftar|end of the list/i.test(tail);
  feed.scrollTop = feed.scrollHeight;
  return { links, end };
})()`

// jsPlaceReady true kalau judul tempat sudah tampil.
const jsPlaceReady = `(() => {
  if (location.pathname.startsWith('/sorry')) return true;
  const title = document.querySelector('h1.DUwDvf');
  return !!(title && title.textContent.trim());
})()`

// jsDetailsReady true kalau baris info (alamat, telepon, dll) sudah tampil.
const jsDetailsReady = `!!document.querySelector('[data-item-id="address"], [data-item-id="authority"], [data-item-id^="phone:"], [data-item-id="oloc"], [data-tooltip="Salin alamat"]')`

// jsExtract membaca data dari panel detail tempat.
const jsExtract = `(() => {
  const rowText = (el) => {
    if (!el) return '';
    const inner = el.querySelector('.Io6YTe');
    if (inner) return inner.textContent;
    const label = el.getAttribute('aria-label');
    return label ? label.replace(/^[^:]+:\s*/, '') : el.textContent;
  };
  const title = document.querySelector('h1.DUwDvf');
  const phone = document.querySelector('[data-item-id^="phone:tel:"]');
  const site = document.querySelector('a[data-item-id="authority"]');
  // Tempat bertipe "Bangunan" menampilkan alamat tanpa data-item-id.
  const plainAddress = document.querySelector('[role="main"] [data-tooltip="Salin alamat"] .DkEaL');
  return {
    captcha: location.pathname.startsWith('/sorry'),
    name: title ? title.textContent : '',
    address: rowText(document.querySelector('[data-item-id="address"]')) ||
      (plainAddress ? plainAddress.textContent : ''),
    website: site ? site.href : '',
    phone: phone ? (rowText(phone) || phone.dataset.itemId.replace('phone:tel:', '')) : ''
  };
})()`
