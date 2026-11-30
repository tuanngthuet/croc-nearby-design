#include "flutter_window.h"

#include <flutter/plugin_registrar_windows.h>
#include <flutter/standard_method_codec.h>
#include <knownfolders.h>
#include <shlobj.h>

#include <optional>
#include <string>

#include "flutter/generated_plugin_registrant.h"
#include "utils.h"

namespace {

std::string KnownFolderUtf8(REFKNOWNFOLDERID folder_id) {
  PWSTR raw = nullptr;
  if (FAILED(::SHGetKnownFolderPath(folder_id, 0, nullptr, &raw)) ||
      raw == nullptr) {
    return "";
  }
  std::string utf8 = Utf8FromUtf16(raw);
  ::CoTaskMemFree(raw);
  return utf8;
}

std::string ComputerNameUtf8() {
  wchar_t dns_buffer[256] = {};
  DWORD dns_size = 255;
  if (::GetComputerNameExW(ComputerNamePhysicalDnsHostname, dns_buffer,
                           &dns_size) &&
      dns_size > 0) {
    return Utf8FromUtf16(dns_buffer);
  }
  wchar_t buffer[MAX_COMPUTERNAME_LENGTH + 1];
  DWORD size = MAX_COMPUTERNAME_LENGTH + 1;
  if (!::GetComputerNameW(buffer, &size) || size == 0) {
    return "Windows";
  }
  return Utf8FromUtf16(buffer);
}

}  // namespace

FlutterWindow::FlutterWindow(const flutter::DartProject& project)
    : project_(project) {}

FlutterWindow::~FlutterWindow() {}

bool FlutterWindow::OnCreate() {
  if (!Win32Window::OnCreate()) {
    return false;
  }

  RECT frame = GetClientArea();

  // The size here must match the window dimensions to avoid unnecessary surface
  // creation / destruction in the startup path.
  flutter_controller_ = std::make_unique<flutter::FlutterViewController>(
      frame.right - frame.left, frame.bottom - frame.top, project_);
  // Ensure that basic setup of the controller was successful.
  if (!flutter_controller_->engine() || !flutter_controller_->view()) {
    return false;
  }
  RegisterPlugins(flutter_controller_->engine());
  RegisterNativeChannel();
  SetChildContent(flutter_controller_->view()->GetNativeWindow());

  flutter_controller_->engine()->SetNextFrameCallback([&]() {
    this->Show();
  });

  // Flutter can complete the first frame before the "show window" callback is
  // registered. The following call ensures a frame is pending to ensure the
  // window is shown. It is a no-op if the first frame hasn't completed yet.
  flutter_controller_->ForceRedraw();

  return true;
}

void FlutterWindow::RegisterNativeChannel() {
  auto* registrar =
      flutter::PluginRegistrarManager::GetInstance()
          ->GetRegistrar<flutter::PluginRegistrarWindows>(
              flutter_controller_->engine()->GetRegistrarForPlugin(
                  "CrocNative"));
  media_native_ = std::make_unique<CrocWindowsMediaNative>(
      GetHandle(), registrar ? registrar->texture_registrar() : nullptr);
  native_channel_ =
      std::make_unique<flutter::MethodChannel<flutter::EncodableValue>>(
          flutter_controller_->engine()->messenger(), "croc/native",
          &flutter::StandardMethodCodec::GetInstance());

  native_channel_->SetMethodCallHandler(
      [this](const flutter::MethodCall<flutter::EncodableValue>& call,
             std::unique_ptr<flutter::MethodResult<flutter::EncodableValue>>
                 result) {
        if (media_native_ && media_native_->HandleMethodCall(call, result)) {
          return;
        }
        const std::string& method = call.method_name();
        if (method == "paths") {
          const std::string home = KnownFolderUtf8(FOLDERID_Profile);
          const std::string config = KnownFolderUtf8(FOLDERID_RoamingAppData);
          const std::string local = KnownFolderUtf8(FOLDERID_LocalAppData);
          const std::string downloads = KnownFolderUtf8(FOLDERID_Downloads);
          const std::string cache =
              local.empty() ? "" : (local + "\\croc-nearby\\cache");
          flutter::EncodableMap map;
          map[flutter::EncodableValue("home")] = flutter::EncodableValue(home);
          map[flutter::EncodableValue("config")] =
              flutter::EncodableValue(config.empty() ? home : config);
          map[flutter::EncodableValue("cache")] =
              flutter::EncodableValue(cache.empty() ? home : cache);
          map[flutter::EncodableValue("downloads")] =
              flutter::EncodableValue(downloads.empty() ? home : downloads);
          map[flutter::EncodableValue("device_name")] =
              flutter::EncodableValue(ComputerNameUtf8());
          result->Success(flutter::EncodableValue(map));
          return;
        }
        if (method == "windowFullscreen") {
          const auto* enabled = std::get_if<bool>(call.arguments());
          SetFullscreen(enabled != nullptr && *enabled);
          result->Success();
          return;
        }
        if (method == "savedInboxNotification") {
          HWND hwnd = GetHandle();
          if (hwnd != nullptr && ::GetForegroundWindow() != hwnd) {
            FLASHWINFO flash{};
            flash.cbSize = sizeof(FLASHWINFO);
            flash.hwnd = hwnd;
            flash.dwFlags = FLASHW_TRAY | FLASHW_TIMERNOFG;
            flash.uCount = 3;
            ::FlashWindowEx(&flash);
          }
          result->Success();
          return;
        }
        result->NotImplemented();
      });
}

