# Croc cho Linux x64

Giải nén gói, mở terminal trong thư mục `bundle`, chạy `./run-croc`.
Dùng `./install.sh` để cài vào tài khoản hiện tại và tạo mục Croc trong menu ứng dụng. Không cần sudo để cài app. Bản cài cũ và runtime media được giữ lại khi cập nhật.

Trên Ubuntu/Debian, cài các thư viện hệ thống nếu máy chưa có:

```sh
sudo apt-get install libgtk-3-0 libgstreamer1.0-0 libgstreamer-plugins-base1.0-0 gstreamer1.0-plugins-good gstreamer1.0-plugins-bad gstreamer1.0-plugins-ugly gstreamer1.0-libav gstreamer1.0-x
```

Streaming cần các codec H.264/GStreamer ở trên. Wayland dùng hộp thoại chia sẻ màn hình của hệ thống; X11 dùng cơ chế capture của GStreamer. Nếu cần Wi-Fi Direct, chạy `./setup-wifi-direct.sh` và đọc yêu cầu quyền quản trị mà tiện ích hiển thị. BLE chỉ dùng cho discovery/bootstrap.

Tải gói từ GitHub Releases của dự án và đối chiếu `SHA256SUMS.txt` trước khi cài. Hỗ trợ Linux x64; các thư mục `data/` và `lib/` phải đi cùng executable.
