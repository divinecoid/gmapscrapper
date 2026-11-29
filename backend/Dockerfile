FROM golang:1.24-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/gmapscraper .

FROM debian:bookworm-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends chromium ca-certificates fonts-liberation fonts-noto-core \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --create-home --uid 10001 app
COPY --from=build /out/gmapscraper /usr/local/bin/gmapscraper

# Chrome berjalan sebagai user biasa. Sandbox bawaannya tidak bisa dipakai di
# dalam container, jadi dimatikan.
USER app
WORKDIR /home/app
ENV LISTEN_ADDR=0.0.0.0:8787 \
    CHROME_PATH=/usr/bin/chromium \
    CHROME_NO_SANDBOX=true \
    TZ=Asia/Jakarta
EXPOSE 8787
ENTRYPOINT ["gmapscraper"]
