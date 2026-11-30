#pragma once
#include <stdint.h>

#ifdef _WIN32
#ifdef CROC_BLE_WINRT_EXPORTS
#define CROC_BLE_API __declspec(dllexport)
#else
#define CROC_BLE_API __declspec(dllimport)
#endif
#else
#define CROC_BLE_API
#endif

#ifdef __cplusplus
extern "C" {
#endif

typedef void (*CrocWinBLEScanCallback)(
    uint64_t bt_addr,
    int addr_type,
    const uint8_t* service_data,
    int service_data_len,
    const char* local_name,
    void* user_data);

// Return 1 if accepted, 0 if rejected/backpressured.
typedef int (*CrocWinBLERxCallback)(
    const char* peer_id,
    const uint8_t* data,
    int data_len,
    uint16_t max_pdu,
    void* user_data);

// Return number of bytes written to out_buf (<= out_cap), or <= 0 on failure.
typedef int (*CrocWinBLETxCallback)(
    const char* peer_id,
    uint8_t* out_buf,
    int out_cap,
    void* user_data);

// Writes one of: "available", "scan_only", "radio_off", "unsupported", "unavailable".
CROC_BLE_API int CrocWinBLEProbe(char* out_status, int out_cap);

CROC_BLE_API int CrocWinBLEStartScan(CrocWinBLEScanCallback cb, void* user_data);
CROC_BLE_API void CrocWinBLEStopScan(void);

CROC_BLE_API int CrocWinBLEStartServer(
    const uint8_t* service_data,
    int service_data_len,
    const char* metadata_json,
    CrocWinBLERxCallback rx_cb,
    CrocWinBLETxCallback tx_cb,
    void* user_data);
CROC_BLE_API void CrocWinBLEStopServer(void);

CROC_BLE_API void* CrocWinBLEDial(
    uint64_t bt_addr,
    int addr_type,
    uint16_t* out_mtu,
    char* out_err,
    int err_cap);
CROC_BLE_API int CrocWinBLEWriteRX(void* client, const uint8_t* data, int len);
CROC_BLE_API int CrocWinBLEReadTX(void* client, uint8_t* out_buf, int out_cap, int* out_len);
CROC_BLE_API void CrocWinBLECloseClient(void* client);

// Windows Wi-Fi Direct Legacy AP (Group Owner) exports.
// Probe writes "available", "unsupported", or "unavailable".
CROC_BLE_API int CrocWinWFDProbeHost(char* out_status, int out_cap);
CROC_BLE_API int CrocWinWFDStartLegacyAP(const char* ssid, const char* passphrase);
CROC_BLE_API void CrocWinWFDStopLegacyAP(void);

#ifdef __cplusplus
}
#endif