void FlutterWindow::SetFullscreen(bool enabled) {
  HWND hwnd = GetHandle();
  if (hwnd == nullptr || enabled == is_fullscreen_) {
    return;
  }
  if (enabled) {
    saved_style_ = ::GetWindowLong(hwnd, GWL_STYLE);
    saved_ex_style_ = ::GetWindowLong(hwnd, GWL_EXSTYLE);
    saved_placement_.length = sizeof(WINDOWPLACEMENT);
    ::GetWindowPlacement(hwnd, &saved_placement_);

    MONITORINFO monitor{sizeof(MONITORINFO)};
    if (::GetMonitorInfoW(
            ::MonitorFromWindow(hwnd, MONITOR_DEFAULTTOPRIMARY), &monitor)) {
      ::SetWindowLong(
          hwnd, GWL_STYLE,
          saved_style_ & ~(WS_CAPTION | WS_THICKFRAME | WS_MINIMIZEBOX |
                           WS_MAXIMIZEBOX | WS_SYSMENU));
      ::SetWindowLong(
          hwnd, GWL_EXSTYLE,
          saved_ex_style_ &
              ~(WS_EX_DLGMODALFRAME | WS_EX_WINDOWEDGE | WS_EX_CLIENTEDGE |
                WS_EX_STATICEDGE));
      ::SetWindowPos(hwnd, HWND_TOP, monitor.rcMonitor.left,
                     monitor.rcMonitor.top,
                     monitor.rcMonitor.right - monitor.rcMonitor.left,
                     monitor.rcMonitor.bottom - monitor.rcMonitor.top,
                     SWP_NOOWNERZORDER | SWP_FRAMECHANGED);
      is_fullscreen_ = true;
    }
  } else {
    ::SetWindowLong(hwnd, GWL_STYLE, saved_style_);
    ::SetWindowLong(hwnd, GWL_EXSTYLE, saved_ex_style_);
    ::SetWindowPlacement(hwnd, &saved_placement_);
    ::SetWindowPos(hwnd, nullptr, 0, 0, 0, 0,
                   SWP_NOMOVE | SWP_NOSIZE | SWP_NOZORDER |
                       SWP_NOOWNERZORDER | SWP_FRAMECHANGED);
    is_fullscreen_ = false;
  }
}

void FlutterWindow::OnDestroy() {
  media_native_.reset();
  native_channel_.reset();
  if (flutter_controller_) {
    flutter_controller_ = nullptr;
  }

  Win32Window::OnDestroy();
}

LRESULT
FlutterWindow::MessageHandler(HWND hwnd, UINT const message,
                              WPARAM const wparam,
                              LPARAM const lparam) noexcept {
  // Give Flutter, including plugins, an opportunity to handle window messages.
  if (flutter_controller_) {
    std::optional<LRESULT> result =
        flutter_controller_->HandleTopLevelWindowProc(hwnd, message, wparam,
                                                      lparam);
    if (result) {
      return *result;
    }
  }

  switch (message) {
    case WM_FONTCHANGE:
      flutter_controller_->engine()->ReloadSystemFonts();
      break;
    case WM_KILLFOCUS:
      if (media_native_) {
        media_native_->ReleaseInput();
      }
      break;
    case WM_ACTIVATE:
      if (LOWORD(wparam) == WA_INACTIVE && media_native_) {
        media_native_->ReleaseInput();
      }
      break;
  }

  return Win32Window::MessageHandler(hwnd, message, wparam, lparam);
}
