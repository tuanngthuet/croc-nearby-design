#define CROC_BLE_WINRT_EXPORTS
#include "croc_ble_winrt.h"

#include <windows.h>
#include <winrt/Windows.Devices.Bluetooth.Advertisement.h>
#include <winrt/Windows.Devices.Bluetooth.GenericAttributeProfile.h>
#include <winrt/Windows.Devices.Bluetooth.h>
#include <winrt/Windows.Devices.Enumeration.h>
#include <winrt/Windows.Devices.Radios.h>
#include <winrt/Windows.Foundation.Collections.h>
#include <winrt/Windows.Foundation.h>
#include <winrt/Windows.Storage.Streams.h>

#include <algorithm>
#include <atomic>
#include <chrono>
#include <cstdio>
#include <cstring>
#include <memory>
#include <mutex>
#include <string>
#include <thread>
#include <vector>

using namespace winrt;
using namespace Windows::Devices::Bluetooth;
using namespace Windows::Devices::Bluetooth::Advertisement;
using namespace Windows::Devices::Bluetooth::GenericAttributeProfile;
using namespace Windows::Devices::Enumeration;
using namespace Windows::Devices::Radios;
using namespace Windows::Foundation;
using namespace Windows::Storage::Streams;

namespace {

// Private Croc GATT service and characteristic UUIDs (matching native/bluez and Android).
// Service: c0de0001-7b4a-48f9-9c2d-8f0a4b1e0101
constexpr guid kServiceUuid{0xc0de0001, 0x7b4a, 0x48f9, {0x9c, 0x2d, 0x8f, 0x0a, 0x4b, 0x1e, 0x01, 0x01}};
// META:    c0de0011-7b4a-48f9-9c2d-8f0a4b1e0101
constexpr guid kMetaUuid{0xc0de0011, 0x7b4a, 0x48f9, {0x9c, 0x2d, 0x8f, 0x0a, 0x4b, 0x1e, 0x01, 0x01}};
// RX:      c0de0012-7b4a-48f9-9c2d-8f0a4b1e0101
constexpr guid kRxUuid{0xc0de0012, 0x7b4a, 0x48f9, {0x9c, 0x2d, 0x8f, 0x0a, 0x4b, 0x1e, 0x01, 0x01}};
// TX:      c0de0013-7b4a-48f9-9c2d-8f0a4b1e0101
constexpr guid kTxUuid{0xc0de0013, 0x7b4a, 0x48f9, {0x9c, 0x2d, 0x8f, 0x0a, 0x4b, 0x1e, 0x01, 0x01}};

// 128-bit UUID in Bluetooth LE little-endian wire order for Service Data AD type 0x21.
constexpr uint8_t kServiceUuidLE[16] = {
    0x01, 0x01, 0x1e, 0x4b, 0x0a, 0x8f, 0x2d, 0x9c,
    0xf9, 0x48, 0x4a, 0x7b, 0x01, 0x00, 0xde, 0xc0};

struct ScopedMTA {
  bool uninit = false;
  ScopedMTA() {
    HRESULT hr = ::CoInitializeEx(nullptr, COINIT_MULTITHREADED);
    uninit = (hr == S_OK || hr == S_FALSE);
  }
  ~ScopedMTA() {
    if (uninit) ::CoUninitialize();
  }
};

void EnsureWinRT() {
  static std::once_flag once;
  std::call_once(once, []() {
    try {
      init_apartment(apartment_type::multi_threaded);
    } catch (...) {
    }
  });
}

int CopyStatus(const char* value, char* out, int cap) {
  if (!out || cap <= 0) return 0;
  size_t len = std::strlen(value);
  if (len >= static_cast<size_t>(cap)) len = static_cast<size_t>(cap - 1);
  std::memcpy(out, value, len);
  out[len] = '\0';
  return static_cast<int>(len);
}

std::string WideToUtf8(hstring const& ws) {
  if (ws.empty()) return "";
  int needed = ::WideCharToMultiByte(CP_UTF8, 0, ws.c_str(), static_cast<int>(ws.size()), nullptr, 0, nullptr, nullptr);
  if (needed <= 0) return "";
  std::string out(static_cast<size_t>(needed), '\0');
  ::WideCharToMultiByte(CP_UTF8, 0, ws.c_str(), static_cast<int>(ws.size()), out.data(), needed, nullptr, nullptr);
  return out;
}

IBuffer BufferFromBytes(const uint8_t* data, size_t len) {
  DataWriter writer;
  if (len > 0 && data != nullptr) {
    writer.WriteBytes(array_view<const uint8_t>(data, data + len));
  }
  return writer.DetachBuffer();
}

std::vector<uint8_t> BytesFromBuffer(IBuffer const& buf) {
  std::vector<uint8_t> out(buf.Length());
  if (!out.empty()) {
    DataReader::FromBuffer(buf).ReadBytes(out);
  }
  return out;
}

struct ScanState {
  std::mutex mu;
  BluetoothLEAdvertisementWatcher watcher{nullptr};
  event_token token{};
  CrocWinBLEScanCallback cb = nullptr;
  void* user_data = nullptr;
};

ScanState& GetScanState() {
  static ScanState state;
  return state;
}

struct ServerState {
  std::mutex mu;
  GattServiceProvider provider{nullptr};
  BluetoothLEAdvertisementPublisher publisher{nullptr};
  GattLocalCharacteristic meta_char{nullptr};
  GattLocalCharacteristic rx_char{nullptr};
  GattLocalCharacteristic tx_char{nullptr};
  event_token meta_token{};
  event_token rx_token{};
  event_token tx_token{};
  std::string metadata_json;
  CrocWinBLERxCallback rx_cb = nullptr;
  CrocWinBLETxCallback tx_cb = nullptr;
  void* user_data = nullptr;
};

ServerState& GetServerState() {
  static ServerState state;
  return state;
}

struct BleClient {
  BluetoothLEDevice device{nullptr};
  GattSession session{nullptr};
  GattDeviceService service{nullptr};
  GattCharacteristic rx{nullptr};
  GattCharacteristic tx{nullptr};
};

}  // namespace

