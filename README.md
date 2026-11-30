# Croc Nearby

Ứng dụng Flutter + Croc engine cho chia sẻ tệp, Croc Chat, streaming màn hình và điều khiển từ xa.

- Giao diện Flutter: [`app/`](app/README.md), lõi Croc: [`croc-engine/`](croc-engine/).
- Trạng thái Linux/Android và các thay đổi kiến trúc: [`docs/IMPLEMENTATION_STATUS.md`](docs/IMPLEMENTATION_STATUS.md).
- Yêu cầu triển khai Windows: [`docs/WINDOWS_HANDOFF.md`](docs/WINDOWS_HANDOFF.md).
- Luồng BLE → Wi-Fi Direct mới nhất: [`docs/BLE_WIFI_DIRECT_AUDIT.md`](docs/BLE_WIFI_DIRECT_AUDIT.md).

Dùng `.env.example` làm mẫu cấu hình FCM cục bộ (hoặc `FCM_PUSH_ENDPOINT` qua Cloudflare Worker tại `workers/fcm-push/`). `.env`, credential được sinh khi build và các artifact không được theo dõi trong Git. Xem tài liệu app để build và đóng gói trên Windows (`scripts/build-windows.ps1`), Linux (`scripts/build-linux.sh`) và Android (`scripts/build-android.sh`).

Cấu trúc repo: `app/` chứa giao diện Flutter; `bridge/` là C ABI Go; `croc-engine/` chứa lõi Croc; `native/` và `plugins/` chứa tích hợp nền tảng; `scripts/` chứa lệnh build/cài/kiểm tra; `tests/` chứa fixture; `workers/` chứa backend push. Mã tham khảo FlCroc cũ đã được loại bỏ.
