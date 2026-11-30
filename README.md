# Croc Nearby

Ứng dụng Flutter + Croc engine cho chia sẻ tệp, Croc Chat, streaming màn hình và điều khiển từ xa.

- App hiện hành: [`new-app/`](new-app/app/README.md), sửa lõi tại [`new-app/croc-engine/`](new-app/croc-engine/).
- Trạng thái Linux/Android và các thay đổi kiến trúc: [`docs/IMPLEMENTATION_STATUS.md`](docs/IMPLEMENTATION_STATUS.md).
- Yêu cầu triển khai Windows: [`docs/WINDOWS_HANDOFF.md`](docs/WINDOWS_HANDOFF.md).
- Luồng BLE → Wi-Fi Direct mới nhất: [`docs/BLE_WIFI_DIRECT_AUDIT.md`](docs/BLE_WIFI_DIRECT_AUDIT.md).
- `FlCroc-main/` là mã tham khảo cũ; không phải app đang phát triển.

Dùng `.env.example` làm mẫu cấu hình FCM cục bộ (hoặc `FCM_PUSH_ENDPOINT` qua Cloudflare Worker tại `new-app/workers/fcm-push/`). `.env`, credential được sinh khi build và các artifact không được theo dõi trong Git. Xem tài liệu app để build và đóng gói trên Windows (`new-app/scripts/build-windows.ps1`), Linux (`new-app/scripts/build-linux.sh`) và Android (`new-app/scripts/build-android.sh`).
