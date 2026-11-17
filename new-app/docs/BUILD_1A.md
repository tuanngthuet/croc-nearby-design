# Hướng dẫn build và kiểm thử Giai đoạn 1 (Tính năng 1 & 2)

## 1. Xử lý 2 thiết lập Windows trên máy hiện tại
1. **Bật Developer Mode (để Flutter tạo symlink cho plugin trên Windows):**
   Mở Run / PowerShell:
   ```powershell
   start ms-settings:developers
   ```
   Bật công tắc **Developer Mode = On**.
2. **Gỡ chặn `go.exe` nếu Windows Smart App Control / Device Guard chặn:**
   - Mở PowerShell (Run as Administrator) trên máy của bạn và chạy:
     ```powershell
     Get-ChildItem -Path "C:\Program Files\Go", "C:\Users\Son\GO" -Recurse -ErrorAction SilentlyContinue | Unblock-File
     ```
   - Hoặc cài Go bằng bộ cài `.msi` chính thức từ https://go.dev/dl/ vào `C:\Program Files\Go`.

## 2. Chạy unit test Go Core (Giai đoạn 1A + 1B + 1C)
```powershell
cd "new-app\core"
go test ./...
```
Các bài test kiểm tra:
- `session`: EventBus sequence, coalescing progress, đảm bảo không mất sự kiện kết thúc (`completed`/`failed`/`cancelled`), idempotent cancel.
- `crocadapter`: Sinh mã CSPRNG, tạo ma trận QR, phân loại mã lỗi.
- `nearby`: Chống path traversal (`SanitizeRelativePath`), bắt tay **TLS 1.3**, dẫn xuất **SAS 6 chữ số** từ TLS exporter, truyền file qua stream + kiểm tra SHA-256 cuối, và policy chọn đường (`lan_direct -> croc_relay -> bluetooth_classic`).

## 3. Build Go shared library (`core.dll` / `libcore.so`)
### Windows
```powershell
cd "new-app\core"
$env:CGO_ENABLED="1"
go build -buildmode=c-shared -o "..\app\build\windows\x64\runner\Debug\core.dll" ./cabi
```

### Linux
```bash
cd new-app/core
CGO_ENABLED=1 go build -buildmode=c-shared -o ../app/build/linux/x64/release/bundle/lib/libcore.so ./cabi
```

### Android (arm64-v8a)
```bash
cd new-app/core
CGO_ENABLED=1 GOOS=android GOARCH=arm64 CC=$ANDROID_NDK_HOME/toolchains/llvm/prebuilt/linux-x86_64/bin/aarch64-linux-android24-clang \
  go build -buildmode=c-shared -o ../app/android/app/src/main/jniLibs/arm64-v8a/libcore.so ./cabi
```

## 4. Phân tích tĩnh và chạy Flutter App
```powershell
cd "new-app\app"
& "C:\Users\Son\Flutter\flutter_windows_3.50.0-stable\flutter\bin\flutter.bat" analyze
& "C:\Users\Son\Flutter\flutter_windows_3.50.0-stable\flutter\bin\flutter.bat" run -d windows
```
