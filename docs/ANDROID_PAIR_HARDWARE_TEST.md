# Kiểm thử hai điện thoại Android — 28/11/2026

Phạm vi: Croc release trên OPPO CPH2237 Android 13 và Redmi Note 11 Android 12. Thử BLE discovery/control → Wi-Fi Direct, gửi tệp qua UI hai chiều, lưu qua SAF vào thư mục đã chọn, tái kết nối và mở lại app. Không phải bài nghiệm thu Linux↔Linux, streaming Android↔Android hay tương thích mọi model Android.

## Thiết bị và cách xác minh

- OPPO: `AQWOQS9LKZSK8LFI`, thư mục nhận `Download/000-croc-radio`.
- Redmi: `e2b7c38a`, thư mục nhận `Download/000-croc-pair-received`.
- Chủ máy đã cho phép cài APK qua USB và gỡ lỗi USB bảo mật trên MIUI. Cài bằng `install -r`, giữ dữ liệu và quyền thư mục.
- Bấm chọn đúng danh sách BLE, xác thực SAS/consent giữa hai app; ghi native P2P group/IP và cả hai composer Wi-Fi Direct. Tệp nguồn được chuẩn bị bằng USB; lượt gửi được kích hoạt từ UI Croc, sau đó đọc file trong bộ nhớ nhận qua ADB và đối chiếu SHA-256 độc lập.
- Không lấy màn hình thành công hay lịch sử cũ làm bằng chứng duy nhất; mỗi lượt dưới đây có một đường dẫn public output riêng.

## Lỗi tìm được và sửa

