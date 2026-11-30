# Croc trên Windows, Linux và Android

Ba chức năng chính của app là **CrocDrop**, **Croc** và **Streaming**. CrocDrop tự bật tìm kiếm khi mở, dùng UDP/BLE để tìm thiết bị gần. Chọn nội dung rồi chọn thiết bị, hoặc kéo tệp trực tiếp lên thẻ thiết bị để gửi. Các thẻ có phản hồi hover, ánh sáng theo vị trí chuột và độ nâng nhẹ. Bố cục chuyển sang một cột ở cửa sổ hẹp và tôn trọng tùy chọn giảm chuyển động của hệ thống. Croc chứa gửi và nhận bằng mã. Streaming đã có phiên UDP LAN và capture/codec/render native cho Windows, Linux và Android; trạng thái nghiệm thu phần cứng được cập nhật trong [IMPLEMENTATION_STATUS.md](../../docs/IMPLEMENTATION_STATUS.md). Tác vụ, Lịch sử và Cài đặt nằm ở các nút tiện ích phía trên.


Màn hình gửi và nhận bằng mã sử dụng croc engine đi kèm qua C ABI. App có kéo thả, trình chọn tệp/thư mục và gửi văn bản. Mã có thể sao chép hoặc chia sẻ qua QR. Người nhận chọn thư mục đích rồi xác nhận yêu cầu. Trang Tác vụ hiển thị trạng thái, tiến độ, hủy và thử lại. Lịch sử lưu thông tin về thời gian, hướng, kết quả, số byte và thư mục của lượt nhận thành công. Có thể mở thư mục đã nhận từ lịch sử sau khi khởi động lại app.

CrocDrop dùng UUID ổn định từ danh tính đã lưu để nhận diện thiết bị. Bấm **Tìm lại thiết bị** khởi động lại discovery LAN/BLE; cùng thiết bị giữ nguyên ID sau reload, đổi tên hoặc mở lại app. UUID discovery không thay thế xác thực PAKE hay ID phiên kết nối.

## Gửi và nhận bằng mã trong Croc Chat

Hai nút **Nhận file** và **Gửi file** nằm trên **Kết nối thiết bị**. Chọn tệp rồi nhấn Gửi để tạo mã ba từ; bên nhận nhập mã và chọn thư mục lưu ở lần nhận đầu tiên. Popup hiển thị tiến độ và xác nhận nhận tệp. Đóng popup giữ lượt truyền đang chạy; dùng **Xem lượt truyền bằng mã** để mở lại.

Luồng này dùng API và giao thức TCP Croc hiện có. Khi hai đầu đều là app, sau khi truyền và xác thực danh tính xong, tệp hoặc văn bản được lưu vào đúng hội thoại ở cả hai máy. Tệp nhận dùng chung cơ chế lưu và khôi phục của chat. Với Croc gốc, nội dung vẫn truyền và ghi lịch sử mà không tạo thiết bị/hội thoại giả. Các luồng gửi trực tiếp trong hội thoại và CrocDrop vẫn dùng như trước.

## Build và chạy

Dùng Go 1.27.3, Flutter 3.44.0, Clang hoặc GCC, CMake, Ninja, pkg-config và GTK 3/GStreamer development headers. Từ thư mục gốc của dự án:

```sh
new-app/scripts/build-linux.sh
new-app/app/build/linux/x64/release/bundle/croc_nearby_app
```

Trên Windows (cần Go 1.27+, MinGW-w64 GCC cho CGo, Visual Studio 2022 Desktop development with C++ và Flutter SDK):

```powershell
powershell -ExecutionPolicy Bypass -File new-app/scripts/build-windows.ps1
powershell -ExecutionPolicy Bypass -File new-app/scripts/install-windows.ps1 -AddFirewallRule
```

Giữ nguyên các thư mục `data/` và `lib/` (hoặc các tệp `.dll` trên Windows) của bundle khi di chuyển executable. Có thể đặt biến `CROC_ENGINE_LIBRARY` tới thư viện đã build để chạy Flutter trong môi trường phát triển.

## Trạng thái kiểm thử

Bản release x64 được build trên Ubuntu 22.04. Kiểm thử qua cửa sổ GTK trên Xvfb đã gửi văn bản từ app tới croc CLI, nhận tệp từ CLI sau khi nhấn Đồng ý, so khớp SHA-256 của tệp nhận và kiểm tra hai kết quả được ghi vào lịch sử. Hai luồng dùng một croc relay chạy trên loopback.

