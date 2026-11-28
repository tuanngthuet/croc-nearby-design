# Ghi chú kiểm thử trên máy của chủ dự án

- Điện thoại Android 13 dùng kiểm thử **không có mật khẩu/PIN**. Chủ máy đã cho phép tự bật màn hình rồi **vuốt lên để mở khóa**; không hỏi lại người dùng cho thao tác này.
- Khi dùng ADB, bật màn hình, chờ khoảng 1–2 giây cho hiệu ứng đánh thức kết thúc rồi vuốt lên. Không nhầm màn hình đen trong hiệu ứng đánh thức với lỗi render/crash của app.
- Tiếp tục kiểm thử và triển khai Linux + Android theo phạm vi đã được yêu cầu. Windows để sau; Bluetooth Classic đã được thay bằng Wi-Fi Direct, BLE chỉ phục vụ discovery/control.

- Kiểm thử bổ sung có Redmi Note 11 Android 12, serial `e2b7c38a`; OPPO Android 13 là `AQWOQS9LKZSK8LFI`. Khi cắm hai máy, **luôn dùng `adb -s <serial>`** để tránh thao tác nhầm thiết bị.
- Chủ máy đã bật quyền cài qua USB và gỡ lỗi USB (cài đặt bảo mật) trên Redmi để kiểm thử. Không xóa dữ liệu/uninstall app chính khi chạy fixture; cập nhật APK bằng `install -r`.

- Kiến trúc bắt buộc theo chủ dự án: sửa trực tiếp bản clone `new-app/croc-engine`; file/text/folder dùng transport TCP Croc gốc. Chỉ streaming dùng UDP/QUIC DATAGRAM bổ sung trong Croc, xác thực bằng phiên PAKE Croc. Không chuyển file sang QUIC. App tắt relay Internet; BLE chỉ discovery/bootstrap.

- CrocDrop và Streaming dùng chung phiên kết nối thiết bị. Dừng chia sẻ chỉ đóng stream và giữ nguyên ID phiên/socket heartbeat/nhóm P2P; chỉ Ngắt kết nối mới đóng phiên chung. Sau khi chấp thuận kết nối, không hỏi nhận stream lại; vẫn giữ quyền capture của hệ điều hành ở máy gửi.
