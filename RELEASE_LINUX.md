# Croc cho Linux x64

Giải nén gói, mở terminal trong thư mục `bundle`, chạy `./run-croc`.
Dùng `./install.sh` để cài vào tài khoản hiện tại và tạo mục Croc trong menu ứng dụng. Không cần sudo để cài app. Bản cài cũ được giữ lại khi cập nhật.

Gói phát hành kèm GTK 3, GStreamer, codec H.264 (x264/libav), capture X11/PipeWire, font và các thư viện phụ thuộc. Không cần tự cài GTK hoặc codec. Chạy `./run-croc --check-runtime` để kiểm tra runtime và một pipeline mã hóa/giải mã H.264 ngay trên máy.

Phạm vi: Linux **x86_64**, **glibc 2.35 trở lên** (Ubuntu 22.04 trở lên hoặc hệ tương thích), có desktop X11/Wayland và driver GPU/OpenGL hoạt động. Không phải bản cho ARM64, Alpine/musl hay máy không có desktop. Giữ nguyên các thư mục `data/`, `lib/`, `runtime/` đi cùng executable.

BlueZ, NetworkManager và D-Bus là các dịch vụ của máy chủ; gói không thay thế driver hoặc daemon hệ thống. Wayland cần PipeWire và xdg-desktop-portal tương ứng desktop để hệ điều hành cho phép chia sẻ màn hình. Nếu cần Wi-Fi Direct, chạy `./setup-wifi-direct.sh`; tiện ích sẽ yêu cầu quyền quản trị và các thành phần tích hợp hệ thống nếu còn thiếu. BLE chỉ dùng discovery/bootstrap.

`runtime/MANIFEST.json` liệt kê runtime và checksum; `runtime/licenses/` kèm thông báo bản quyền từ các gói Ubuntu. Tải release từ GitHub của dự án và đối chiếu `SHA256SUMS.txt` trước khi cài.