Kiểm thử lịch sử trên GTK đã nhận tệp Nearby 330.000 byte, so khớp SHA-256, khởi động lại app rồi dùng nút thư mục từ bản ghi được khôi phục. Bài thử thay `xdg-open` bằng chương trình ghi nhận đối số và xác nhận app truyền đúng đường dẫn thư mục. Xóa lịch sử giữ nguyên tệp đã nhận. Các bài Flutter test bao phủ bản ghi cũ thiếu thư mục và đường dẫn Unicode qua JSON.

Để gửi tệp Nearby qua LAN, mở **CrocDrop** ở cả hai app. Tìm kiếm tự bật khi vào màn hình này. Chọn thiết bị rồi chọn nội dung, hoặc chọn nội dung trước rồi nhấn thẻ thiết bị. Có thể kéo tệp từ trình quản lý tệp lên thẻ thiết bị, hoặc kéo nhóm tệp đã chọn từ vùng nội dung sang thẻ. Hai phía đối chiếu mã sáu chữ số. Người nhận sau đó chọn đồng ý hoặc từ chối yêu cầu nhận tệp. Đặt tên thiết bị và thư mục nhận tại **Cài đặt**.

Khi thư mục gửi Nearby có liên kết tượng trưng, trang **Tác vụ** báo số mục đã bỏ qua. Mở mục này để xem tối đa 32 đường dẫn chi tiết. Chọn trực tiếp một symlink sẽ báo lỗi đường dẫn. Kiểm thử GTK đã chọn thư mục bằng file picker hệ thống và kiểm tra cảnh báo cùng danh sách đường dẫn trên trang Tác vụ. Test engine xác nhận target symlink bên ngoài nguồn được bỏ qua và tệp thường truyền đúng nội dung.

Kiểm thử Nearby LAN dùng hai bản release Ubuntu 22.04 trong hai container có màn hình Xvfb và chung mạng bridge nội bộ. Hai app tìm thấy nhau bằng broadcast, xác nhận SAS rồi truyền tệp 754.321 byte theo cả hai chiều. Tệp nhận có SHA-256 trùng nguồn ở mỗi chiều. Bản mới cũng đã thử soạn và nhận văn bản từ hai cửa sổ Nearby. Văn bản chỉ hiện trong tác vụ, còn lịch sử lưu metadata.

