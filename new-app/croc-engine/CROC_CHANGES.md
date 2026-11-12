# Thay đổi của croc engine so với upstream

## Kiến trúc hiện hành: Croc TCP cho file, Croc QUIC cho streaming — 28/11/2026

Đính chính các đoạn lịch sử bên dưới: file/text/folder dùng `croc.Client.Send/Receive` và transport TCP gốc. `TransportRelay` là tên enum upstream cho đường TCP, endpoint của app được bind cục bộ trên máy gửi, không phải relay Internet. File không dùng QUIC; lõi từ chối `TransportQUIC` nếu không phải MediaSession. App bridge ép local-only cho Nearby và gửi bằng mã, bỏ cấu hình relay công cộng khỏi UI. LocalNetwork ngăn public endpoint, DNS hostname và Tailcat/DERP preparation.

Streaming đã chuyển trực tiếp vào bản Croc clone: `src/croc/media_transport.go` thêm `Client.OpenMedia`, dùng lại `processMessagePake` và `processMessagePakeConfirm` của Croc, với purpose riêng và capability screen-quic-datagram-v1. Packetizer/reassembly nằm trong `src/croc/media_packet.go`; `src/quictransport` là transport UDP của Croc. QUIC certificate và binding lấy từ khóa phiên PAKE Croc, không dùng TLS/SAS/trust-store Nearby riêng cho streaming. Nearby chỉ nhận consent, trao lời mời và bàn giao socket cho Croc. QUIC vẫn có TLS nội tại bắt buộc của giao thức. Native chỉ capture/encode/decode/render.

Nghiệm thu bản release Linux + OPPO: file 16.777.249 byte hai chiều qua LAN TCP; SHA-256 đầu ra Android b931c41b32acbdf270f4e4d7b705726911ba9290f6cc4a9f48aa88c6e68269a2, đầu ra Linux `Downloads/000-croc-pair-oppo-large (1).bin` khớp 3239d552093e6123639847e78d035345cdb7b574acbeae51d17a93ab17b86835. Capture `croc-tcp-final-file.pcap` và summary cho thấy 17.624.509 byte trên luồng TCP dữ liệu lớn. Hai UI quay về màn hình gửi và giữ kết nối. OPPO → Linux screen capture thực đã hiển thị hình, native Croc media status streaming/receive/quic_udp_lan, 54 frame hiển thị, 61 frame nhận, 79.243 byte tại mẫu quan sát; có drop, chưa phải bài soak 10 phút hay benchmark fps. Ảnh `croc-tcp-quic-media-live2.png`. Chưa nghiệm thu lại chiều capture Linux → OPPO hoặc Wi-Fi Direct trên bản này. Bản file QUIC thử trước đó bị loại theo chỉ dẫn chủ dự án, các log croc-core-file-udp không phải kiến trúc bàn giao.

Race tests src/croc, src/engine, internal/nearby, src/quictransport, src/pakekey đều pass; bridge race tests, local policy regression, Flutter analyze và 24 Flutter tests pass. Linux/Android release build pass và đã cài cập nhật giữ dữ liệu trên OPPO. Windows để sau. Giới hạn Wi-Fi Direct timeout trong các lượt trước vẫn chưa được coi là giải quyết.



Media recovery cập nhật: phát hiện sequence gap yêu cầu keyframe ngay qua feedback, kể cả khi delta frame bị loại trước decoder. Thêm test QUIC thực cho missing-frame → request → IDR recovery và các bộ đếm reassembly/queue/stale. Provider Android giữ Wi-Fi latency/performance lock chỉ trong phiên codec; giải phóng khi stop. Probe metadata BLE tạm dừng trong tác vụ. Android chỉ dừng quét radio khi media LAN đang streaming, giữ quét trong lúc mở control GATT để tránh lỗi ATT trên MediaTek.

## Thay đổi hiện hành ngày 26/11/2026