1. Android 12 báo `network name must be non-empty` khi dùng `WifiP2pConfig.Builder` chỉ với địa chỉ peer. Chuyển Android 10–12 sang constructor gốc + deviceAddress/PBC; Android 13+ giữ Builder với chế độ nhóm không persistent. [API WifiP2pConfig](https://developer.android.com/reference/android/net/wifi/p2p/WifiP2pConfig), [Builder](https://developer.android.com/reference/android/net/wifi/p2p/WifiP2pConfig.Builder).
2. Sau sửa API, hai Connect đồng thời vẫn kẹt ở GroupNegotiationState/ProvisionDiscoveryState và timeout khoảng 65 giây. Android logical owner nay gửi compact authenticated hint `i:true`; phía join chờ đúng peer thay vì gọi Connect đối ứng. Sau làm sạch phiên OS cũ, nhóm tạo được và các lượt reconnect không cần reset radio. Kết quả phù hợp giả thuyết tranh chấp lệnh Connect; chưa phải chứng minh nguyên nhân của mọi lỗi radio.
3. `Mở thư mục` truyền tree URI khiến DocumentsUI mở Download cha. Đổi sang document URI được dựng bằng `DocumentsContract.buildDocumentUriUsingTree`; dữ liệu và quyền thư mục không đổi. Bản cuối chỉ bổ sung sửa opener này so với bản đã chạy các bài truyền bên dưới.

Lần làm sạch OS duy nhất sau timeout: tắt/bật Wi-Fi của hai điện thoại. Không thay cấu hình mạng Linux, không xóa dữ liệu app, không dùng Bluetooth Classic. Constructor Android 12 dùng chính sách networkId mặc định của nền tảng; không gọi API ẩn để ép non-persistent mode.

## Kết quả sau sửa đường kết nối

| Lượt | Chiều | Số byte | Kết quả |
|---|---|---:|---|
| 1 (phiên đầu) | OPPO → Redmi | 65,553 | SHA-256 khớp, lưu ra thư mục SAF |
| 2 (phiên đầu) | Redmi → OPPO | 65,553 | SHA-256 khớp, lưu ra thư mục SAF |
| 3 (phiên đầu) | OPPO → Redmi | 16,777,249 | SHA-256 khớp, lưu ra thư mục SAF |
| 4 (phiên đầu) | Redmi → OPPO | 16,777,249 | SHA-256 khớp, lưu ra thư mục SAF |
| 5 (sau tái kết nối) | Redmi → OPPO | 65,553 | SHA-256 khớp, lưu ra thư mục SAF |
| 6 (sau tái kết nối) | OPPO → Redmi | 65,553 | SHA-256 khớp, lưu ra thư mục SAF |

- Ba phiên thực tế: OPPO khởi tạo; ngắt rồi Redmi khởi tạo; đóng/mở lại hai app rồi OPPO khởi tạo. Cả ba vào được composer Wi-Fi Direct. Hai phiên sau không cần reset Wi-Fi/Bluetooth.
- Logical owner của protocol không nhất thiết là Group Owner do Android chọn. Bài này thấy OS có thể giữ Redmi làm Group Owner khi đổi bên khởi tạo; không suy diễn role chỉ từ groupOwnerIntent.
- Bài thư mục sau mở lại app: OPPO → Redmi, tệp `tệp tiếng Việt.txt` 48 byte khớp nội dung/hash, `zero.bin` 0 byte, và thư mục `empty` tồn tại.
- Một lượt chuẩn bị trước đó chỉ có Unicode + zero, thiếu `empty` trong nguồn do cách chép fixture; không tính đó là test thư mục rỗng đã qua. Fixture được bổ sung rồi gửi lại, kiểm tra public output mới riêng biệt.
- Cả hai giữ persisted read/write SAF grant và mở lại không hỏi chọn thư mục. Kết quả nằm trong các thư mục con `Croc-…` của hai thư mục nhận nêu trên.

## Bằng chứng

- `new-app/test-results/two-android/validated-results.json`: sáu lượt file, đường dẫn output riêng và SHA-256.
- `new-app/test-results/two-android/folder-sha.json`: bài thư mục, bao gồm lượt fixture thiếu thư mục rỗng và lượt đầy đủ đã qua.
- `single-init-clean-confirm.log`, `reverse-init-confirm.log`, `restart-confirm.log`: cả hai composer connected.
- `oppo-before-api-fix.log`, `redmi-before-api-fix.log`, `*-dual-connect.log`: các lỗi trước sửa.
- `oppo-final-native.log`, `redmi-final-native.log`: trace native của bài thử; một số giai đoạn thu riêng theo PID để không lẫn APK cũ.
- `android-unit.log`: 5 unit tests Android pass; `android-final-build.log`: release arm64 build pass. Tương thích API 12 và luồng P2P được xác minh bằng máy thật, không suy từ Android SDK stub unit tests.

## Giới hạn còn lại

- Có một cảnh báo cleanup `Wi-Fi Direct group query timed out` ở Redmi trong lượt ngắt đầu. Dù OS sau đó về InactiveState và reconnect thành công, chưa coi mọi nhánh cleanup đã ổn định.
- Không dùng kết quả cặp điện thoại này để xóa các lỗi timeout/heartbeat của Linux↔Android đã ghi trong audit trước; Linux↔Linux vẫn chưa có cặp phần cứng.
- Chưa có ma trận màn hình tắt lâu/Doze, radio ngắt giữa chừng, dung lượng bộ nhớ đầy, thu hồi quyền thư mục giữa lúc lưu, hoặc video Android↔Android trong lượt này.
- Không có median/p95 tốc độ thiết lập; ba phiên và tệp 16 MiB là kiểm tra chức năng trên đúng hai máy đang cắm, không phải cam kết tương thích mọi ROM.

## Bản bàn giao cuối

APK SHA-256: `4f3c7f6271f3ca780f49f2349bad3823d386dcd3ab6808727573c759f329700a`. Hash APK thực cài trên hai điện thoại đều khớp; xem `final-installed-release.json`.

Nút mở thư mục trên APK cuối đã được kiểm tra từ Lịch sử của cả hai app: Redmi mở thẳng `Download/000-croc-pair-received`; OPPO qua hộp chọn ứng dụng, chọn Files một lần rồi mở đúng `Download/000-croc-radio`. Không đổi ứng dụng quản lý tệp mặc định. Kết quả breadcrumb trong `redmi-final-open-folder.json` và `oppo-final-open-folder.json` đều pass.

Sau kiểm thử, đã ngắt phiên P2P bằng UI và quan sát cả hai OS về InactiveState/groupFormed=false. Dừng các script chạm giữ sáng. Hai máy để ở trình quản lý tệp trong đúng thư mục nhận để chủ máy kiểm tra. Không có thay đổi cài đặt nguồn/màn hình toàn máy. Các fixture nguồn và kết quả nhận được giữ lại.

## Cập nhật luồng nhận sau bài kiểm thử cặp máy

Bản mới yêu cầu thư mục lúc có file offer thay vì lúc mở app. Kiểm thử bổ sung dùng fixture mới riêng trên Redmi để không xóa lựa chọn của app chính: không có picker trước file offer, hủy từ chối lượt nhận, chọn một lần rồi nhận lại không hỏi; 2 output checksum đúng. Chi tiết hiện hành ở phần đầu `IMPLEMENTATION_STATUS.md` và `new-app/test-results/offer-folder/`. App fixture được gỡ sau bài thử; các file nhận thử trong Download/000-croc-offer-folder được giữ để đối chiếu.

## Đổi protocol file sang Croc gốc — 28/11/2026

App chính đã chuyển sang CrocDirect (setup không TLS/SAS; payload native Croc). Kết quả OPPO ↔ Redmi ở trên thuộc protocol Nearby TLS cũ, không được coi là nghiệm thu Android ↔ Android cho bản mới. Chủ máy yêu cầu chuyển kiểm thử sang OPPO sau khi Redmi mất USB. Linux ↔ OPPO gửi hai tệp 16 MiB qua LAN bằng Croc gốc, SHA-256 khớp; BLE đã tới app consent nhưng P2P negotiation timeout. Xem `croc-native-hardware-results.json` và mục mới nhất trong IMPLEMENTATION_STATUS.md.