Có thể lưu khóa tin cậy sau khi đối chiếu SAS và xóa khóa trong **Cài đặt**. App vẫn hỏi trước khi nhận dữ liệu. Khóa riêng dùng Linux Secret Service khi có [`secret-tool`](https://manpages.debian.org/bookworm/libsecret-tools/secret-tool.1.en.html) và dịch vụ khả dụng. App hiển thị trong Cài đặt khi hồ sơ dùng tệp riêng thay thế.

Nếu phiên LAN gián đoạn, bấm **Thử lại** từ phía gửi và chấp nhận ở phía nhận. Khi máy nhận đổi token discovery, chọn lại thiết bị và cùng tệp nguồn. Engine chỉ dùng lại phần đã xác minh của cùng người gửi, manifest và thư mục đích. App hiển thị số byte đã dùng lại. Phần còn dở nằm trong thư mục riêng `.croc-nearby-parts` và được dọn khi truyền xong hoặc khi checkpoint quá bảy ngày ở lần nhận sau. Cập nhật cả hai máy để dùng Nearby control v5.

Trong **Cài đặt**, mục **Dữ liệu truyền dở dang** cho kiểm tra số phiên, số tệp và tổng kích thước tệp cùng metadata checkpoint trong thư mục nhận đang chọn. Nút xóa có hộp xác nhận. Sau khi dọn, các phiên đó sẽ truyền lại từ đầu nếu thử lại. Engine giữ khóa đích khi thống kê hoặc xóa. Kiểm thử đã xác nhận khóa của receiver chặn thao tác dọn, cleanup có thể chạy lại, các tệp đã nhận và target symlink ngoài checkpoint được giữ nguyên. Kiểm thử GTK với fixture 2 MiB đã kiểm tra thống kê, chọn Giữ lại và xác nhận xóa. Sau xóa, UI báo 0 phiên, 0 tệp, 0 byte và tệp đã nhận vẫn còn.

Kiểm thử hai C ABI cùng mạng bridge đã ngắt giữa chừng, thử lại với cùng ID tác vụ và ID lần truyền mới, dùng lại 1,5 MiB rồi so khớp SHA-256 cuối. Các bài kiểm thử TCP cũng bao phủ checkpoint bị sửa và trường hợp người gửi có khóa khác.

Trang Tác vụ hiển thị tốc độ và thời gian còn lại ước tính khi có dữ liệu truyền mới. Với Nearby LAN/Wi-Fi Direct, tốc độ tính từ byte mới đã được xác nhận và loại phần dùng lại từ checkpoint. Ước tính thời gian dựa trên tốc độ trung bình của lần thử hiện tại. Kiểm thử GTK với tệp 512 MiB đã hiển thị tốc độ và thời gian ước tính trong lúc nhận, hoàn tất đủ byte và khớp SHA-256 với fixture nguồn.

Khi cổng dữ liệu LAN không mở được nhưng kênh điều khiển đã xác thực vẫn hoạt động, app tự chuyển sang croc relay nếu cả hai cho phép. Nếu dùng relay riêng, nhập cùng cấu hình trên hai app. Bật **Chỉ dùng mạng nội bộ** ở một trong hai app để bỏ qua relay. Hai C ABI đã qua kiểm thử khi firewall chặn riêng cổng dữ liệu LAN, relay nằm trong mạng thử nội bộ và tệp cuối khớp SHA-256.

Linux và Android tìm thiết bị trong LAN bằng multicast IPv4 `239.255.255.250:43127`, hoặc bằng BLE. Giao thức, socket, kiểm tra gói, giới hạn tần suất, quản lý peer và hợp nhất LAN/BLE nằm trong `croc-engine/src/discovery`; module `new-app/discovery` đã được gộp vào engine. Android chỉ cung cấp snapshot index/IP qua `DiscoveryNetworks.kt` và giữ `MulticastLock`, tránh việc Go truy cập Netlink trong sandbox Android. Khi không mở được TCP điều khiển tới peer có endpoint BLE, engine dùng GATT cho TLS, xác minh và đồng ý nhận. Nếu LAN không dùng được, engine thử Wi-Fi Direct rồi mới dùng relay theo chính sách cho phép.

Để thiết bị chỉ quét được BLE nhận dữ liệu, trên máy gửi mở **CrocDrop**, vào menu **Tùy chọn CrocDrop**, bật **Chờ thiết bị nhận kết nối** rồi chọn tệp, thư mục hoặc văn bản. Trên máy nhận mở CrocDrop, vào menu của thẻ máy gửi và chọn **Nhận từ thiết bị này**. Thư mục lưu dùng cấu hình trong Cài đặt. Máy nhận chủ động mở TCP hoặc GATT. Hai phía vẫn đối chiếu SAS và người nhận vẫn đồng ý trước khi truyền. Ít nhất máy gửi phải quảng bá được để dùng chiều GATT này. Có thể hủy tác vụ trong lúc chờ.

Luồng nhận chủ động đã truyền tệp 754.321 byte giữa hai C ABI Linux trong mạng container nội bộ, có kiểm tra SAS hai chiều và SHA-256. Engine cũng kiểm thử chọn Wi-Fi Direct với control đảo chiều qua stream mô phỏng GATT. Truyền qua sóng theo chiều này cần kiểm chứng trên hai thiết bị thật.

Test engine dùng provider loopback để kiểm tra route và dữ liệu của luồng Wi-Fi Direct. Lệnh `cd new-app/native/bluez && CROC_TEST_BLUEZ=1 go test -race ./...` kiểm tra đăng ký GATT, bắt đầu quét BLE, giải phóng tài nguyên trên adapter Linux. Công tắc Nearby trên bản release đã được thử với BlueZ thật và thay đổi trạng thái quét theo cả hai chiều. Cần hai thiết bị chạy app để nghiệm thu luồng qua sóng.

Khi BlueZ thông báo radio tắt, adapter bị tháo hoặc daemon đổi owner, các tài nguyên Bluetooth liên quan được đóng và giao diện cập nhật trạng thái khả dụng. Bật lại radio rồi tắt/bật Nearby để đăng ký lại. Kiểm thử hiện bao phủ bộ lọc sự kiện, mô phỏng thông báo mất radio trên GATT đăng ký thật và trạng thái sau đóng tài nguyên. Nghiệm thu chu kỳ radio/hotplug/daemon restart thật còn cần thực hiện.

Nếu hệ điều hành hoặc D-Bus từ chối quyền Bluetooth, app hiển thị trạng thái thiếu quyền và hướng dẫn kiểm tra quyền BlueZ của tài khoản. Sau khi điều chỉnh quyền, tắt/bật Nearby để thử lại.

Hướng dẫn thử tương thích CLI nằm trong [ghi chú engine](../croc-engine/CROC_CHANGES.md).

## Tệp lớn trên Linux

Bài thử LAN với tệp 4 GiB + 17 byte đã hoàn tất trong khoảng 170 giây. Tiến độ ở hai phía đạt đủ 4.294.967.313 byte và SHA-256 trùng nhau. Dữ liệu đánh dấu nằm quanh các mốc 2 GiB và 4 GiB. Go heap lớn nhất qua lấy mẫu là 3.913.792 byte trong lần chạy này. Số đo này thuộc tiến trình thử Go trên máy hiện tại.

Để chạy lại, cần ít nhất 5 GiB trống trong thư mục tạm. Bài thử tạo nguồn sparse, truyền đủ dữ liệu qua TCP/TLS, lưu tệp nhận và hash lại cả hai tệp. Dữ liệu tạm được dọn sau khi chạy.

```sh
cd new-app/croc-engine
CROC_TEST_LARGE=1 go test ./src/engine \
  -run '^TestNearbyLargeFileOverFourGiB$' -count=1 -timeout 10m -v
```

Giới hạn 4.096 entry cũng đã được thử với một thư mục gốc và 4.095 tệp nhỏ có tên Unicode, gồm cả tệp rỗng. Hai phía báo đúng 64.992 byte và kiểm tra lại từng tệp khớp nội dung. Lần chạy đầu mất khoảng 15,4 giây. Lần chạy với race detector mất khoảng 24 giây và xác nhận nguồn vượt 4.096 entry bị từ chối. Văn bản UTF-8 đúng 1 MiB đã qua test truyền và nhận trong bộ nhớ, giữ nguyên nội dung và không tạo thư mục đích.

```sh
cd new-app/croc-engine
CROC_TEST_MANY_FILES=1 go test ./src/engine \
  -run '^TestNearbyMaximumEntryCount$' -count=1 -timeout 5m -v
```

## Wi-Fi Direct và BLE

Bluetooth Classic/RFCOMM đã được loại bỏ theo yêu cầu ngày 26/11/2026. BLE giữ vai trò tìm thiết bị và bootstrap TLS/SAS. Khi LAN không dùng được, croc thử tạo kết nối Wi-Fi Direct trước relay; có thể bật **Ưu tiên Wi-Fi Direct** trong Cài đặt để chọn P2P trước LAN; LocalOnly chặn relay. Android dùng WifiP2pManager để thương lượng nhóm với NetworkManager trên Linux; Android có group-owner intent 15, nhóm không lưu lâu dài. Hai bên đồng bộ bước chuẩn bị trước khi kích hoạt để tránh hộp thoại/yêu cầu kết nối đến quá sớm. Hai bên thử lại tối đa một lần sau lỗi thương lượng nhóm đã đồng bộ; lỗi xác thực và lỗi control không được thử lại. Profile P2P tạm thời không thay tuyến mặc định/DNS và được dọn sau phiên. Nếu nhiều peer trùng tên trong trường hợp Android che MAC, app từ chối chọn thay vì đoán; phiên TLS vẫn phải khớp khóa đã xác minh.

Harness `bridge/android_integration_linux_test.go` và `integration_test/wifi_direct_test.dart` kiểm tra nhóm Wi-Fi Direct thật qua control GATT mặc định hoặc TCP với `CROC_TEST_CONTROL=tcp`, hai chiều, route, SHA-256, tệp/thư mục rỗng. Không dùng LAN cùng router làm bằng chứng P2P. Hai chiều Linux↔Android đã đạt với control TCP, dữ liệu P2P 65.553 byte mỗi chiều và SHA-256 khớp. GATT từng qua một lượt nhưng các lượt lặp mới gặp ATT 0x0e trên OPPO/BlueZ; chưa nghiệm thu ổn định đường này. Xem tài liệu trạng thái để biết giới hạn. Linux↔Linux P2P chưa có group-owner provider.

## Android và streaming LAN

Build bằng `new-app/scripts/build-android.sh` (arm64 mặc định, Android SDK/NDK 28.2.13676358). Đặt `CROC_BUILD_MODE=release` để tạo APK phát hành, yêu cầu cấu hình khóa ký release qua `CROC_ANDROID_KEYSTORE`, `CROC_ANDROID_STORE_PASSWORD`, `CROC_ANDROID_KEY_ALIAS`, `CROC_ANDROID_KEY_PASSWORD` hoặc `android/key.properties` (không đưa vào Git). Khi kiểm thử cục bộ với khóa debug, phải chọn rõ `CROC_ALLOW_DEBUG_SIGNING=1`; APK này không được dùng để phát hành. Script kiểm tra DT_NEEDED/SONAME để thư viện Go/JNI hoạt động sau khi rời máy build.

Android dùng SAF để chọn tệp/thư mục, nhận vào vùng riêng của app và xuất qua nút **Xuất tệp đã nhận** trong lịch sử. Việc chọn nội dung tạo bản staging trên đĩa, nên cần đủ dung lượng cho bản sao. Danh tính được mã hóa bằng Android Keystore. Truyền nền dùng foreground service và thông báo dừng.

Trong **Streaming**, chọn peer có khả năng media và đang cùng LAN. Hai bên xác minh SAS, bên xem chấp nhận phiên; bên chia sẻ cấp quyền màn hình của hệ điều hành. Video H.264 720p/30 dùng croc QUIC DATAGRAM có pin TLS và session binding; không có media qua TCP relay, âm thanh hoặc điều khiển đầu vào. Cần các codec GStreamer x264/h264parse/libav trên Linux. Wayland dùng ScreenCast portal/PipeWire, X11 dùng ximagesrc sau hộp đồng ý.

Trên Windows, danh tính thiết bị được bảo vệ bằng DPAPI (`keyring_windows.go`), BLE/Wi-Fi Direct dùng `croc_ble_winrt.dll` + Native WLAN API, và chia sẻ màn hình dùng DXGI Desktop Duplication + Media Foundation H.264 + Win32 `SendInput`. Xem tài liệu trạng thái để phân biệt chức năng đã qua máy thật và các tiêu chí còn phải đo.

### Kiểm thử trên máy Android đang cắm USB

Đặt `CROC_ANDROID_FIXTURE=1` trong môi trường build/chạy Flutter integration tests để dùng package `com.tuanngthuet.croc_nearby_app.fixture`. Fixture có quyền và dữ liệu riêng, không thay thế app chính. Dùng `flutter test --no-uninstall` để giữ fixture và quyền đã cấp giữa các lượt; mặc định Flutter test gỡ package khi kết thúc. Tạm đóng Nearby của app chính khi thử radio để tránh hai app cùng quảng bá service giống nhau. `--dart-define=CROC_TEST_P2P_ROUNDS=2` cùng biến môi trường `CROC_TEST_P2P_ROUNDS=2` của peer Go chạy hai lượt hai chiều, với engine/thư mục nhận mới mỗi lượt.

`integration_test/native_media_pair_test.dart` kiểm tra capture thật và native texture hai chiều. Thời gian soak đặt bằng `CROC_MEDIA_SOAK_SECONDS`; lượt nghiệm thu hiện tại là 600 giây theo yêu cầu chủ dự án. Đặt `CROC_MEDIA_FORWARD_ONLY=true` cho lượt dài Linux→Android đã kiểm tra chiều ngược ở lượt ngắn. Fixture có chuyển động, ghi JSONL theo giây về frame, trạng thái UDP, RSS và CPU; mất tiến triển giải mã hoặc phiên kết thúc sớm làm bài thất bại. Đây là số liệu của bản debug dùng fixture, không phải benchmark release hay phép đo glass-to-glass.

`integration_test/android_background_test.dart` cùng `tests/mobile_peer.py --android-bytes 67108864` kiểm tra nút Back đưa tác vụ xuống nền khi đang truyền 64 MiB, foreground service và hash phía nhận. `integration_test/android_files_test.dart` kiểm tra SAF và Activity recreation. Chỉ sử dụng thư mục fixture do bài tạo, không chọn dữ liệu cá nhân để thử.

Các fixture cũ từng dùng cấu hình P2P mặc định có thể để lại nhóm Android persistent. Trước khi đánh giá lại bản dùng `enablePersistentMode(false)`, chỉ quên các nhóm đã xác nhận do fixture tạo trong Wi-Fi Direct Settings. Không xóa nhóm hoặc cấu hình Wi-Fi khác. Native provider không sử dụng API ẩn hay quyền hệ thống để xóa nhóm persistent. Khi chẩn đoán BLE trên Linux có thể đặt `CROC_DEBUG_GATT=1` để ghi lỗi probe; không ghi token metadata.

## Streaming và điều khiển

Cập nhật cả hai đầu để dùng `screen-quic-datagram-v2`. Máy gửi bật **Cho phép thiết bị kia điều khiển**; máy nhận bật biểu tượng chuột trong player. Android cần bật **Điều khiển Croc** ở Trợ năng rồi quay lại app cho phép. Linux Wayland cần quyền RemoteDesktop của portal; X11 cần XTest. Video mặc định 8 Mbps/30 fps, cạnh ngắn tối đa 1080; core tự điều chỉnh bitrate theo mạng. Player giữ tỉ lệ, fullscreen có thể có viền đen. Dừng chia sẻ giữ phiên thiết bị để gửi file hoặc chia sẻ lại.

Tham khảo [AirHand](https://github.com/sqlpxc/airhand) (MIT) cho encoder, flow và input; mọi transport vẫn trong Croc. Trạng thái kiểm thử phần cứng và giới hạn xem [IMPLEMENTATION_STATUS.md](../../docs/IMPLEMENTATION_STATUS.md).

Khi điều khiển từ điện thoại, vùng video là touchpad: kéo một ngón rê con trỏ, tap một ngón click trái, tap hai ngón click phải, kéo hai ngón cuộn, pinch phóng hình xem 1–4×, giữ 450 ms rồi kéo để drag. Nút bàn phím mở IME của hệ điều hành và gửi trực tiếp từng lần nhập/sửa ký tự, gồm dấu tiếng Việt, emoji, Backspace và Enter. PC dùng bàn phím vật lý khi vùng video đang có focus. Tất cả thao tác vẫn đi qua reliable stream của Croc media connection.

## Phát hành Android và Linux

Chạy workflow **Prepare Release** với tag dạng `v1.0.2`. Workflow đóng dấu phiên bản app, dùng đúng commit để build, tạo tag có chú thích và draft release; Linux + Android là mặc định, Windows là tùy chọn. Chỉ xuất bản draft sau khi kiểm tra artifact, chữ ký APK và `SHA256SUMS.txt`.

Android dùng một khóa release cố định trong GitHub Secrets (`ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD`). Luôn giữ bản sao riêng của keystore và mật khẩu để ký các bản cập nhật. Không tạo lại khóa giữa các release. Bản debug đã cài có chữ ký khác nên không thể cập nhật đè bằng APK release; không tự gỡ app hoặc xóa dữ liệu để chuyển chữ ký.

APK phát hành phải qua `verify-android-release.py`: đúng package/version, không debuggable, chữ ký hợp lệ và không dùng chứng thư debug, không nhúng private key service account Firebase. Chữ ký release không bảo đảm Play Protect sẽ không cảnh báo. Nếu bị cảnh báo, kiểm tra lý do và dùng hướng dẫn chính thức của Google: https://developers.google.com/android/play-protect/warning-dev-guidance . Không yêu cầu người dùng tắt Play Protect.

Gói Linux chứa `run-croc`, `install.sh`, runtime GTK/GStreamer/H.264 và phụ thuộc, README về nền tảng hỗ trợ và tiện ích Wi-Fi Direct. Không cần cài riêng GTK/codec trên desktop Linux x64 có glibc >= 2.35; driver GPU, X11/Wayland, D-Bus và dịch vụ tích hợp BlueZ/NetworkManager/portal vẫn thuộc hệ điều hành. Installer cài vào tài khoản hiện tại, giữ bản cài trước và runtime media khi cập nhật.