Classic/RFCOMM đã được gỡ khỏi đường truyền Nearby theo yêu cầu chủ dự án. `internal/nearby/wifi_direct.go` thay giao thức Classic bằng thương lượng nhóm Wi-Fi Direct trên control đã xác thực, bind TCP vào IP P2P, pin chứng chỉ cùng peer và ràng buộc phiên dữ liệu. Thứ tự hiện tại là LAN → Wi-Fi Direct → relay được phép. Bit capability 4 nghỉ dùng; Wi-Fi Direct dùng bit 6 và hello capability riêng. Peer cũ vẫn truyền LAN; không thử gửi dữ liệu RFCOMM.

Linux dùng NetworkManager DBus với profile volatile/bind-activation và never-default/ignore-auto-dns. Android dùng WifiP2pManager và quyền NEARBY_WIFI_DEVICES. Go chỉ nhận mô tả nhóm và IP; nền tảng dọn nhóm khi đóng phiên. TLS bootstrap GATT dùng X25519/P-256 và timeout 45 giây để phù hợp khung ATT 19 byte; TLS dữ liệu và QUIC giữ lựa chọn đường cong mặc định của Go. Không quảng bá rằng bootstrap này có key exchange hậu lượng tử.

Test engine/race cho route P2P loopback đã qua. Test giao thức riêng kiểm tra pin sai chứng chỉ, lỗi tạo nhóm, địa chỉ public và giải phóng nhóm. Kết quả phần cứng cập nhật tại `../../docs/IMPLEMENTATION_STATUS.md`; các đoạn Classic bên dưới ghi lại lịch sử trước khi thay thiết kế, không mô tả đường truyền hiện tại.

## Ghi chép triển khai trước khi đổi transport


