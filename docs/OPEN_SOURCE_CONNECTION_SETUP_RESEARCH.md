# Khảo sát thiết lập kết nối BLE → Wi‑Fi Direct

Ngày khảo sát: 2026-11-28. Đọc source local tại commit ghim bên dưới, đối chiếu tài liệu upstream. Đây là khảo sát rộng các dự án liên quan, không phải tuyên bố đã tìm hết mọi dự án nguồn mở. Mức độ xác minh của từng dự án khác nhau: ba nguồn đầu có đọc đường thiết lập; các app LAN dùng để phân biệt phạm vi, không có benchmark so sánh trên máy này.

## Kiểm chứng bổ sung trên hai Android

Sau khảo sát đã có thêm Redmi Note 11 Android 12. [Báo cáo phần cứng](ANDROID_PAIR_HARDWARE_TEST.md) ghi lỗi Builder trên API 12, tranh chấp Connect, bản sửa một bên khởi tạo, 6 lượt file checksum khớp và bài thư mục SAF đầy đủ. Đây là bằng chứng riêng cho cặp OPPO/Redmi, không thay các giới hạn Linux trong các lượt trước.

## Nguồn và kết luận

| Dự án / snapshot | Đường kết nối quan sát được | Quyết định cho Croc |
|---|---|---|
| [google/nearby](https://github.com/google/nearby/blob/a2ba4a485152f4ea648e56ab09d4a1a27311487b/connections/implementation/mediums/wifi_direct/wifi_direct_bwu_handler.cc) `a2ba4a485152` | Engine nhiều medium; tạo GO, offer đường nâng cấp, TCP introduction; đổi kênh có LAST_WRITE/SAFE_TO_CLOSE. | Học mô hình bootstrap → nâng cấp, giữ barrier; không nhập toàn bộ SDK/interop Quick Share. |
| [kyujin-cho/Bada](https://github.com/kyujin-cho/Bada/blob/bcb862369515a8f640af8d5aded6785d7bb1e07a/discovery-android/src/main/kotlin/dev/bluehouse/bada/discovery/bootstrap/BleGattInitialControlClient.kt) `bcb862369515` | Android: BLE GATT/Weave với MTU, priority HIGH, CCC notification; Wi‑Fi Direct có createGroup và join bằng SSID/PSK. | Học MTU, async notification và backend theo vai trò; không chép các delay/workaround dành riêng Samsung. |
| [the-beper/KuickShare](https://github.com/the-beper/KuickShare/blob/7ecf1e784342982315fc80d82e4ff9600d70269f/docs/wifi-direct.md) `7ecf1e784342` | Linux: BLE L2CAP/GATT; phía gửi join nhóm Android như station; phía nhận host hotspot. Chế độ thử nghiệm, tập máy đã xác minh hẹp. | Học MTU + barrier + profile NM volatile; station-join là ứng viên backend riêng, không phải bản thay trực tiếp NM P2P. |
| [scottydev40/Scotty](https://github.com/scottydev40/Scotty/blob/fe5aec038de4feb4615fd69c9330a9e61c84026e/internal/platform/implementation/linux/wifi_hotspot.cc) `fe5aec038de4` | Linux fork Nearby: SoftAP trên virtual interface để cùng tồn tại station; fallback/Boost dùng toàn radio. | Học kiểm tra concurrency/channel và báo tác động lên Wi‑Fi; không tự chuyển Croc sang hotspot hay Bluetooth Classic. |
| [spieglt/FlyingCarpet](https://github.com/spieglt/FlyingCarpet/blob/0db145d494c6cbb0dcfbd17215a9317bd41f39ff/README.md) `0db145d494c6` | Đa nền tảng: hotspot/ad-hoc Wi‑Fi, trao đổi thông tin qua Bluetooth hoặc QR; thêm chế độ mạng chung. | Học phân vai host/client và dọn tài nguyên theo phiên; không coi hotspot đồng nghĩa Wi‑Fi Direct P2P ở cả hai đầu. |
| [nozwock/packet](https://github.com/nozwock/packet/blob/1e9fc400020b6fcdbae6ed586872a8d17b6fde26/README.md) `1e9fc400020b` | Quick Share Linux: README hiện nói chỉ triển khai Wi‑Fi LAN, Bluetooth phục vụ discovery. | Không dùng làm bằng chứng đã giải quyết BLE → P2P Linux. |
| [Martichou/rquickshare](https://github.com/Martichou/rquickshare/blob/378d8ae969941bee4bf60ad34ac9cf8bb7005eb7/README.md) `378d8ae96994` | BLE broadcast kích hoạt Android mDNS; transport qua mạng chung trong phần đã khảo sát. | Tham khảo discovery/interop, không sao chép làm giải pháp Wi‑Fi Direct. |
| [grishka/NearDrop](https://github.com/grishka/NearDrop/blob/add655c6c5a40b9ba03c0329b598f2817185f5a9/README.md) `add655c6c5a4` | macOS: README giới hạn Wi‑Fi LAN; macOS không có Wi‑Fi Direct API tương đương Android. | Đọc tài liệu framing/handshake; không suy ra Linux/Android P2P từ tốc độ LAN. |
| [localsend/localsend](https://github.com/localsend/localsend/blob/44f48f18a5503c43873570ff489d27ff1983e198/README.md) `44f48f18a550` | Chia sẻ mạng cục bộ; discovery và HTTPS trong app đa nền tảng. | Tham khảo UI LAN, lifecycle và truyền tệp; không phải mẫu bootstrap BLE → Wi‑Fi Direct. |
| [carlonzo/klardrop](https://github.com/carlonzo/klardrop/blob/4b2a1f739c9540bf2e3e5835d8afea5fdc7091ab/README.md) `4b2a1f739c95` | Kotlin Multiplatform: mạng cục bộ/Bluetooth; Android có WifiTransferLock và TransferCpuLock cho phiên truyền. | Học giữ CPU/Wi‑Fi theo phiên; chưa xác nhận backend native P2P trong phạm vi đã đọc. |

Nguồn bổ sung để đối chiếu nhóm LAN: [KDE Connect](https://github.com/KDE/kdeconnect-kde) và [Warpinator](https://github.com/linuxmint/warpinator/blob/master/README.md). Chỉ đọc tài liệu ở lượt này, không audit toàn bộ backend của hai dự án này.

## Dữ liệu advertise của Croc

| Vị trí | Nội dung | Mục đích |
|---|---|---|
| Service UUID | UUID 128 bit riêng của Croc | Lọc đúng app, không dùng UUID Quick Share khi không triển khai giao thức đó |
| Payload byte 0 | Version 1 | Chọn decoder |
| Payload byte 1 | Bit 0 hỗ trợ P2P, bit còn lại giữ 0 | Khả năng giao thức, không cam kết trạng thái sẵn sàng của radio |
| Payload byte 2–9 | Token ngẫu nhiên 8 byte theo phiên discovery | Gắn quan sát BLE với hello đã xác thực, không thay danh tính TLS |
| Scan response tùy chọn | Tên OS vừa giới hạn quảng bá | Không bắt buộc để phát hiện; tên đầy đủ được kiểm chứng sau xác thực |

Legacy advertisement chỉ có 31 byte: AD/UUID 18 + Flags 3 + payload 10. Bada/KuickShare có các header/slot phục vụ giao thức Quick Share và UUID 16 bit riêng của giao thức đó, không phải bố cục có thể chép nguyên vào UUID 128 bit của Croc. Tính năng frame lớn được opt-in trong metadata GATT, không thêm bit beacon làm decoder cũ từ chối thiết bị. Không quảng bá SSID/password, chứng chỉ hay IP nhóm chưa được tạo.

## Điều nên bắt chước

1. Beacon chỉ dùng để nhận diện dịch vụ/khả năng và tìm đúng endpoint. Không nhét password, IP dự kiến hoặc chứng chỉ vào advertisement; thông tin đường truyền nằm trong kênh đã xác thực. Croc giữ private UUID và beacon 10 byte; không giả mạo UUID Google chỉ để giống Quick Share.
2. GATT phải dùng dung lượng ATT đã thương lượng, không cố định 19 byte. Bada dùng requestMtu và notification; KuickShare đọc MTU từ BlueZ và có fallback. Croc triển khai bước MTU trước, notification là bước riêng còn cần làm.
3. Chỉ một bên điều phối nâng cấp; chuẩn bị listener/đường Wi‑Fi rồi gửi offer gồm thông tin cần để join. Không làm lại toàn bộ discovery nếu đã có thông tin xác thực của nhóm còn hiệu lực.
4. Giữ liên kết với danh tính đã xác thực và xác nhận kênh mới trước khi đóng bootstrap. Google Nearby có introduction/ACK và LAST_WRITE/SAFE_TO_CLOSE. Không xóa các barrier của Croc chỉ để giảm RTT; có thể gộp bản tin nhưng phải giữ cùng tính chất.
5. Backend phải theo khả năng nền tảng: native P2P ↔ native P2P; hoặc Android GO ↔ Linux station khi đã trao đổi credentials an toàn. Hotspot/coexistence là backend khác, cần khai báo riêng, không fallback âm thầm từ lựa chọn Wi‑Fi Direct của người dùng.

## Thay đổi đã viết trong lượt khảo sát

- Metadata GATT có `gatt_frame: 512` để opt-in. Beacon không đổi, client cũ vẫn gửi OPEN một byte và dùng frame 20 byte.
- Client mới chỉ gửi OPEN mở rộng khi metadata cho biết hỗ trợ. OPEN gồm opcode 1 và giới hạn frame uint16 little-endian; server giới hạn theo ATT MTU của chính kết nối.
- Giới hạn chung hai chiều: `min(MTU - 3, 512)`, đã tính cả opcode một byte; MTU không đọc được thì fallback 23. MTU 247 → frame 244 → payload 243 byte; MTU 517 → frame 512 → payload 511 byte. Đây là dung lượng mỗi gói, không phải cam kết tăng tốc toàn phiên 12–26 lần.
- Android client yêu cầu MTU 247 và connection priority HIGH trước service discovery; MTU thực tế lấy từ callback. Linux đọc MTU characteristic do BlueZ cung cấp, không giả định controller hỗ trợ số yêu cầu.
- Server Android theo dõi MTU theo thiết bị. Server Linux đọc `mtu` từ BlueZ WriteValue options. Dữ liệu bị chặn nếu vượt giới hạn của phiên; hàng đợi vẫn có backpressure.
- Hint Linux thêm cờ `i` khi có thể làm host: NetworkManager là bên khởi tạo; Android chờ lời mời, chỉ nhận nhóm có peer khớp địa chỉ P2P đã trao đổi qua kênh xác thực. Hint cũ không có cờ giữ đường active-connect cũ; Android ↔ Android không đổi. Đây là áp dụng nguyên tắc một bên điều phối, không phải nhập backend autonomous-GO của Nearby.
- Android TransferService bổ sung partial CPU wake lock (timeout 10 phút, monitor gia hạn nếu phiên còn hoạt động) và Wi-Fi HIGH_PERF lock; nhả trong onDestroy. Pattern tham khảo [Klardrop WifiTransferLock](https://github.com/carlonzo/klardrop/blob/4b2a1f739c9540bf2e3e5835d8afea5fdc7091ab/android/src/main/kotlin/com/carlom/klardrop/android/share/WifiTransferLock.kt). Không khóa màn hình, không đổi cài đặt tiết kiệm pin toàn máy. Đây là xử lý thiếu sót lifecycle; chưa coi là chứng minh nguyên nhân duy nhất của mọi lần radio timeout.
- Chưa thay polling bằng notification, chưa chuyển sang L2CAP, chưa thay backend NM P2P bằng station/hotspot, chưa gộp các frame control. Không tuyên bố đã hoàn thành các bước này.

## Luồng đích sau các bước tối ưu tiếp theo

```mermaid
sequenceDiagram
    participant A as Máy khởi tạo
    participant B as Máy nhận
    A->>B: BLE beacon discovery
    A->>B: GATT MTU + xác thực TLS + đồng ý kết nối
    Note over A,B: Chuẩn bị discovery P2P có thể song song với xác thực; chưa tạo nhóm trước đồng ý
    B->>A: Một offer nâng cấp (vai trò, peer/credentials, endpoint, session)
    A->>B: Join Wi-Fi và mở kênh TLS gắn với danh tính cũ
    A->>B: Xác nhận đường mới + drain bootstrap
    Note over A,B: Giữ phiên Wi-Fi Direct cho gửi tệp nhiều lần
```

Đây là hướng thiết kế, không mô tả đầy đủ trạng thái code hiện tại. Croc vẫn dùng các bước Prepare/Activate/Ready và các frame trong wifi_direct.go; muốn gộp cần versioning, kiểm thử hủy/timeout/reconnect và đo riêng từng stage.

## Giấy phép và tài liệu API

Thay đổi framing Croc được viết riêng theo API ATT/BlueZ/Android, không nhập code bên ngoài. Nearby/Scotty có Apache-2.0; các file Bada đã đọc có header Apache-2.0 nhưng snapshot không có LICENSE gốc để suy rộng toàn repo. KuickShare GPL có third_party cần xét giấy phép riêng nếu về sau nhập code. Không lấy một nhãn license từ README để áp cho mọi thành phần phụ thuộc.

- [Android BluetoothGatt requestMtu/onMtuChanged](https://developer.android.com/reference/android/bluetooth/BluetoothGatt)
- [BlueZ GATT API: MTU, ReadValue/WriteValue, StartNotify](https://bluez.readthedocs.io/en/latest/gatt-api/)

## Kết quả xác minh của Croc

- Go BlueZ race tests: pass, gồm record lớn đi cả hai chiều ở MTU 23/247/517, legacy OPEN và từ chối frame vượt giới hạn phiên. Bridge race tests: pass.
- Android release unit tests: 5 tests, pass (3 beacon, 2 framing). Hai bản release đã build và cài bằng cập nhật giữ dữ liệu.
- MTU thật: Android khởi tạo → MTU 247/frame 244; Linux khởi tạo → MTU 517/frame 512. Cả hai đã qua xác thực và đồng ý kết nối.
- Trước cờ một bên khởi tạo: lượt Android-init 12:45 gặp supplicant-timeout rồi Android BUSY. Linux-init 12:48 vào được phiên `ed22538f…`, route wifi_direct. Không coi đây là chứng minh đã ổn định.
- Sau cờ một bên khởi tạo: Android-init 12:52 vào được phiên `99fa50fc…`, route wifi_direct; Linux chấp nhận app consent khoảng 12:52:35, Android Activate 12:52:45.234, IPv4 12:52:56.368, có lời mời hệ thống đúng tên được xác nhận. Khoảng 21 giây consent → IPv4 bao gồm thao tác hộp thoại; chưa có median/p95 hay benchmark A/B.
- Lượt reconnect Linux-init 12:54 bị gián đoạn do điện thoại khóa màn hình/USB rút và không xác nhận lời mời trong hạn. Ghi nhận timeout, không tính là pass.
- Đã gọi gửi 16 MiB qua C ABI, nhưng UI history cũ cùng tên không đủ bằng chứng riêng cho lượt mới. Cần tệp basename mới và quan sát tiến trình/kết quả hoặc checksum độc lập; chưa dùng history này để kết luận payload mới pass.

Log máy cục bộ nằm trong `new-app/test-results/mtu-*`. Không coi các lần connect trước bản MTU là kết quả kiểm thử của thay đổi mới.

- Sau khi cắm lại USB, Linux-init 13:02/13:07 lại vào được phiên Wi-Fi Direct với cờ một bên khởi tạo. Lượt GUI Linux chọn `croc-mtu-role-20261128.bin` bằng file picker, bấm Gửi: timeout trước khi có tiến trình nhận. Đây là FAIL payload, không được tính từ lịch sử cũ. Kiểm tra socket thấy SYN-SENT ở một lượt và heartbeat có dữ liệu chưa ACK; TCP probe riêng có lượt kết nối được nhanh. Có dấu hiệu lỗi đường radio/IP gián đoạn, chưa đủ căn cứ quy mọi lỗi về TLS hay MTU.
- Phát hiện foreground transfer service thiếu CPU/Wi-Fi lock (trước đó chỉ media giữ Wi-Fi). Đã bổ sung và sẽ ghi riêng kết quả kiểm chứng bản này. Linux P2P interface báo power management on; thử chỉnh trên interface phiên đã kết thúc bị “No such device”, nên không có cài đặt nguồn Linux nào được đổi.

## Kết quả cuối lượt và phần còn lại

- APK sau bổ sung resource locks đã cài, hash APK trên điện thoại khớp file build: `7c2f151a05325d8dcbc64bd3b050d5a6ed82e370e97a8cea9682d78844c3625a`.
- Xác minh thực tế: lúc Android bắt đầu kết nối 13:12:49 có PARTIAL_WAKE_LOCK `croc:connection` và WifiLock type 3 (HIGH_PERF); khi hủy thiết lập 13:14:54, CPU có REL, không còn lock đang giữ hay TransferService hoạt động. Không đổi cài đặt màn hình/nguồn toàn máy.
- BLE của APK cuối vẫn qua xác thực với frame 244. Lượt P2P cuối có lời mời đúng tên nhưng chưa có IPv4 sau khoảng 64 giây, được hủy; không coi là pass. Chưa có lượt payload thành công được xác nhận riêng trên APK cuối này.
- Framing MTU và lifecycle resource locks đã có kiểm tra; hiệu quả ổn định radio của locks chưa được chứng minh. Còn lỗi tạo nhóm P2P, đường IP/heartbeat và gửi tệp mới như mô tả trên. Không tuyên bố đã hoàn tất tối ưu hay nghiệm thu release ổn định.
- Bước tiếp theo đáng ưu tiên từ khảo sát là đo ACK/retransmit theo interface và thử backend Android autonomous GO → Linux station join bằng SSID/PSK qua kênh đã xác thực, có kiểm tra concurrency và khôi phục Wi-Fi. Đây là thay đổi backend riêng; chưa nhập vào bản vừa cài. Notification và gộp bản tin là các bước tối ưu tiếp theo, không thay cho sửa lỗi IP/radio.

Artefact: `new-app/test-results/croc-linux-x64.tar.gz`, APK release trong `new-app/app/build/app/outputs/flutter-apk/`; checksum trong `new-app/test-results/final-artifacts.sha256`. Bản Linux đang chạy chỉ có một process, phiên P2P kiểm thử đã dọn.
