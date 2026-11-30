#define CROC_BLE_WINRT_EXPORTS
#include "croc_ble_winrt.h"

#include <windows.h>
#include <winrt/Windows.Devices.WiFiDirect.h>
#include <winrt/Windows.Foundation.h>
#include <winrt/Windows.Security.Credentials.h>

#include <condition_variable>
#include <cstring>
#include <mutex>
#include <string>

using namespace winrt;
using namespace Windows::Devices::WiFiDirect;
using namespace Windows::Security::Credentials;

namespace {

void EnsureWfdWinRT() {
  static std::once_flag once;
  std::call_once(once, []() {
    try {
      init_apartment(apartment_type::multi_threaded);
    } catch (...) {
    }
  });
}

hstring Utf8ToHstring(const char* s) {
  if (!s || !*s) return hstring{};
  int needed = ::MultiByteToWideChar(CP_UTF8, 0, s, -1, nullptr, 0);
  if (needed <= 1) return hstring{};
  std::wstring out(static_cast<size_t>(needed - 1), L'\0');
  ::MultiByteToWideChar(CP_UTF8, 0, s, -1, out.data(), needed - 1);
  return hstring(out);
}

int CopyWfdStatus(const char* value, char* out, int cap) {
  if (!out || cap <= 0) return 0;
  size_t len = std::strlen(value);
  if (len >= static_cast<size_t>(cap)) len = static_cast<size_t>(cap - 1);
  std::memcpy(out, value, len);
  out[len] = '\0';
  return static_cast<int>(len);
}

struct LegacyAPState {
  std::mutex mu;
  std::condition_variable cv;
  WiFiDirectAdvertisementPublisher publisher{nullptr};
  event_token status_token{};
  WiFiDirectAdvertisementPublisherStatus status =
      WiFiDirectAdvertisementPublisherStatus::Created;
};

LegacyAPState& GetLegacyAPState() {
  static LegacyAPState state;
  return state;
}

}  // namespace

extern "C" {

CROC_BLE_API int CrocWinWFDProbeHost(char* out_status, int out_cap) {
  EnsureWfdWinRT();
  try {
    WiFiDirectAdvertisementPublisher pub;
    auto adv = pub.Advertisement();
    auto legacy = adv.LegacySettings();
    (void)legacy;
    return CopyWfdStatus("available", out_status, out_cap);
  } catch (...) {
    return CopyWfdStatus("unsupported", out_status, out_cap);
  }
}

CROC_BLE_API int CrocWinWFDStartLegacyAP(const char* ssid,
                                         const char* passphrase) {
  EnsureWfdWinRT();
  if (!ssid || !passphrase || std::strlen(ssid) == 0 ||
      std::strlen(passphrase) < 8) {
    return -1;
  }
  CrocWinWFDStopLegacyAP();

  auto& st = GetLegacyAPState();
  std::unique_lock<std::mutex> lock(st.mu);
  try {
    WiFiDirectAdvertisementPublisher pub;
    auto adv = pub.Advertisement();
    adv.IsAutonomousGroupOwnerEnabled(true);
    adv.ListenStateDiscoverability(
        WiFiDirectAdvertisementListenStateDiscoverability::Normal);

    auto legacy = adv.LegacySettings();
    legacy.IsEnabled(true);
    legacy.Ssid(Utf8ToHstring(ssid));
    PasswordCredential cred;
    cred.Password(Utf8ToHstring(passphrase));
    legacy.Passphrase(cred);

    st.status = WiFiDirectAdvertisementPublisherStatus::Created;
    st.status_token = pub.StatusChanged(
        [](WiFiDirectAdvertisementPublisher const&,
           WiFiDirectAdvertisementPublisherStatusChangedEventArgs const& args) {
          auto& s = GetLegacyAPState();
          {
            std::lock_guard<std::mutex> g(s.mu);
            s.status = args.Status();
          }
          s.cv.notify_all();
        });

    st.publisher = pub;
    pub.Start();

    st.cv.wait_for(lock, std::chrono::seconds(6), [&]() {
      return st.status == WiFiDirectAdvertisementPublisherStatus::Started ||
             st.status == WiFiDirectAdvertisementPublisherStatus::Aborted;
    });

    if (st.status != WiFiDirectAdvertisementPublisherStatus::Started) {
      try {
        pub.Stop();
        pub.StatusChanged(st.status_token);
      } catch (...) {
      }
      st.publisher = nullptr;
      return -2;
    }
    return 0;
  } catch (...) {
    st.publisher = nullptr;
    return -3;
  }
}

CROC_BLE_API void CrocWinWFDStopLegacyAP(void) {
  auto& st = GetLegacyAPState();
  std::lock_guard<std::mutex> lock(st.mu);
  if (st.publisher) {
    try {
      st.publisher.Stop();
      st.publisher.StatusChanged(st.status_token);
    } catch (...) {
    }
    st.publisher = nullptr;
    st.status = WiFiDirectAdvertisementPublisherStatus::Stopped;
  }
}

}  // extern "C"
