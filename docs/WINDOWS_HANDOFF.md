# Bàn giao xây dựng Croc trên Windows

Cập nhật: 29/11/2026. Đây là yêu cầu triển khai tiếp theo, không phải xác nhận Windows đã hoạt động. App hiện được triển khai và kiểm thử chủ yếu trên Linux + Android. Cần làm đầy đủ gửi/nhận, capture/viewer và điều khiển trên Windows, giữ tương thích với hai nền tảng đó.

## Đọc trước khi sửa

Đọc tài liệu này trước, sau đó đọc các mục **cuối** của [IMPLEMENTATION_STATUS.md](IMPLEMENTATION_STATUS.md), [BLE_WIFI_DIRECT_AUDIT.md](BLE_WIFI_DIRECT_AUDIT.md) và code tương ứng. Các mục cũ trong status, app README và `croc-engine/CROC_CHANGES.md` ghi lại quá trình thử nghiệm: có mô tả Bluetooth Classic, relay policy, delivery receipt hoặc thương lượng P2P đã bị thay thế. Không triển khai lại theo những đoạn lịch sử đó.

Cây app cần làm là `new-app/`, không phải `FlCroc-main/` (bản tham khảo cũ). Sửa trực tiếp clone `new-app/croc-engine`; không thêm một bản Croc độc lập khác. `new-app/croc-engine/AGENTS.md` chứa cả workflow upstream; repository ứng dụng nằm ở thư mục gốc.

| Phần | Mã cần đọc |
| --- | --- |
| UI và FFI | `new-app/app/lib/{main,engine,transfers,platform_files}.dart`, `new-app/bridge/` |
| LAN, phiên thiết bị, BLE nâng băng thông | `croc-engine/src/discovery/`, `internal/nearby/`, `src/engine/nearby*.go` |
| Ví dụ nền tảng Linux | `bridge/{bluetooth_linux,wifi_direct_linux,wifi_station_linux,keyring_linux}.go`, `native/bluez/`, `app/linux/runner/` |
| Ví dụ Android | `app/android/app/src/main/kotlin/com/tuanngthuet/croc_nearby_app/{BluetoothPlatform,WifiDirectPlatform,WifiDirectCredentials}.kt` |
| Media và input | `croc-engine/src/croc/media*.go`, `src/engine/media*.go`, `src/quictransport/`, `bridge/media.go`, `native/remote-control/` |
| Chat và thiết bị đã lưu | `src/croc/saved_peer.go`, `src/engine/{chat,saved_devices,saved_rendezvous,saved_lan}.go`, `src/savedpeer/`, `src/savedkey/` |
| FCM | `src/fcmpush/`, `native/fcm-receiver/`, `bridge/{firebase,saved_devices}.go`, `app/lib/saved_push.dart` |

Các đường dẫn không bắt đầu bằng `new-app/` trong bảng thuộc `new-app/croc-engine/`, trừ ví dụ nền tảng được ghi rõ.

## Ranh giới kiến trúc bắt buộc

- File, folder và text dùng **TCP Croc gốc**, qua `croc.Client.Send/Receive`. Không chuyển file sang QUIC, WebRTC hoặc socket riêng của native/Flutter.
- Chỉ streaming dùng **QUIC DATAGRAM trong croc-engine**. Feedback, định dạng và thao tác đi trên reliable stream của cùng kết nối media đã xác thực. Native chỉ làm việc với OS, capture/codec/render/input.
- CrocDrop + Streaming dùng chung **một phiên kết nối thiết bị**. Tab Gửi tệp / Chia sẻ màn hình chỉ hiện sau khi ghép nối. Dừng stream giữ ID phiên, heartbeat và nhóm P2P; chỉ Ngắt kết nối mới đóng phiên chung.
- CrocDrop chạy cục bộ: LAN hoặc BLE bootstrap rồi Wi-Fi Direct. Không đưa public relay vào đường này.
- **Croc Chat khác CrocDrop**: FCM/multicast chỉ hẹn gặp. Cả hai nhánh đều vào **public relay Croc gốc**. Sau đó việc tối ưu/fallback LAN thuộc Croc core, không phải app tự chọn LAN dựa vào IP multicast.
- Không có cơ chế presence online/offline liên tục. Không hiển thị chấm xanh hay “Đang online”, không suy ra đang online từ FCM token, discovery cache hoặc một control session còn trong RAM. “Offline” chỉ là lý do thất bại của một lần gửi không được phản hồi đúng hạn.

