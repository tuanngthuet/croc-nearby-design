#!/usr/bin/env bash
set -euo pipefail
app_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
python3 "$app_root/scripts/embed-firebase.py"
sdk_root="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-$HOME/Android/Sdk}}"
ndk_root="${ANDROID_NDK_HOME:-$sdk_root/ndk/28.2.13676358}"
abi="${CROC_ANDROID_ABI:-arm64-v8a}"
build_mode="${CROC_BUILD_MODE:-debug}"
case "$build_mode" in debug|release) ;; *) echo "CROC_BUILD_MODE must be debug or release" >&2; exit 1;; esac
case "$abi" in
  arm64-v8a) go_arch=arm64; flutter_arch=arm64; compiler=aarch64-linux-android29-clang ;;
  x86_64) go_arch=amd64; flutter_arch=x64; compiler=x86_64-linux-android29-clang ;;
  *) echo "Supported ABIs: arm64-v8a, x86_64" >&2; exit 1 ;;
esac
destination="$app_root/app/android/app/src/main/jniLibs/$abi"
mkdir -p "$destination"
(
  cd "$app_root/bridge"
  CGO_ENABLED=1 GOOS=android GOARCH="$go_arch" \
    CC="$ndk_root/toolchains/llvm/prebuilt/linux-x86_64/bin/$compiler" \
    go build -trimpath -buildmode=c-shared \
      -ldflags='-extldflags=-Wl,-soname,libcroc_engine.so' \
      -o "$destination/libcroc_engine.so" .
)
(
  cd "$app_root/app"
  flutter pub get --enforce-lockfile
  flutter build apk "--$build_mode" --target-platform "android-$flutter_arch" --android-skip-build-dependency-validation
)
python3 "$app_root/scripts/verify-android.py" "$app_root/app/build/app/outputs/flutter-apk/app-$build_mode.apk"