extern "C" {

CROC_BLE_API int CrocWinBLEProbe(char* out_status, int out_cap) {
  EnsureWinRT();
  try {
    auto adapter = BluetoothAdapter::GetDefaultAsync().get();
    if (!adapter) {
      return CopyStatus("unsupported", out_status, out_cap);
    }
    if (!adapter.IsLowEnergySupported()) {
      return CopyStatus("unsupported", out_status, out_cap);
    }
    auto radio = adapter.GetRadioAsync().get();
    if (radio && radio.State() != RadioState::On) {
      return CopyStatus("radio_off", out_status, out_cap);
    }
    if (!adapter.IsPeripheralRoleSupported()) {
      return CopyStatus("scan_only", out_status, out_cap);
    }
    return CopyStatus("available", out_status, out_cap);
  } catch (...) {
    return CopyStatus("unavailable", out_status, out_cap);
  }
}

CROC_BLE_API int CrocWinBLEStartScan(CrocWinBLEScanCallback cb, void* user_data) {
  EnsureWinRT();
  if (!cb) return -1;
  auto& st = GetScanState();
  std::lock_guard<std::mutex> lock(st.mu);
  if (st.watcher) {
    try {
      st.watcher.Stop();
      st.watcher.Received(st.token);
    } catch (...) {
    }
    st.watcher = nullptr;
  }
  try {
    BluetoothLEAdvertisementWatcher watcher;
    watcher.ScanningMode(BluetoothLEScanningMode::Active);
    st.cb = cb;
    st.user_data = user_data;
    st.token = watcher.Received([](BluetoothLEAdvertisementWatcher const&,
                                   BluetoothLEAdvertisementReceivedEventArgs const& args) {
      try {
        auto adv = args.Advertisement();
        auto sections = adv.GetSectionsByType(0x21);  // Service Data - 128-bit UUID
        for (auto const& sec : sections) {
          auto bytes = BytesFromBuffer(sec.Data());
          if (bytes.size() < 16 + 10) continue;
          if (std::memcmp(bytes.data(), kServiceUuidLE, 16) != 0) continue;
          std::string name = WideToUtf8(adv.LocalName());
          auto& state = GetScanState();
          CrocWinBLEScanCallback fn = nullptr;
          void* ctx = nullptr;
          {
            std::lock_guard<std::mutex> g(state.mu);
            fn = state.cb;
            ctx = state.user_data;
          }
          if (fn) {
            fn(args.BluetoothAddress(),
               static_cast<int>(args.BluetoothAddressType()),
               bytes.data() + 16,
               static_cast<int>(bytes.size() - 16), name.c_str(), ctx);
          }
          break;
        }
      } catch (...) {
      }
    });
    watcher.Start();
    st.watcher = watcher;
    return 0;
  } catch (...) {
    return -1;
  }
}

CROC_BLE_API void CrocWinBLEStopScan(void) {
  auto& st = GetScanState();
  std::lock_guard<std::mutex> lock(st.mu);
  if (st.watcher) {
    try {
      st.watcher.Stop();
      st.watcher.Received(st.token);
    } catch (...) {
    }
    st.watcher = nullptr;
  }
  st.cb = nullptr;
  st.user_data = nullptr;
}

CROC_BLE_API int CrocWinBLEStartServer(
    const uint8_t* service_data,
    int service_data_len,
    const char* metadata_json,
    CrocWinBLERxCallback rx_cb,
    CrocWinBLETxCallback tx_cb,
    void* user_data) {
  EnsureWinRT();
  if (!service_data || service_data_len <= 0 || !metadata_json || !rx_cb || !tx_cb) {
    return -1;
  }
  CrocWinBLEStopServer();

  auto& st = GetServerState();
  std::lock_guard<std::mutex> lock(st.mu);
  try {
    auto create_res = GattServiceProvider::CreateAsync(kServiceUuid).get();
    if (create_res.Error() != BluetoothError::Success) {
      return -2;
    }
    auto provider = create_res.ServiceProvider();
    auto service = provider.Service();

    // META characteristic (Read)
    GattLocalCharacteristicParameters meta_params;
    meta_params.CharacteristicProperties(GattCharacteristicProperties::Read);
    meta_params.ReadProtectionLevel(GattProtectionLevel::Plain);
    auto meta_res = service.CreateCharacteristicAsync(kMetaUuid, meta_params).get();
    if (meta_res.Error() != BluetoothError::Success) return -3;
    auto meta_char = meta_res.Characteristic();

    // RX characteristic (Write)
    GattLocalCharacteristicParameters rx_params;
    rx_params.CharacteristicProperties(GattCharacteristicProperties::Write);
    rx_params.WriteProtectionLevel(GattProtectionLevel::Plain);
    auto rx_res = service.CreateCharacteristicAsync(kRxUuid, rx_params).get();
    if (rx_res.Error() != BluetoothError::Success) return -4;
    auto rx_char = rx_res.Characteristic();

    // TX characteristic (Read)
    GattLocalCharacteristicParameters tx_params;
    tx_params.CharacteristicProperties(GattCharacteristicProperties::Read);
    tx_params.ReadProtectionLevel(GattProtectionLevel::Plain);
    auto tx_res = service.CreateCharacteristicAsync(kTxUuid, tx_params).get();
    if (tx_res.Error() != BluetoothError::Success) return -5;
    auto tx_char = tx_res.Characteristic();

    st.metadata_json = metadata_json;
    st.rx_cb = rx_cb;
    st.tx_cb = tx_cb;
    st.user_data = user_data;

    st.meta_token = meta_char.ReadRequested([](GattLocalCharacteristic const&,
                                               GattReadRequestedEventArgs const& args) {
      auto deferral = args.GetDeferral();
      try {
        auto req = args.GetRequestAsync().get();
        if (req) {
          std::string json;
          {
            auto& s = GetServerState();
            std::lock_guard<std::mutex> g(s.mu);
            json = s.metadata_json;
          }
          req.RespondWithValue(BufferFromBytes(
              reinterpret_cast<const uint8_t*>(json.data()), json.size()));
        }
      } catch (...) {
      }
      deferral.Complete();
    });

    st.rx_token = rx_char.WriteRequested([](GattLocalCharacteristic const&,
                                            GattWriteRequestedEventArgs const& args) {
      auto deferral = args.GetDeferral();
      try {
        auto req = args.GetRequestAsync().get();
        if (req) {
          auto bytes = BytesFromBuffer(req.Value());
          std::string peer_id = WideToUtf8(args.Session().DeviceId().Id());
          uint16_t max_pdu = args.Session().MaxPduSize();
          CrocWinBLERxCallback fn = nullptr;
          void* ctx = nullptr;
          {
            auto& s = GetServerState();
            std::lock_guard<std::mutex> g(s.mu);
            fn = s.rx_cb;
            ctx = s.user_data;
          }
          int accepted = fn ? fn(peer_id.c_str(), bytes.data(),
                                 static_cast<int>(bytes.size()), max_pdu, ctx)
                            : 0;
          if (req.Option() == GattWriteOption::WriteWithResponse) {
            if (accepted == 1) {
              req.Respond();
            } else {
              req.RespondWithProtocolError(0x0E);  // Unlikely Error / backpressure
            }
          }
        }
      } catch (...) {
      }
      deferral.Complete();
    });

    st.tx_token = tx_char.ReadRequested([](GattLocalCharacteristic const&,
                                           GattReadRequestedEventArgs const& args) {
      auto deferral = args.GetDeferral();
      try {
        auto req = args.GetRequestAsync().get();
        if (req) {
          std::string peer_id = WideToUtf8(args.Session().DeviceId().Id());
          CrocWinBLETxCallback fn = nullptr;
          void* ctx = nullptr;
          {
            auto& s = GetServerState();
            std::lock_guard<std::mutex> g(s.mu);
            fn = s.tx_cb;
            ctx = s.user_data;
          }
          uint8_t buf[512];
          int n = fn ? fn(peer_id.c_str(), buf, static_cast<int>(sizeof(buf)), ctx) : 0;
          if (n > 0) {
            req.RespondWithValue(BufferFromBytes(buf, static_cast<size_t>(n)));
          } else {
            req.RespondWithProtocolError(0x0E);
          }
        }
      } catch (...) {
      }
      deferral.Complete();
    });

    GattServiceProviderAdvertisingParameters adv_params;
    adv_params.IsDiscoverable(true);
    adv_params.IsConnectable(true);
    // Attach Croc Service Data v1 (10 bytes) directly to the GATT service advertisement.
    // Windows forbids 0x21 (128-bit Service Data) in standalone BluetoothLEAdvertisementPublisher.
    adv_params.ServiceData(BufferFromBytes(service_data, static_cast<size_t>(service_data_len)));
    provider.StartAdvertising(adv_params);

    st.provider = provider;
    st.publisher = nullptr;
    st.meta_char = meta_char;
    st.rx_char = rx_char;
    st.tx_char = tx_char;
    return 0;
  } catch (...) {
    return -6;
  }
}

CROC_BLE_API void CrocWinBLEStopServer(void) {
  auto& st = GetServerState();
  std::lock_guard<std::mutex> lock(st.mu);
  if (st.publisher) {
    try {
      st.publisher.Stop();
    } catch (...) {
    }
    st.publisher = nullptr;
  }
  if (st.provider) {
    try {
      st.provider.StopAdvertising();
    } catch (...) {
    }
    st.provider = nullptr;
  }
  if (st.meta_char) {
    try {
      st.meta_char.ReadRequested(st.meta_token);
    } catch (...) {
    }
    st.meta_char = nullptr;
  }
  if (st.rx_char) {
    try {
      st.rx_char.WriteRequested(st.rx_token);
    } catch (...) {
    }
    st.rx_char = nullptr;
  }
  if (st.tx_char) {
    try {
      st.tx_char.ReadRequested(st.tx_token);
    } catch (...) {
    }
    st.tx_char = nullptr;
  }
  st.rx_cb = nullptr;
  st.tx_cb = nullptr;
  st.user_data = nullptr;
}

static const char* GattStatusName(GattCommunicationStatus st) {
  switch (st) {
    case GattCommunicationStatus::Success: return "Success";
    case GattCommunicationStatus::Unreachable: return "Unreachable";
    case GattCommunicationStatus::ProtocolError: return "ProtocolError";
    case GattCommunicationStatus::AccessDenied: return "AccessDenied";
    default: return "Unknown";
  }
}

CROC_BLE_API void* CrocWinBLEDial(
    uint64_t bt_addr,
    int addr_type,
    uint16_t* out_mtu,
    char* out_err,
    int err_cap) {
  ScopedMTA mta;
  EnsureWinRT();
  auto set_err = [&](const std::string& msg) {
    CopyStatus(msg.c_str(), out_err, err_cap);
  };

  // Pause active BLE scan during connection setup (Windows Bluetooth controllers
  // often reject concurrent active scan + LE connect with null/Unreachable).
  struct WatcherPauser {
    bool resumed = false;
    WatcherPauser() {
      auto& st = GetScanState();
      std::lock_guard<std::mutex> lock(st.mu);
      if (st.watcher &&
          st.watcher.Status() == BluetoothLEAdvertisementWatcherStatus::Started) {
        try {
          st.watcher.Stop();
          resumed = true;
        } catch (...) {
        }
      }
    }
    ~WatcherPauser() {
      if (!resumed) return;
      auto& st = GetScanState();
      std::lock_guard<std::mutex> lock(st.mu);
      if (st.watcher) {
        try {
          st.watcher.Start();
        } catch (...) {
        }
      }
    }
  };
  WatcherPauser pause_scan;
  if (pause_scan.resumed) {
    std::this_thread::sleep_for(std::chrono::milliseconds(150));
  }

  try {
    // Try the observed advertisement address type first (Android uses Random RPA),
    // then fall back to Random / Public / default / DeviceInformation selector.
    BluetoothLEDevice device{nullptr};
    BluetoothAddressType preferred =
        addr_type == 0 ? BluetoothAddressType::Public
        : addr_type == 1 ? BluetoothAddressType::Random
                         : BluetoothAddressType::Unspecified;

    for (int attempt = 0; attempt < 2 && !device; ++attempt) {
      if (attempt > 0) {
        std::this_thread::sleep_for(std::chrono::milliseconds(300));
      }
      if (preferred != BluetoothAddressType::Unspecified) {
        device = BluetoothLEDevice::FromBluetoothAddressAsync(bt_addr, preferred).get();
      }
      if (!device) {
        device = BluetoothLEDevice::FromBluetoothAddressAsync(
            bt_addr, BluetoothAddressType::Random).get();
      }
      if (!device) {
        device = BluetoothLEDevice::FromBluetoothAddressAsync(
            bt_addr, BluetoothAddressType::Public).get();
      }
      if (!device) {
        device = BluetoothLEDevice::FromBluetoothAddressAsync(bt_addr).get();
      }
      if (!device) {
        auto selector = BluetoothLEDevice::GetDeviceSelectorFromBluetoothAddress(bt_addr);
        auto infos = DeviceInformation::FindAllAsync(selector).get();
        if (infos.Size() > 0) {
          device = BluetoothLEDevice::FromIdAsync(infos.GetAt(0).Id()).get();
        }
      }
    }
    if (!device) {
      char buf[160];
      std::snprintf(buf, sizeof(buf),
                    "FromBluetoothAddressAsync returned null (addr=%012llx, type=%d)",
                    static_cast<unsigned long long>(bt_addr), addr_type);
      set_err(buf);
      return nullptr;
    }

    GattSession session{nullptr};
    try {
      session = GattSession::FromDeviceIdAsync(device.BluetoothDeviceId()).get();
      if (session) {
        session.MaintainConnection(true);
      }
    } catch (...) {
    }

    GattDeviceService service{nullptr};
    GattCommunicationStatus last_status = GattCommunicationStatus::Unreachable;
    for (int attempt = 0; attempt < 2 && !service; ++attempt) {
      if (attempt > 0) {
        std::this_thread::sleep_for(std::chrono::milliseconds(350));
      }
      auto services_res = device.GetGattServicesForUuidAsync(
          kServiceUuid, BluetoothCacheMode::Uncached).get();
      last_status = services_res.Status();
      if (last_status == GattCommunicationStatus::Success &&
          services_res.Services().Size() > 0) {
        service = services_res.Services().GetAt(0);
        break;
      }
      // Fallback: enumerate all services uncached and match Croc UUID.
      auto all_res = device.GetGattServicesAsync(BluetoothCacheMode::Uncached).get();
      if (all_res.Status() == GattCommunicationStatus::Success) {
        for (auto const& svc : all_res.Services()) {
          if (svc.Uuid() == kServiceUuid) {
            service = svc;
            last_status = GattCommunicationStatus::Success;
            break;
          }
          svc.Close();
        }
      } else {
        last_status = all_res.Status();
      }
    }
    if (!service) {
      if (session) session.Close();
      device.Close();
      set_err(std::string("GATT service discovery failed: ") + GattStatusName(last_status));
      return nullptr;
    }

    auto rx_res = service.GetCharacteristicsForUuidAsync(
        kRxUuid, BluetoothCacheMode::Uncached).get();
    auto tx_res = service.GetCharacteristicsForUuidAsync(
        kTxUuid, BluetoothCacheMode::Uncached).get();
    if (rx_res.Status() != GattCommunicationStatus::Success ||
        rx_res.Characteristics().Size() == 0 ||
        tx_res.Status() != GattCommunicationStatus::Success ||
        tx_res.Characteristics().Size() == 0) {
      std::string msg = std::string("GATT characteristics failed: rx=") +
                        GattStatusName(rx_res.Status()) + " tx=" +
                        GattStatusName(tx_res.Status());
      service.Close();
      if (session) session.Close();
      device.Close();
      set_err(msg);
      return nullptr;
    }

    if (out_mtu) {
      *out_mtu = session ? session.MaxPduSize() : 23;
    }
    auto* client = new BleClient();
    client->device = device;
    client->session = session;
    client->service = service;
    client->rx = rx_res.Characteristics().GetAt(0);
    client->tx = tx_res.Characteristics().GetAt(0);
    return client;
  } catch (hresult_error const& e) {
    char buf[160];
    std::snprintf(buf, sizeof(buf), "WinRT exception 0x%08x: %s",
                  static_cast<unsigned int>(e.code().value),
                  WideToUtf8(e.message()).c_str());
    set_err(buf);
    return nullptr;
  } catch (...) {
    set_err("unknown WinRT BLE dial exception");
    return nullptr;
  }
}

CROC_BLE_API int CrocWinBLEWriteRX(void* handle, const uint8_t* data, int len) {
  ScopedMTA mta;
  if (!handle || !data || len <= 0) return -1;
  auto* client = static_cast<BleClient*>(handle);
  try {
    auto res = client->rx.WriteValueWithResultAsync(
        BufferFromBytes(data, static_cast<size_t>(len)),
        GattWriteOption::WriteWithResponse).get();
    return res.Status() == GattCommunicationStatus::Success ? 0 : -2;
  } catch (...) {
    return -3;
  }
}

CROC_BLE_API int CrocWinBLEReadTX(void* handle, uint8_t* out_buf, int out_cap, int* out_len) {
  ScopedMTA mta;
  if (!handle || !out_buf || out_cap <= 0 || !out_len) return -1;
  auto* client = static_cast<BleClient*>(handle);
  try {
    auto res = client->tx.ReadValueAsync(BluetoothCacheMode::Uncached).get();
    if (res.Status() != GattCommunicationStatus::Success) return -2;
    auto bytes = BytesFromBuffer(res.Value());
    if (bytes.size() > static_cast<size_t>(out_cap)) return -3;
    if (!bytes.empty()) {
      std::memcpy(out_buf, bytes.data(), bytes.size());
    }
    *out_len = static_cast<int>(bytes.size());
    return 0;
  } catch (...) {
    return -4;
  }
}

CROC_BLE_API void CrocWinBLECloseClient(void* handle) {
  if (!handle) return;
  auto* client = static_cast<BleClient*>(handle);
  try {
    if (client->service) client->service.Close();
    if (client->session) client->session.Close();
    if (client->device) client->device.Close();
  } catch (...) {
  }
  delete client;
}

}  // extern "C"