## 1. Hoàn thiện nền Windows và bản build

Hiện **chưa có** `new-app/app/windows/`. `bridge/bluetooth_other.go` và `wifi_direct_other.go` đang trả unavailable; `keyring_other.go` không có keyring native. `lib/engine.dart` vẫn mặc định đường dẫn `.so` cho desktop. Chỉ cross-compile được package Go không có nghĩa app Windows đã chạy.

Yêu cầu:

1. Tạo Flutter Windows runner, giữ UI hai tab hiện tại và các plugin đang dùng. Dùng Visual Studio với workload Desktop development with C++, Windows SDK, CMake và Flutter SDK tương thích `pubspec.lock`. Go đang khai báo **1.27.3** trong `go.mod`.
2. Build C ABI thành `croc_engine.dll` bằng CGo/toolchain Windows phù hợp; Go CGo cần compiler hỗ trợ, không mặc định coi `cl.exe` là thay thế trực tiếp cho GCC. Runner C++ vẫn dùng toolchain Visual Studio. Đóng gói DLL cùng runtime, header/export đúng ABI, không hardcode đường dẫn máy phát triển.
3. Sửa `engine.dart`, các worker/isolate mở thư viện, CMake và loader cho DLL. Không vô tình nạp hai engine/profiles cho UI và FCM.
4. Bổ sung Windows trong `AppPlatform`: đường dẫn AppData/Downloads theo OS, hostname, mở thư mục bằng Windows shell, chọn file/folder, fullscreen thật, notifications và capability/radio settings. Không gọi `xdg-open`, `hostnamectl`, `notify-send` trên Windows; không dùng `HOME` để suy ra Downloads Windows.
5. OS binding Windows cần ổn định sau cài lại app trong cùng phạm vi OS; dùng module machine ID hiện có và kiểm chứng trên Windows. UUID app là giá trị dẫn xuất, tên người dùng đổi độc lập. Không tự sinh lại UUID mỗi lần chạy; không dùng MAC Wi-Fi ngẫu nhiên làm danh tính.
6. Bổ sung `keyring_windows.go` hoặc adapter DPAPI/Credential Manager đúng contract để bảo vệ profile, key cặp và credential FCM. Không dùng sự tồn tại của file `.env` làm danh tính thiết bị.
7. Cung cấp script build/install Windows, thông báo lỗi thiếu DLL/codec/driver rõ ràng. Phân biệt app ẩn xuống tray còn chạy và process đã thoát: FCM receiver nhúng không tự nhận khi process không tồn tại. Chưa yêu cầu triển khai Windows service hay tự nâng quyền SYSTEM.

Các lệnh sau là hướng dẫn **sau khi đã viết runner/adapters**, không phải script build đã hoàn tất:

```powershell
# Từ thư mục gốc repo
flutter doctor -v
python new-app/scripts/embed-firebase.py
Push-Location new-app/bridge
$env:CGO_ENABLED = '1'
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
$env:CC = 'x86_64-w64-mingw32-gcc' # Hoặc compiler CGo Windows đã kiểm chứng
New-Item -ItemType Directory -Force ../app/build/croc-engine | Out-Null
go build -trimpath -buildmode=c-shared -o ../app/build/croc-engine/croc_engine.dll .
Pop-Location
Push-Location new-app/app
flutter pub get
# Chỉ chạy lần đầu khi thêm runner, kiểm tra diff trước khi giữ file được tạo.
flutter create --platforms=windows .
flutter build windows --release
Pop-Location
```

