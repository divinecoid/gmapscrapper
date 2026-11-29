#!/usr/bin/env bash
# Meneruskan sebuah domain ke aplikasi lewat nginx di server, lalu memasang
# HTTPS dengan certbot. Untuk server yang port 80/443-nya dipegang nginx.
#
#   sudo bash setup-nginx.sh [domain] [port]
#
# Hanya menambah satu file konfigurasi baru. Konfigurasi lain tidak diubah, dan
# file baru itu dibatalkan kalau ada langkah yang gagal.
set -euo pipefail

DOMAIN="${1:-leads.divine.co.id}"
PORT="${2:-8787}"
NGINX_DIR="${NGINX_DIR:-/etc/nginx}"
SITE="$NGINX_DIR/sites-available/$DOMAIN"
LINK="$NGINX_DIR/sites-enabled/$DOMAIN"

die() { echo "GAGAL: $*" >&2; exit 1; }

reload_nginx() {
  if command -v systemctl >/dev/null && systemctl is-active --quiet nginx; then
    systemctl reload nginx
  else
    nginx -s reload
  fi
}

rollback() {
  rm -f "$LINK" "$SITE"
  if nginx -t -q; then reload_nginx; fi
  die "$* Konfigurasi baru sudah dibatalkan."
}

[[ $DOMAIN =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ ]] || die "domain tidak valid: $DOMAIN"
[[ $PORT =~ ^[0-9]+$ ]] || die "port tidak valid: $PORT"
[[ $EUID -eq 0 ]] || die "jalankan dengan sudo."
for cmd in nginx certbot curl; do
  command -v "$cmd" >/dev/null || die "$cmd tidak terpasang."
done
[[ -d $NGINX_DIR/sites-available && -d $NGINX_DIR/sites-enabled ]] ||
  die "folder sites-available/sites-enabled tidak ada di $NGINX_DIR."

# Pastikan port itu benar milik aplikasi ini, bukan aplikasi lain.
curl -fsS -m 10 "http://127.0.0.1:$PORT/api/health" 2>/dev/null | grep -q '"app":"gmapscraper"' ||
  die "aplikasi tidak menjawab di 127.0.0.1:$PORT. Deploy dulu, atau periksa port-nya."

[[ ! -e $SITE && ! -L $LINK && ! -e $LINK ]] ||
  die "$SITE sudah ada, tidak ditimpa. Kalau sudah benar, cukup jalankan: certbot --nginx -d $DOMAIN"
if grep -RqsE "server_name([^;]*[[:space:]])${DOMAIN//./\\.}([[:space:];])" \
  "$NGINX_DIR/sites-enabled" "$NGINX_DIR/conf.d"; then
  die "$DOMAIN sudah dipakai konfigurasi nginx lain."
fi
nginx -t -q || die "konfigurasi nginx yang sekarang sudah bermasalah, tidak ada yang diubah."

cat >"$SITE" <<EOF
server {
    listen 80;
    listen [::]:80;
    server_name $DOMAIN;

    # Import CSV bisa sampai 20 MB.
    client_max_body_size 25m;

    location / {
        proxy_pass http://127.0.0.1:$PORT;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_read_timeout 120s;
    }
}
EOF
ln -s "$SITE" "$LINK"

nginx -t -q || rollback "nginx menolak konfigurasi baru."
reload_nginx || rollback "nginx gagal di-reload."

certbot --nginx -d "$DOMAIN" --redirect || rollback "sertifikat HTTPS gagal dibuat."

echo
echo "Selesai. Cek: https://$DOMAIN/api/health"