Cây nguồn trong thư mục này được lấy trực tiếp từ [schollz/croc](https://github.com/schollz/croc) tại [commit `94009c31`](https://github.com/schollz/croc/commit/94009c31ba1d18e49b16eea73bf3a4b7797feeda). Fork của dự án là [tuanngthuet/croc](https://github.com/tuanngthuet/croc). Repo ứng dụng chứa snapshot này để có thể checkout và build cùng app. `go.mod`, `main.go`, `src/`, `internal/`, `cmd/`, `packaging/`, `scripts/` và `web/` giữ đường dẫn upstream.

## Đã thêm vào engine

| Đường dẫn | Thay đổi |
| --- | --- |
| `internal/enginesession/manager.go` | Lấy phần quản lý một tác vụ truyền đang hoạt động, mã tác vụ, mã lần thử và cancel từ `new-app/core/session/` của nhánh thử nghiệm. Kiểm tra shutdown trong mutex khi cấp tác vụ. |
| `internal/enginesession/events.go`, `events_test.go` | Lấy kiểu sự kiện, hàng đợi tiến độ và các bài test hiện có. Cấp số thứ tự trong mutex để thứ tự phản ánh lúc đưa sự kiện vào hàng đợi giữa các goroutine. |
| `src/engine/` | Public Go API cho gửi tệp, thư mục và văn bản bằng mã croc, nhận vào thư mục đã chọn, đọc sự kiện, xác nhận và hủy tác vụ. |
| `src/croc/croc.go`, `receive_preflight.go`, `progressive_hash.go`, `src/utils/ctx.go` | Cho phép ứng dụng chọn thư mục đích theo phiên và nhận văn bản qua writer. Đọc tệp cần kiểm tra hash từ thư mục đích đã mở. Ứng dụng tự hiển thị mã gửi. |
| `src/croc/client_state.go`, `transfer_progress.go`, `bundle.go`, `src/engine/progress.go` | Tạo sự kiện tiến độ từ byte logic của từng tệp, kể cả tệp trong bundle. Engine lấy giá trị cao nhất theo từng tệp khi croc kết nối lại trong cùng lần thử. |
| `internal/nearby/` | Nền tảng control Nearby trên TLS 1.3, xác nhận SAS hai chiều, so khớp khóa đã pin, kiểm tra token discovery và giới hạn kích thước control frame. |
| `internal/nearby/files.go`, `src/engine/nearby.go` | Nhận và gửi file/thư mục trên phiên LAN đã xác thực. Sau khi người nhận đồng ý, hai bên trao đổi manifest và khối dữ liệu có SHA-256. File đã kiểm tra được đặt vào thư mục đích, thêm hậu tố nếu trùng tên. |
| `internal/nearby/files.go`, `src/engine/nearby.go` | Symlink bên trong thư mục chọn gửi được đếm và báo cho UI qua `transfer.sources_skipped`, với tối đa 32 đường dẫn local chi tiết. Symlink được chọn trực tiếp bị từ chối. Test Linux xác nhận các target bên ngoài thư mục chọn gửi được bỏ qua và tệp thường truyền đúng nội dung. |
| `src/engine/nearby.go` | Tiến độ LAN/Classic cung cấp tốc độ trung bình của byte mới được xác nhận kể từ lúc bắt đầu payload, loại byte dùng lại từ checkpoint. UI suy ra thời gian còn lại từ byte còn thiếu và tốc độ hợp lệ. |
| `internal/nearby/identity.go`, `src/engine/nearby_store.go` | Lưu danh tính thiết bị và danh sách khóa công khai đã tin cậy qua lần mở lại. Linux ưu tiên Secret Service khi có `secret-tool` và dịch vụ hoạt động. Hồ sơ mới có thể dùng tệp quyền `0600` trong thư mục `0700` nếu dịch vụ không khả dụng. |
| `internal/nearby/control.go`, `internal/nearby/files.go` | Nearby thương lượng xác minh theo trust hai phía. Nếu một phía chưa tin cậy, cả hai đối chiếu SAS. Mỗi đề nghị nhận vẫn cần được chấp nhận. Payload văn bản UTF-8 tối đa 1 MiB được giữ trong bộ nhớ sau khi đồng ý nhận. |
| `internal/nearby/checkpoint*.go`, `internal/nearby/files.go` | Nearby control v3 nối lại theo checkpoint của cùng manifest và khóa người gửi. Ghi đồng bộ khối dữ liệu và sidecar trước ACK. Hai phía xác minh hash tiền tố trước khi bỏ qua dữ liệu. Khi thử lại, engine giữ ID tác vụ và cấp ID lần truyền mới. |
| `internal/nearby/partial_storage.go`, `src/engine/nearby_partials.go` | API thống kê và dọn checkpoint theo thư mục nhận. Engine dùng khóa đích chung với phiên nhận, chỉ xóa các bộ checkpoint có tên hash hợp lệ trong vùng private. UI gọi qua `CrocEngineNearbyPartials`, thống kê ngoài UI isolate và yêu cầu xác nhận trước khi xóa. |
| `internal/nearby/route.go`, `src/engine/nearby_relay.go`, `src/croc/croc.go` | Nearby control v4 tách kênh dữ liệu LAN và ràng buộc nó với phiên điều khiển đã xác thực. Nếu thiết lập LAN thất bại và hai phía cho phép, engine trao invitation dùng một lần trên control rồi truyền bằng croc relay. |
| `internal/nearby/classic.go`, `src/engine/nearby_routes.go` | Nearby control v5 thêm đường Bluetooth Classic qua adapter nền tảng. Địa chỉ Classic chỉ trao trong kênh điều khiển đã xác thực. Phiên TLS dữ liệu xác minh cùng khóa và ràng buộc với phiên điều khiển. Sau lỗi relay, chỉ thử Classic khi cả hai xác nhận lỗi xảy ra trước khi thiết lập đường dữ liệu. |
| `src/engine/nearby.go` | Interface nhận thêm một listener và một hàm mở luồng điều khiển. Engine ưu tiên TCP nếu có endpoint LAN. Nếu bước mở kết nối TCP thất bại, engine có thể mở luồng GATT và chạy cùng TLS/SAS, consent và policy. Lỗi xác thực trên kết nối TCP kết thúc phiên. |
| `src/engine/nearby.go` | `ReceiveNearby` cho phép máy nhận chủ động mở control như TLS client. `NearbySendRequest.AcceptControl` cho phép máy gửi nhận control như TLS server. Hai phía kiểm tra token discovery của nhau, đối chiếu SAS, hỏi consent và dùng chung policy dữ liệu. Adapter cung cấp stream mới và tuân theo context hủy. |
| `CROC_CHANGES.md` | Ghi commit upstream, các phần tái sử dụng và trạng thái tích hợp. |

Nguồn ban đầu của phần quản lý tác vụ và sự kiện là [commit `a02b316` của nhánh thử gửi/nhận qua mã và Nearby](https://github.com/tuanngthuet/croc-nearby-design/commit/a02b316c320ae84f99543a5bc0e223af2a3dc761). CLI và API ứng dụng dùng cùng giao thức gửi bằng mã của upstream.

## Ranh giới với discovery và bridge

`../discovery/` chứa phần UDP announcement và danh sách candidate từ cùng nhánh thử nghiệm. Module hợp nhất quan sát UDP và BLE theo token và hết hạn từng endpoint độc lập. Danh tính và trust thuộc engine.

Interface Go của ứng dụng nằm dưới `src/engine/`. Binding C ABI ở `../bridge/` chuyển lệnh, endpoint discovery và sự kiện qua interface này. Engine xác thực peer, quản lý phiên và kiểm tra nội dung nhận được.

`../native/bluez/` cung cấp adapter GATT và RFCOMM. BLE advertisement chứa UUID dịch vụ. Hai bên đọc tên và token qua characteristic metadata. Khung điều khiển GATT dùng RX write request và TX read request với hàng đợi giới hạn. BlueZ đăng ký profile RFCOMM và giao descriptor qua [Profile API](https://bluez.readthedocs.io/en/latest/profile-api/).

Lần đọc TX hợp lệ giữ kênh điều khiển GATT hoạt động trong khi dữ liệu truyền qua relay hoặc RFCOMM. Adapter giải phóng phiên sau hai phút ngừng liên lạc. Kiểm thử hồi quy bao phủ cả trường hợp tiếp tục polling và trường hợp peer bỏ kết nối.

Khi engine đóng stream sau hủy, từ chối hoặc hoàn tất, adapter giải phóng ngay phiên GATT để nhận lần kết nối tiếp theo. Thao tác đóng lại handle cũ chỉ tác động lên phiên sở hữu handle đó. Listener bỏ qua các kết nối đang chờ đã bị peer đóng.

Adapter giữ hàng đợi TX cuối của tối đa một phiên vừa đóng để client đọc hết kết quả và TLS close trước khi nhận khung kết thúc. Hàng đợi được giải phóng khi đọc xong, hết thời gian ngừng liên lạc, bắt đầu kết nối mới hoặc đóng server. Kiểm thử xác nhận thao tác đóng stream giữ đủ các khung cuối theo đúng thứ tự.

GATT, BLE scan và RFCOMM dùng chung bộ theo dõi sự kiện radio trong `../native/bluez/radio_linux.go`. Tắt adapter, tháo adapter hoặc đổi owner BlueZ làm đóng tài nguyên thuộc radio đó. Bridge cung cấp `CrocEngineNearbyStatus` để UI cập nhật capability từ trạng thái tài nguyên. Người dùng bật radio rồi tắt/bật Nearby để đăng ký lại. Bộ lọc sự kiện và cleanup đã được kiểm thử với thông báo mất radio mô phỏng trên GATT đăng ký thật. Chu kỳ tháo phần cứng hoặc restart daemon thật vẫn cần nghiệm thu.

Các entry point của adapter phân loại `EACCES`, `EPERM` và D-Bus `AccessDenied` thành `permission_denied`, giữ nguyên nguyên nhân gốc. Lỗi xác thực GATT từ peer và lỗi ghép đôi có phân loại riêng. Bridge chuyển trạng thái thiếu quyền lên UI. Bộ nhận diện D-Bus hỗ trợ lỗi dạng giá trị và con trỏ, kể cả khi đã được bọc.

## Kiểm thử gửi bằng mã trên Linux

Từ thư mục gốc của repo, dùng Go 1.27.3 và trình biên dịch C để build thư viện. Bài kiểm tra tương thích chạy relay trên loopback và thử gửi tệp qua C ABI với CLI croc ở cả hai chiều. Có thể thay CLI build từ cây này bằng binary upstream ở commit đã pin.

```sh
(cd new-app/croc-engine && go test -race ./src/engine ./internal/enginesession)
(cd new-app/croc-engine && go build -o /tmp/croc-phase1 .)
(cd new-app/bridge && go build -buildmode=c-shared -o /tmp/libcroc_engine.so .)
python3 new-app/tests/code_compat_linux.py /tmp/croc-phase1 /tmp/libcroc_engine.so
```

## Trạng thái kiểm thử Linux

- Flutter gọi API gửi bằng mã qua C ABI. Luồng gửi bằng mã có tiến độ, thử lại trong phiên app, lịch sử metadata và cấu hình relay. Mật khẩu relay hiện được giữ trong RAM.
- Flutter lưu thư mục của lượt nhận thành công vào lịch sử và mở lại vị trí qua `xdg-open` sau restart. Kiểm thử GTK đã nhận tệp 330.000 byte, xác minh hash, restart app và kiểm tra đối số mở thư mục. Kiểm thử cũng xác nhận xóa lịch sử giữ nguyên tệp nhận và dữ liệu lịch sử cũ vẫn đọc được.
- Luồng LAN đã có kiểm thử ứng dụng với tệp và văn bản, cùng kiểm thử nối lại qua hai C ABI sau gián đoạn. Luồng tự chuyển LAN → croc relay đã được thử với cổng dữ liệu LAN bị từ chối.
- `src/engine/nearby_large_test.go` đã truyền tệp 4 GiB + 17 byte qua LAN/TLS trên Linux. Tiến độ 64-bit ở hai phía đạt đủ 4.294.967.313 byte, SHA-256 nguồn và đích trùng nhau. Thời gian 169,75 giây, sampled peak Go heap 3.913.792 byte. Bật bằng `CROC_TEST_LARGE=1`. Bài thử cần ít nhất 5 GiB dung lượng tạm.
- `src/engine/nearby_many_files_test.go` kiểm tra giới hạn 4.096 entry bằng một thư mục và 4.095 tệp, có tên Unicode và tệp rỗng. Lần truyền đã qua với 64.992 byte, kiểm tra lại toàn bộ nội dung tệp. Bật bằng `CROC_TEST_MANY_FILES=1`. Bài thử văn bản trong `nearby_test.go` bao phủ UTF-8 đúng 1 MiB và xác nhận nhận trong bộ nhớ.
- Test engine chuyển đúng dữ liệu qua provider Classic loopback với cả kênh điều khiển TCP và luồng mô phỏng GATT. Adapter thật đã quét BLE, đăng ký GATT và đăng ký RFCOMM. Còn cần kiểm thử phát hiện, bootstrap và truyền file qua sóng giữa hai thiết bị chạy app.
- App Linux có luồng máy gửi chờ kết nối trên listener Nearby sẵn có, còn máy nhận chọn máy gửi từ discovery rồi chủ động mở TCP hoặc GATT. C ABI cung cấp `CrocEngineReceiveNearby` và tùy chọn `wait_for_peer` cho gửi. Hai C ABI trong container Linux đã truyền tệp 754.321 byte qua TCP theo chiều này, có đối chiếu SAS và so khớp SHA-256. Engine cũng qua test trên stream mô phỏng GATT với dữ liệu Classic loopback. Luồng đảo vai trò qua sóng vẫn cần kiểm chứng với hai thiết bị thật.
- `../bridge/bluetooth_integration_linux_test.go` cung cấp harness hai máy cho cả hai chiều mở GATT và dữ liệu RFCOMM thật. Bài thử yêu cầu đối chiếu SAS thủ công, kiểm tra route Classic, tổng byte, SHA-256, tệp rỗng và thư mục rỗng. Binary đã build được. Mặc định bài thử được bỏ qua, chưa có kết quả truyền qua sóng từ hai máy. Hướng dẫn chạy nằm trong `../app/README.md`.

Khi cập nhật cây nguồn, ghi commit upstream mới và cập nhật bảng này theo các tệp đã thêm hoặc sửa. Kiểm tra tương thích CLI và đường truyền trước khi đổi mốc.