CMake của Windows phải copy DLL/runtime vào bundle; chỉ chạy các lệnh trên chưa làm thay phần tích hợp này. Kiểm tra cả máy Windows sạch, không dựa vào PATH hoặc DLL còn sót trên máy build. Tài liệu nền: [Flutter Windows](https://docs.flutter.dev/platform-integration/windows/building).

## 2. LAN: discovery và truyền file

Dùng `src/discovery` và contract interface-provider hiện có. Multicast dùng IPv4 `239.255.255.250`, TTL 1; xem hằng số/cổng trong source, không tạo listener Flutter song song. CrocDrop và Croc Chat có mục đích/cổng riêng; chat đang dùng 43129. Join multicast trên đúng interface có địa chỉ, refresh khi đổi mạng/DHCP/P2P, xử lý nhiều NIC, VPN, adapter ảo và sleep/wake. Windows phải cung cấp membership/interface index đúng, không chỉ bind `0.0.0.0` rồi giả định nhận được multicast.

Thông tin discovery chỉ là candidate. LAN vẫn nhập mã ba từ và PAKE Croc trước khi tạo phiên thiết bị. Ghép đôi sai không được chuyển sang một transport “dễ hơn” hoặc tin tên máy. Reconnect/retry phải tách attempt cũ, không để worker cũ hủy phiên mới.

TCP control/data và UDP media có vòng đời riêng dưới engine. Bind socket theo địa chỉ thực của phiên đã chọn; không quảng bá loopback hay NIC ảo sai. Áp dụng firewall rule đúng chương trình/protocol và network profile cần thiết; hiển thị khi bị chặn, không âm thầm tắt Windows Firewall. Wi-Fi Direct tạo subnet/interface mới nên phải kiểm tra lại rule/profile trên subnet đó.

Nhận file phải giữ kiểm tra đường dẫn, symlink/reparse point, tên dành riêng Windows, Unicode, long path, file rỗng, thư mục rỗng và checkpoint/resume. Kết quả mở thư mục và lưu file không được phụ thuộc vào Linux path separator hoặc đổi working directory toàn process.

## 3. BLE → Wi-Fi Direct

BLE chỉ discovery, trao đổi điều khiển và PAKE; **không truyền payload file bằng BLE hoặc Bluetooth Classic**. Implement Windows central/peripheral cần thiết bằng WinRT và báo capability thật theo adapter. Tham khảo [BLE overview](https://learn.microsoft.com/en-us/windows/uwp/devices-sensors/bluetooth-low-energy-overview), [GattServiceProvider](https://learn.microsoft.com/en-us/uwp/api/windows.devices.bluetooth.genericattributeprofile.gattserviceprovider).

Phải giữ nguyên beacon/GATT contract hiện có:

- Private service UUID và các characteristic META/RX/TX lấy từ `native/bluez` / `BluetoothPlatform.kt`; không thay bằng Quick Share UUID để “tương thích”. Service Data v1 có version/flags và discovery token, không chứa secret, SSID hoặc file name.
- Không dial GATT cho từng hàng discovery để đọc metadata. Không làm mới peer chỉ từ cache; xử lý địa chỉ BLE thay đổi, advertisement hết hạn và scan throttling.
- Giữ framing legacy/extended OPEN, ATT MTU và giới hạn frame đã thương lượng. RX write / TX read phải giữ đúng thứ tự, backpressure và deadline/context hủy; adapter không được trả Write thành công trong khi âm thầm bỏ byte.
- Kênh BLE được đóng sau khi hai phía xác nhận bàn giao TCP, không đóng ngay khi bên gửi chỉ mới queue xong khung cuối. Cleanup BlueZ/Windows chậm không được giữ transfer worker bận sau khi UI đã cho gửi.

Wi-Fi Direct setup hiện là **v10**, giới hạn hint/offer 512 byte trong control đã xác thực. Android chủ nhóm cấu hình SSID `DIRECT-xy-Croc-…` và mật khẩu ngẫu nhiên bằng API công khai; không còn tìm peer theo `deviceName`, không cần tên WPS và không phát SSID rỗng. Nếu callback owner thiếu SSID/passphrase, chỉ dùng lại đúng giá trị đã cấu hình tạo nhóm. Không bịa một tên dự phòng chưa từng đưa vào OS.

Ưu tiên nhánh Windows tham gia nhóm Android như Linux `wifi_station_linux.go`: join WPA2 theo SSID/passphrase đã nhận qua PAKE, chờ DHCP, lấy IP thật rồi bàn giao TCP cho engine. Có thể dùng Native Wi-Fi API với profile tạm và [WlanConnect](https://learn.microsoft.com/en-us/windows/win32/api/wlanapi/nf-wlanapi-wlanconnect); tránh đưa mật khẩu vào command line/log. Giữ profile cũ, dọn đúng profile do app tạo, khôi phục khi disconnect nhưng không ghi đè mạng khác do người dùng vừa tự chọn.

Với Windows làm GO / Windows↔Windows, triển khai provider native theo capability driver; [Wi-Fi Direct APIs cho desktop](https://learn.microsoft.com/en-us/windows-hardware/drivers/partnerapps/wi-fi-direct) có nhánh legacy AP với SSID/passphrase. Không coi Mobile Hotspot là luôn chạy được cùng Wi-Fi Direct; cần xử lý xung đột và phần cứng không hỗ trợ. Linux P2P GO hiện vẫn là backend riêng, không dịch từng lệnh `nmcli` thành một giả định WinRT tương đương.

Chỉ trả Ready khi có nhóm đúng và IPv4 usable. Cancel/timeout chỉ dọn tài nguyên của phiên sở hữu; không xóa group/profile của app khác. Dừng stream không được remove group hoặc disconnect Wi-Fi. Kiểm tra adapter station+P2P đồng thời, khác kênh, firewall và chuyển mạng gây mất Internet. Không dùng handshake UDP của Croc Chat để kích hoạt kết nối Wi-Fi Direct của CrocDrop.

## 4. Streaming và điều khiển: tham khảo AirHand đúng phạm vi

Nguồn [sqlpxc/airhand](https://github.com/sqlpxc/airhand), commit đã đọc `a608bb3022b98c1eefdb8749a381b2457d86c4c6`, license MIT. Xem `client/src-tauri/src/host/capture/dxgi.rs` và `dxgi/`, `host/encoder/mf.rs`, `host/input/windows.rs`, `host/input/keymap.rs`, `host/input/thread.rs`, cùng `crates/airhand-link/`. Giữ attribution trong `native/remote-control/LICENSE.airhand` và license asset khi tái sử dụng code.

AirHand có broker/relay, giao thức và frame-stream riêng. Yêu cầu ở đây là học/tái sử dụng xử lý Windows capture/codec/input và cơ chế giảm trễ; **không đem server, Noise handshake hay transport của AirHand vào thay Croc**. App hiện dùng QUIC DATAGRAM/FEC của Croc, không được đổi toàn bộ video sang cơ chế stream-per-frame chỉ vì upstream AirHand làm vậy.

Windows cần cả host lẫn viewer:

- Capture DXGI Desktop Duplication theo nguồn AirHand; xử lý GPU/adapter, resize, DPI/rotation và mất desktop. Media Foundation H.264 low latency/hardware khi có, fallback phần mềm có thông báo capability. Decoder/render native đưa texture/frame vào Flutter, tránh copy buffer thừa và queue tăng vô hạn.
- Giữ profile Croc hiện tại: H.264 khoảng 30 fps, mặc định 8 Mbps, điều chỉnh 1–20 Mbps; giới hạn/căn kích thước theo codec, giữ tỉ lệ nguồn. Frame cũ/quá hạn bị bỏ, mất reference yêu cầu keyframe, feedback có giới hạn tốc độ. Không retransmit frame lỗi thời hay để control/input chờ hàng video.
- Packetizer, reassembly, XOR FEC, reorder, flow control, keyframe request và xác thực vẫn trong `src/croc/media*.go` / `src/quictransport`; không viết lại ở C++/Dart.
- Viewer co giãn theo cửa sổ, giữ tỉ lệ; chế độ thường lấy khung theo hình, fullscreen cho phép viền đen, nút fullscreen ở góc. Hit-test input vào vùng hình, không tính viền đen. Android fullscreen vẫn landscape; Windows fullscreen đổi cửa sổ, không thay logic xoay Android.
- Chủ máy phải bật cho phép điều khiển cho từng stream. Không hỏi nhận stream lại sau khi phiên thiết bị đã được chấp thuận; quyền capture OS ở bên gửi vẫn giữ đúng yêu cầu hệ điều hành.

Windows input dùng cách ánh xạ và lifecycle của AirHand, qua `CrocEngineSendRemoteInput` / `PollRemoteInput` và reliable control hiện có. Native adapter không mở socket. Dùng [SendInput](https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-sendinput) cho chuột/phím, ánh xạ virtual desktop/DPI/multi-monitor, key up/down, wheel và Unicode UTF-16 surrogate pairs. Theo dõi phím/nút đang giữ; mất focus, thu hồi quyền, disconnect, lỗi decoder hoặc stop phải release hết. `SendInput` chịu giới hạn UIPI; bản app thường không được quảng cáo điều khiển UAC/secure desktop như dịch vụ SYSTEM của AirHand.

Giữ các thao tác mobile hiện tại: một ngón rê con trỏ tương đối; tap trái; tap hai ngón phải; kéo hai ngón scroll; pinch chỉ zoom viewer; giữ rồi kéo là drag. Điện thoại dùng IME OS và gửi từng thay đổi ký tự, composition/thay thế dùng text + Backspace phù hợp. PC dùng bàn phím thật khi vùng xem có focus. Không biến pinch thành thao tác zoom trên máy đích hoặc bắt nhập xong rồi bấm xác nhận.

## 5. Croc Chat: gửi và nhận message/file

Đây là phần cần đọc kỹ nhất; không ghép logic chat vào phiên CrocDrop.

### Ghép đôi và metadata

Popup có nhập mã ba từ hoặc hiện mã của mình; chỉ máy nhập có nút xác nhận. `SavedPairOnly` trao thông tin mà không gửi file mồi. Lần đầu chạy PAKE Croc, lưu khóa **32 byte**, identity UUID/tên/public key/token/platform của hai phía sau khi xác minh metadata. Feature hiện tại là `saved-device-key-v3`; xem source thay vì sao chép tên v2 từ tài liệu cũ.

Nếu người dùng gửi file bằng mã với Croc CLI chính thức, file phải nguyên vẹn; metadata app chỉ là extension có thương lượng giữa hai app, không nối byte hay JSON vào file người dùng. Metadata lỗi không được xóa hoặc làm hỏng file đã nhận. Lần sau dùng key đã lưu, xác thực phiên mới bằng challenge và context mới; không chạy lại PAKE người dùng cho từng file/packet. Không bỏ xác thực với relay hoặc kiểm tra peer chỉ vì đã biết tên room.

UUID lấy từ OS binding và được dẫn xuất; tên đổi độc lập, update tới các peer đã lưu qua control có revision. Giữ migration aliases/owner ID và hướng nonce để không mất khóa khi đổi UUID/tên. Xóa thiết bị xóa khóa giải mã file, xử lý revoke/tombstone theo store; ACK thu hồi khác với delivery receipt, không được xóa nhầm cơ chế chống phát lại hoặc xác nhận thu hồi.

### Hẹn gặp và room

```text
Gửi message/file cho peer đã lưu
  ├─ FCM:       A HELLO → B READY → A ACK
  └─ multicast tìm UUID/IP/UDP port, rồi HELLO/READY/ACK qua UDP unicast
Nhánh nào hoàn tất trước → cùng loại room trên public relay Croc
  → xác thực control bằng khóa đã lưu → trao request/metadata
  → TCP Croc gửi/nhận → trạng thái hoàn tất Croc cập nhật bong bóng chat
```

Payload FCM đúng hai trường `{uuid, step}`; step chỉ `HELLO/READY/ACK`, TTL 30 s. Không nhét file, text, tên file, room, key hay lời mời đầy đủ vào FCM. UUID/UDP chỉ là wake hint, không chứng minh danh tính. Các nhánh chạy song song, có state riêng, không chờ cả hai và không tạo hai transfer trùng nhau. Vai trò gửi đồng thời được phân xử theo UUID.

Không thay công thức bằng OTP sáu chữ số. `slot = floor(UnixUTC/30)`; `ControlFor(peer)` dẫn xuất control key từ pair secret 32 byte, sau đó `TimeRoom` dùng HMAC-SHA256 đầy đủ (64 ký tự hex) với pair ID và counter. File room còn ràng buộc request UUID mới và slot đã chốt. Dùng nguyên các hàm `savedpeer.ControlFor`, `TimeRoom`, `Room`, không tự nối chuỗi/lấy giờ địa phương phía Windows. Có cửa sổ thời gian lân cận khi gặp peer và chống replay theo session/record; không đổi room đang dùng giữa chừng khi sang phút mới.

Croc Chat luôn vào relay pool public, kể cả khi UDP thắng. **Không** thêm local TCP relay, gửi relay_port, override địa chỉ bằng IP multicast hoặc chọn Wi-Fi Direct trong lớp chat. Saved resume đã bổ sung key cho cơ chế local probe sẵn có của Croc; tối ưu LAN là việc của core sau hẹn gặp.

Timeout: 30 s kể từ message đầu không có phản hồi → lần gửi thất bại với lý do `offline`; 40 s chờ peer trong room → `room_timeout`. Cả hai có Retry. Không coi đây là presence toàn cục. Không giới hạn file lớn chỉ được truyền 40 s sau khi peer đã xác thực. Retry có request/nonce context mới, thay tin thất bại cũ, chặn callback stale; không tự phát lời mời vô hạn khi người nhận vắng mặt.

### Nhận dữ liệu và hiển thị

Peer đã ghép đôi được tự nhận và tự lưu theo policy hiện có, không hiện xác nhận nhận từng file. Text nằm trong hội thoại, file/folder có tiến độ và vị trí lưu. Linux/Windows dùng thư mục đích hợp lệ; Android dùng SAF đã chọn hoặc Downloads/Croc qua MediaStore, giữ staging khi xuất lỗi. Không bắt Windows thực hiện SAF và không báo đã lưu khi OS ghi lỗi.

**Không có delivery receipt hay ACK “đã nhận file” riêng.** Sender lấy trạng thái hoàn tất từ Croc, hiển thị “Đã gửi”; receiver theo dõi hoàn tất/lưu cục bộ. Không khôi phục thiết kế “Chờ xác nhận / Đã nhận” trong các mục tài liệu cũ. ACK ba bước FCM, ACK khóa/metadata và revoke ACK vẫn có mục đích khác.

### FCM trên Windows: theo Linux

`SavedConfigureFCM` trong `src/engine/saved_devices.go` khởi chạy receiver cho `GOOS != android`, nên Windows phải dùng chung nhánh desktop. `src/fcmpush/receive.go` gọi bản đã pin của `github.com/cpz/firebase_recv`; `native/fcm-receiver/` có bản sửa Web Push header padded/quoted base64url, **giữ replace trong go.mod**, không đổi lại dependency chưa vá. Đây là receiver MCS bên thứ ba, không phải Firebase Messaging Flutter chính thức cho Windows.

Receiver đăng ký/resume, lưu credential vào encrypted saved-peer store, cập nhật token qua `SavedConfigure(token,"desktop")`, gọi `SavedReceivePush`, reconnect khi lỗi. Dùng cancellation/lifecycle và store chung với Linux; không đăng ký một receiver thứ hai trong Dart. Không chấp nhận push giả mạo là quyền ghi file. Android riêng dùng `firebase_messaging`, top-level background entry point và plugin `croc_saved_inbox` để đánh thức native engine; không port nhánh Activity/foreground-service sang desktop.

Sender chung dùng FCM HTTP v1 + OAuth service-account, cache access token; **không cần server tự host, Cloud Functions, Firestore hay Emulator**. Cấu hình đúng tám trường trong `.env.example`, chạy `scripts/embed-firebase.py` trước build. `.env`, private `bridge/firebase-config.json`, `google-services.json` và binary chứa credential không đưa vào Git. Credential nhúng trong binary là lựa chọn hiện tại của chủ dự án; không tự thêm backend ngoài phạm vi.

Kiểm tra thực tế đăng ký Windows token, Windows gửi tới Android/Linux và nhận trả lại, token refresh, receiver reconnect, restart/resume và thiếu mạng. Callback nhận FCM bị lặp hoặc sai không được làm tắt MCS listener. Không chỉ test HTTP sender rồi kết luận Windows đã nhận được push.

## 6. Trình tự triển khai và nghiệm thu

1. Runner/DLL/path/keyring; chạy app trên Windows sạch, giữ UUID/tên/profile sau restart và cập nhật.
2. LAN Windows↔Linux/Android: đúng/sai mã, gửi file/text/folder hai chiều, so SHA-256, Unicode, file rỗng, resume/cancel và thư mục Windows đặc biệt.
3. BLE bootstrap + nhóm Android v10: hai hướng chủ động mở BLE; bảo đảm SSID không rỗng, IPv4 đúng, file qua TCP; test radio off/on, timeout, retry, cancel và khôi phục mạng cũ. Thử thêm Windows GO/Windows↔Windows với phần cứng hỗ trợ. Không suy rộng kết quả mock provider thành kiểm chứng Wi-Fi thật.
4. Streaming cả capture và receive, Windows↔Linux/Android: resize, fullscreen, decode recovery, mạng mất gói; kiểm tra input/Unicode/multitouch, grant/revoke và nhả phím. Lặp stop/start/đổi chiều vẫn cùng phiên thiết bị, không mất nhóm P2P.
5. Chat: ghép đôi bằng ba từ, interop Croc CLI, FCM thật hai chiều, UDP-only và FCM-only, first-wins, timeout 30/40 s, retry mới, tự nhận/lưu, rename/revoke, không badge online và không delivery ACK mới.
6. Chạy Flutter analyze/test; Go tests phù hợp (`src/croc`, `src/engine`, `internal/nearby`, `src/{savedpeer,savedkey,fcmpush,discovery,quictransport}`); native tests input/codec và Windows smoke tests. `-race` cần CGo/toolchain hỗ trợ. Build release thật trên Windows và kiểm tra DLL/runtime từ bundle.

Bàn giao lại: commit source, script build Windows, danh sách dependency/license, log kiểm thử và giới hạn còn lại. Đánh dấu rõ thử nghiệm nào là mô phỏng và thử nghiệm nào chạy trên máy thật; không tuyên bố đã hỗ trợ toàn bộ Windows chỉ dựa vào cross-compile Go.
