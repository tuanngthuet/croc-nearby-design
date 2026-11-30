#include "media_native.h"

#include <codecapi.h>
#include <d3d11.h>
#include <dxgi1_2.h>
#include <mfapi.h>
#include <mferror.h>
#include <mfidl.h>
#include <mftransform.h>
#include <wmcodecdsp.h>
#include <wrl/client.h>

#include <algorithm>
#include <atomic>
#include <chrono>
#include <cstdio>
#include <cstring>
#include <mutex>
#include <string>
#include <thread>
#include <vector>

#include "../../../native/remote-control/windows_input.h"

using Microsoft::WRL::ComPtr;

namespace {

// Clamp dimensions to Croc's screen-v2 profile (short <= 1080, long <= 2560, even).
void ComputeEncodedSize(int src_w, int src_h, int& out_w, int& out_h) {
  if (src_w < 2) src_w = 2;
  if (src_h < 2) src_h = 2;
  const int max_short = 1080;
  const int max_long = 2560;
  double scale = 1.0;
  const int short_side = std::min(src_w, src_h);
  const int long_side = std::max(src_w, src_h);
  if (short_side > max_short) {
    scale = std::min(scale, static_cast<double>(max_short) / short_side);
  }
  if (long_side > max_long) {
    scale = std::min(scale, static_cast<double>(max_long) / long_side);
  }
  out_w = std::max(16, static_cast<int>(src_w * scale) & ~1);
  out_h = std::max(16, static_cast<int>(src_h * scale) & ~1);
}

inline uint8_t ClampByte(int v) {
  return static_cast<uint8_t>(v < 0 ? 0 : (v > 255 ? 255 : v));
}

// Convert BGRA (with optional nearest-neighbor scaling) to NV12 (BT.601).
void BgraToNv12(const uint8_t* src, int src_w, int src_h, int src_pitch,
                uint8_t* dst_nv12, int dst_w, int dst_h) {
  uint8_t* y_plane = dst_nv12;
  uint8_t* uv_plane = dst_nv12 + dst_w * dst_h;
  for (int y = 0; y < dst_h; ++y) {
    const int sy = (y * src_h) / dst_h;
    const uint8_t* row = src + sy * src_pitch;
    uint8_t* y_row = y_plane + y * dst_w;
    for (int x = 0; x < dst_w; ++x) {
      const int sx = (x * src_w) / dst_w;
      const uint8_t* px = row + sx * 4;
      const int b = px[0], g = px[1], r = px[2];
      y_row[x] = ClampByte(((66 * r + 129 * g + 25 * b + 128) >> 8) + 16);
    }
  }
  for (int y = 0; y < dst_h; y += 2) {
    const int sy = (y * src_h) / dst_h;
    const uint8_t* row = src + sy * src_pitch;
    uint8_t* uv_row = uv_plane + (y / 2) * dst_w;
    for (int x = 0; x < dst_w; x += 2) {
      const int sx = (x * src_w) / dst_w;
      const uint8_t* px = row + sx * 4;
      const int b = px[0], g = px[1], r = px[2];
      uv_row[x] = ClampByte(((-38 * r - 74 * g + 112 * b + 128) >> 8) + 128);
      uv_row[x + 1] = ClampByte(((112 * r - 94 * g - 18 * b + 128) >> 8) + 128);
    }
  }
}

// Convert NV12 (BT.601) to RGBA for Flutter PixelBufferTexture.
void Nv12ToRgba(const uint8_t* nv12, int w, int h, int stride,
                std::vector<uint8_t>& rgba) {
  rgba.resize(static_cast<size_t>(w) * static_cast<size_t>(h) * 4);
  const uint8_t* y_plane = nv12;
  const uint8_t* uv_plane = nv12 + stride * h;
  for (int y = 0; y < h; ++y) {
    const uint8_t* y_row = y_plane + y * stride;
    const uint8_t* uv_row = uv_plane + (y / 2) * stride;
    uint8_t* out = rgba.data() + static_cast<size_t>(y) * w * 4;
    for (int x = 0; x < w; ++x) {
      const int c = static_cast<int>(y_row[x]) - 16;
      const int d = static_cast<int>(uv_row[x & ~1]) - 128;
      const int e = static_cast<int>(uv_row[(x & ~1) + 1]) - 128;
      out[x * 4 + 0] = ClampByte((298 * c + 409 * e + 128) >> 8);
      out[x * 4 + 1] = ClampByte((298 * c - 100 * d - 208 * e + 128) >> 8);
      out[x * 4 + 2] = ClampByte((298 * c + 516 * d + 128) >> 8);
      out[x * 4 + 3] = 255;
    }
  }
}

bool IsAnnexBKeyframe(const uint8_t* data, size_t len) {
  for (size_t i = 0; i + 4 < len; ++i) {
    if (data[i] == 0 && data[i + 1] == 0) {
      size_t off = 0;
      if (data[i + 2] == 1)
        off = i + 3;
      else if (data[i + 2] == 0 && data[i + 3] == 1)
        off = i + 4;
      if (off > 0 && off < len) {
        const uint8_t nal = data[off] & 0x1F;
        if (nal == 5 || nal == 7) return true;
      }
    }
  }
  return false;
}

bool CreateH264EncoderMFT(ComPtr<IMFTransform>& out_mft) {
  MFT_REGISTER_TYPE_INFO out_type{MFMediaType_Video, MFVideoFormat_H264};
  IMFActivate** activates = nullptr;
  UINT32 count = 0;
  // Prefer hardware encoder, fall back to software MFT.
  for (UINT32 flags : {UINT32(MFT_ENUM_FLAG_HARDWARE | MFT_ENUM_FLAG_SORTANDFILTER),
                       UINT32(MFT_ENUM_FLAG_SYNCMFT | MFT_ENUM_FLAG_SORTANDFILTER)}) {
    if (SUCCEEDED(MFTEnumEx(MFT_CATEGORY_VIDEO_ENCODER, flags, nullptr, &out_type,
                            &activates, &count)) &&
        count > 0) {
      HRESULT hr = activates[0]->ActivateObject(IID_PPV_ARGS(&out_mft));
      for (UINT32 i = 0; i < count; ++i) activates[i]->Release();
      CoTaskMemFree(activates);
      activates = nullptr;
      count = 0;
      if (SUCCEEDED(hr) && out_mft) return true;
    }
  }
  return SUCCEEDED(CoCreateInstance(CLSID_CMSH264EncoderMFT, nullptr,
                                    CLSCTX_INPROC_SERVER, IID_PPV_ARGS(&out_mft)));
}

}  // namespace

struct CrocWindowsMediaNative::Impl {
  HWND hwnd = nullptr;
  flutter::TextureRegistrar* registrar = nullptr;
  bool mf_started = false;

  HMODULE library = nullptr;
  bool owns_library = false;
  uint64_t handle = 0;
  int (*push)(uint64_t, void*, int, uint64_t, int) = nullptr;
  int (*read)(uint64_t, void*, int, uint64_t*, int*) = nullptr;
  char* (*status)(uint64_t) = nullptr;
  char* (*poll_input)(uint64_t) = nullptr;
  int (*video_format)(uint64_t, int, int) = nullptr;
  void (*free_string)(char*) = nullptr;
  void (*stop_media)(uint64_t) = nullptr;

  CrocWindowsInput input;
  std::mutex input_mu;
  std::atomic<bool> running{false};
  std::atomic<bool> input_polling{false};
  std::atomic<uint64_t> input_frames{0};
  std::atomic<uint64_t> decoded_frames{0};
  std::atomic<int> video_width{1280};
  std::atomic<int> video_height{720};

  std::mutex error_mu;
  std::string last_error;

  std::mutex pixel_mu;
  std::vector<uint8_t> front_rgba{0, 0, 0, 255};
  std::vector<uint8_t> pending_rgba;
  uint32_t front_w = 1, front_h = 1, pending_w = 1, pending_h = 1;
  FlutterDesktopPixelBuffer pixel_buffer{};
  int64_t texture_id = -1;
  std::unique_ptr<flutter::TextureVariant> texture_variant;

  std::thread media_thread;
  std::thread input_thread;

  Impl(HWND w, flutter::TextureRegistrar* r) : hwnd(w), registrar(r) {
    mf_started = SUCCEEDED(MFStartup(MF_VERSION));
  }

  ~Impl() {
    Stop();
    StopInputThread();
    if (owns_library && library) {
      ::FreeLibrary(library);
      library = nullptr;
    }
    if (mf_started) {
      MFShutdown();
    }
  }

  void SetError(const std::string& msg) {
    std::lock_guard<std::mutex> lock(error_mu);
    last_error = msg;
  }

  bool Attach(uint64_t h) {
    handle = h;
    if (library) return true;
    library = ::GetModuleHandleW(L"croc_engine.dll");
    if (!library) {
      library = ::LoadLibraryW(L"croc_engine.dll");
      owns_library = (library != nullptr);
    }
    if (!library) return false;
    push = reinterpret_cast<decltype(push)>(::GetProcAddress(library, "CrocEnginePushMedia"));
    read = reinterpret_cast<decltype(read)>(::GetProcAddress(library, "CrocEngineReadMedia"));
    status = reinterpret_cast<decltype(status)>(::GetProcAddress(library, "CrocEngineMediaStatus"));
    poll_input = reinterpret_cast<decltype(poll_input)>(::GetProcAddress(library, "CrocEnginePollRemoteInput"));
    video_format = reinterpret_cast<decltype(video_format)>(::GetProcAddress(library, "CrocEngineMediaVideoFormat"));
    free_string = reinterpret_cast<decltype(free_string)>(::GetProcAddress(library, "CrocEngineFreeString"));
    stop_media = reinterpret_cast<decltype(stop_media)>(::GetProcAddress(library, "CrocEngineMediaStop"));
    return push && read && status && free_string && stop_media;
  }

  void StartInputThread() {
    if (input_polling.exchange(true)) return;
    input_thread = std::thread([this]() {
      bool injected = false;
      while (input_polling.load()) {
        if (poll_input && status && free_string && input.enabled && handle != 0) {
          char* st = status(handle);
          bool active = st && std::strstr(st, "\"control_allowed\":true") &&
                        std::strstr(st, "\"direction\":\"send\"");
          if (st) free_string(st);
          if (!active) {
            if (injected) {
              std::lock_guard<std::mutex> lock(input_mu);
              input.release();
              injected = false;
            }
          } else {
            char* raw = poll_input(handle);
            if (raw) {
              {
                std::lock_guard<std::mutex> lock(input_mu);
                input.injectJson(raw);
              }
              injected = true;
              free_string(raw);
            }
          }
        }
        std::this_thread::sleep_for(std::chrono::milliseconds(8));
      }
      if (injected) {
        std::lock_guard<std::mutex> lock(input_mu);
        input.release();
      }
    });
  }

  void StopInputThread() {
    input_polling.store(false);
    if (input_thread.joinable()) input_thread.join();
    std::lock_guard<std::mutex> lock(input_mu);
    input.release();
  }

  void ReleaseHeldInput() {
    std::lock_guard<std::mutex> lock(input_mu);
    input.release();
  }

  void Stop() {
    running.store(false);
    {
      std::lock_guard<std::mutex> lock(input_mu);
      input.release();
      input.enabled = false;
    }
    if (media_thread.joinable()) media_thread.join();
    if (texture_id >= 0 && registrar) {
      registrar->UnregisterTexture(texture_id);
      texture_id = -1;
    }
    texture_variant.reset();
  }

  bool Probe(std::string& reason) {
    if (!mf_started) {
      reason = "Media Foundation không khả dụng trên hệ thống này";
      return false;
    }
    ComPtr<IMFTransform> enc;
    if (!CreateH264EncoderMFT(enc)) {
      reason = "Thiếu bộ mã hóa Media Foundation H.264";
      return false;
    }
    ComPtr<IMFTransform> dec;
    if (FAILED(CoCreateInstance(CLSID_CMSH264DecoderMFT, nullptr,
                                CLSCTX_INPROC_SERVER, IID_PPV_ARGS(&dec)))) {
      reason = "Thiếu bộ giải mã Media Foundation H.264";
      return false;
    }
    reason.clear();
    return true;
  }

  bool EngineLive(int* out_bitrate, bool* out_keyframe) {
    if (!status || !free_string || handle == 0) return false;
    char* raw = status(handle);
    if (!raw) return false;
    bool live = (std::strstr(raw, "\"state\":\"off\"") == nullptr);
    if (out_bitrate) {
      const char* p = std::strstr(raw, "\"target_bitrate\":");
      int br = 8000000;
      if (p) br = static_cast<int>(std::strtol(p + 17, nullptr, 10));
      if (br <= 0) br = 8000000;
      *out_bitrate = std::max(1000000, std::min(20000000, br));
    }
    if (out_keyframe) {
      *out_keyframe = (std::strstr(raw, "\"keyframe_requested\":true") != nullptr);
    }
    free_string(raw);
    return live;
  }

  int64_t StartView(std::string& error) {
    Stop();
    if (!mf_started || !read || !status || !registrar || handle == 0) {
      error = "Media Foundation hoặc engine chưa sẵn sàng";
      return -1;
    }
    SetError("");
    decoded_frames.store(0);
    texture_variant = std::make_unique<flutter::TextureVariant>(
        flutter::PixelBufferTexture([this](size_t, size_t) -> const FlutterDesktopPixelBuffer* {
          std::lock_guard<std::mutex> lock(pixel_mu);
          if (!pending_rgba.empty()) {
            front_rgba.swap(pending_rgba);
            pending_rgba.clear();
            front_w = pending_w;
            front_h = pending_h;
          }
          pixel_buffer.buffer = front_rgba.data();
          pixel_buffer.width = front_w;
          pixel_buffer.height = front_h;
          return &pixel_buffer;
        }));
    texture_id = registrar->RegisterTexture(texture_variant.get());
    running.store(true);
    media_thread = std::thread([this]() { RunDecoderLoop(); });
    return texture_id;
  }

  void RunDecoderLoop() {
    HRESULT com_hr = CoInitializeEx(nullptr, COINIT_MULTITHREADED);
    ComPtr<IMFTransform> dec;
    if (FAILED(CoCreateInstance(CLSID_CMSH264DecoderMFT, nullptr,
                                CLSCTX_INPROC_SERVER, IID_PPV_ARGS(&dec)))) {
      SetError("Không mở được bộ giải mã H.264 Media Foundation");
      if (SUCCEEDED(com_hr)) CoUninitialize();
      return;
    }

    auto configure_output = [&]() -> bool {
      for (DWORD idx = 0;; ++idx) {
        ComPtr<IMFMediaType> out_type;
        if (FAILED(dec->GetOutputAvailableType(0, idx, &out_type))) return false;
        GUID sub{};
        if (SUCCEEDED(out_type->GetGUID(MF_MT_SUBTYPE, &sub)) &&
            sub == MFVideoFormat_NV12) {
          if (SUCCEEDED(dec->SetOutputType(0, out_type.Get(), 0))) {
            UINT32 w = 0, h = 0;
            if (SUCCEEDED(MFGetAttributeSize(out_type.Get(), MF_MT_FRAME_SIZE, &w, &h)) &&
                w > 0 && h > 0) {
              video_width.store(static_cast<int>(w));
              video_height.store(static_cast<int>(h));
            }
            return true;
          }
        }
      }
    };

    ComPtr<IMFMediaType> in_type;
    MFCreateMediaType(&in_type);
    in_type->SetGUID(MF_MT_MAJOR_TYPE, MFMediaType_Video);
    in_type->SetGUID(MF_MT_SUBTYPE, MFVideoFormat_H264);
    dec->SetInputType(0, in_type.Get(), 0);
    configure_output();
    dec->ProcessMessage(MFT_MESSAGE_NOTIFY_BEGIN_STREAMING, 0);

    std::vector<uint8_t> frame_buf(4 << 20);
    std::vector<uint8_t> rgba_tmp;
    while (running.load() && EngineLive(nullptr, nullptr)) {
      uint64_t pts = 0;
      int flags = 0;
      int n = read(handle, frame_buf.data(), static_cast<int>(frame_buf.size()),
                   &pts, &flags);
      if (n <= 0) {
        std::this_thread::sleep_for(std::chrono::milliseconds(2));
        continue;
      }

      ComPtr<IMFMediaBuffer> in_mb;
      if (FAILED(MFCreateMemoryBuffer(static_cast<DWORD>(n), &in_mb))) continue;
      BYTE* ptr = nullptr;
      if (SUCCEEDED(in_mb->Lock(&ptr, nullptr, nullptr))) {
        std::memcpy(ptr, frame_buf.data(), static_cast<size_t>(n));
        in_mb->Unlock();
        in_mb->SetCurrentLength(static_cast<DWORD>(n));
      }
      ComPtr<IMFSample> in_sample;
      MFCreateSample(&in_sample);
      in_sample->AddBuffer(in_mb.Get());
      in_sample->SetSampleTime(static_cast<LONGLONG>(pts) * 10);
      dec->ProcessInput(0, in_sample.Get(), 0);

      for (;;) {
        MFT_OUTPUT_STREAM_INFO info{};
        dec->GetOutputStreamInfo(0, &info);
        MFT_OUTPUT_DATA_BUFFER out_buf{};
        ComPtr<IMFSample> out_sample;
        if ((info.dwFlags & (MFT_OUTPUT_STREAM_PROVIDES_SAMPLES |
                             MFT_OUTPUT_STREAM_CAN_PROVIDE_SAMPLES)) == 0) {
          MFCreateSample(&out_sample);
          ComPtr<IMFMediaBuffer> out_mb;
          MFCreateMemoryBuffer(info.cbSize > 0 ? info.cbSize : (4 << 20), &out_mb);
          out_sample->AddBuffer(out_mb.Get());
          out_buf.pSample = out_sample.Get();
        }
        DWORD out_status = 0;
        HRESULT hr = dec->ProcessOutput(0, 1, &out_buf, &out_status);
        if (out_buf.pEvents) out_buf.pEvents->Release();
        if (hr == MF_E_TRANSFORM_STREAM_CHANGE) {
          configure_output();
          continue;
        }
        if (hr == MF_E_TRANSFORM_NEED_MORE_INPUT || FAILED(hr)) {
          break;
        }
        IMFSample* decoded = out_buf.pSample ? out_buf.pSample : out_sample.Get();
        if (decoded) {
          ComPtr<IMFMediaBuffer> out_mb;
          if (SUCCEEDED(decoded->ConvertToContiguousBuffer(&out_mb))) {
            BYTE* nv12 = nullptr;
            DWORD len = 0;
            if (SUCCEEDED(out_mb->Lock(&nv12, nullptr, &len))) {
              int w = video_width.load();
              int h = video_height.load();
              if (w > 0 && h > 0 && len >= static_cast<DWORD>(w * h * 3 / 2)) {
                Nv12ToRgba(nv12, w, h, w, rgba_tmp);
                {
                  std::lock_guard<std::mutex> lock(pixel_mu);
                  pending_rgba.swap(rgba_tmp);
                  pending_w = static_cast<uint32_t>(w);
                  pending_h = static_cast<uint32_t>(h);
                }
                decoded_frames.fetch_add(1);
                if (texture_id >= 0 && registrar) {
                  registrar->MarkTextureFrameAvailable(texture_id);
                }
              }
              out_mb->Unlock();
            }
          }
          if (out_buf.pSample && out_buf.pSample != out_sample.Get()) {
            out_buf.pSample->Release();
          }
        }
      }
    }
    dec->ProcessMessage(MFT_MESSAGE_NOTIFY_END_OF_STREAM, 0);
    if (SUCCEEDED(com_hr)) CoUninitialize();
  }

  bool StartCapture(std::string& error) {
    Stop();
    if (!mf_started || !push || !status || handle == 0) {
      error = "Media Foundation hoặc engine chưa sẵn sàng";
      return false;
    }
    int answer = ::MessageBoxW(
        hwnd, L"Cho phép Croc chia sẻ toàn bộ màn hình Windows?",
        L"Croc", MB_OKCANCEL | MB_ICONQUESTION);
    if (answer != IDOK) {
      error = "Bạn đã từ chối chia sẻ màn hình";
      return false;
    }
    SetError("");
    input_frames.store(0);
    running.store(true);
    StartInputThread();
    media_thread = std::thread([this]() { RunCaptureLoop(); });
    return true;
  }

  void RunCaptureLoop() {
    HRESULT com_hr = CoInitializeEx(nullptr, COINIT_MULTITHREADED);

    ComPtr<ID3D11Device> d3d;
    ComPtr<ID3D11DeviceContext> ctx;
    D3D_FEATURE_LEVEL fl{};
    if (FAILED(D3D11CreateDevice(nullptr, D3D_DRIVER_TYPE_HARDWARE, nullptr, 0,
                                 nullptr, 0, D3D11_SDK_VERSION, &d3d, &fl, &ctx))) {
      SetError("Không khởi tạo được Direct3D 11 để chụp màn hình");
      if (stop_media && handle) stop_media(handle);
      if (SUCCEEDED(com_hr)) CoUninitialize();
      return;
    }

    ComPtr<IDXGIDevice> dxgi_dev;
    ComPtr<IDXGIAdapter> adapter;
    ComPtr<IDXGIOutput> output;
    ComPtr<IDXGIOutput1> output1;
    if (FAILED(d3d.As(&dxgi_dev)) || FAILED(dxgi_dev->GetAdapter(&adapter)) ||
        FAILED(adapter->EnumOutputs(0, &output)) || FAILED(output.As(&output1))) {
      SetError("Không tìm thấy màn hình DXGI để chụp");
      if (stop_media && handle) stop_media(handle);
      if (SUCCEEDED(com_hr)) CoUninitialize();
      return;
    }

    ComPtr<IDXGIOutputDuplication> dup;
    auto acquire_dup = [&]() -> bool {
      dup.Reset();
      return SUCCEEDED(output1->DuplicateOutput(d3d.Get(), &dup));
    };
    if (!acquire_dup()) {
      SetError("Không mở được DXGI Desktop Duplication");
      if (stop_media && handle) stop_media(handle);
      if (SUCCEEDED(com_hr)) CoUninitialize();
      return;
    }

    DXGI_OUTDUPL_DESC dup_desc{};
    dup->GetDesc(&dup_desc);
    int src_w = static_cast<int>(dup_desc.ModeDesc.Width);
    int src_h = static_cast<int>(dup_desc.ModeDesc.Height);
    int enc_w = 1280, enc_h = 720;
    ComputeEncodedSize(src_w, src_h, enc_w, enc_h);
    video_width.store(enc_w);
    video_height.store(enc_h);
    if (video_format && handle) video_format(handle, enc_w, enc_h);

    ComPtr<IMFTransform> enc;
    if (!CreateH264EncoderMFT(enc)) {
      SetError("Không mở được Media Foundation H.264 encoder");
      if (stop_media && handle) stop_media(handle);
      if (SUCCEEDED(com_hr)) CoUninitialize();
      return;
    }

    // Configure low-latency H.264 output type (30 fps, 8 Mbps).
    ComPtr<IMFMediaType> out_type;
    MFCreateMediaType(&out_type);
    out_type->SetGUID(MF_MT_MAJOR_TYPE, MFMediaType_Video);
    out_type->SetGUID(MF_MT_SUBTYPE, MFVideoFormat_H264);
    out_type->SetUINT32(MF_MT_AVG_BITRATE, 8000000);
    out_type->SetUINT32(MF_MT_INTERLACE_MODE, MFVideoInterlace_Progressive);
    out_type->SetUINT32(MF_MT_MPEG2_PROFILE, eAVEncH264VProfile_Main);
    MFSetAttributeSize(out_type.Get(), MF_MT_FRAME_SIZE, enc_w, enc_h);
    MFSetAttributeRatio(out_type.Get(), MF_MT_FRAME_RATE, 30, 1);
    MFSetAttributeRatio(out_type.Get(), MF_MT_PIXEL_ASPECT_RATIO, 1, 1);
    if (FAILED(enc->SetOutputType(0, out_type.Get(), 0))) {
      SetError("Không cấu hình được H.264 output type");
      if (stop_media && handle) stop_media(handle);
      if (SUCCEEDED(com_hr)) CoUninitialize();
      return;
    }

    ComPtr<IMFMediaType> in_type;
    MFCreateMediaType(&in_type);
    in_type->SetGUID(MF_MT_MAJOR_TYPE, MFMediaType_Video);
    in_type->SetGUID(MF_MT_SUBTYPE, MFVideoFormat_NV12);
    in_type->SetUINT32(MF_MT_INTERLACE_MODE, MFVideoInterlace_Progressive);
    MFSetAttributeSize(in_type.Get(), MF_MT_FRAME_SIZE, enc_w, enc_h);
    MFSetAttributeRatio(in_type.Get(), MF_MT_FRAME_RATE, 30, 1);
    MFSetAttributeRatio(in_type.Get(), MF_MT_PIXEL_ASPECT_RATIO, 1, 1);
    if (FAILED(enc->SetInputType(0, in_type.Get(), 0))) {
      SetError("Không cấu hình được NV12 input type");
      if (stop_media && handle) stop_media(handle);
      if (SUCCEEDED(com_hr)) CoUninitialize();
      return;
    }

    ComPtr<ICodecAPI> codec_api;
    if (SUCCEEDED(enc.As(&codec_api))) {
      VARIANT v{};
      v.vt = VT_BOOL;
      v.boolVal = VARIANT_TRUE;
      codec_api->SetValue(&CODECAPI_AVLowLatencyMode, &v);
    }

    enc->ProcessMessage(MFT_MESSAGE_NOTIFY_BEGIN_STREAMING, 0);

    ComPtr<ID3D11Texture2D> staging;
    D3D11_TEXTURE2D_DESC st_desc{};
    st_desc.Width = static_cast<UINT>(src_w);
    st_desc.Height = static_cast<UINT>(src_h);
    st_desc.MipLevels = 1;
    st_desc.ArraySize = 1;
    st_desc.Format = DXGI_FORMAT_B8G8R8A8_UNORM;
    st_desc.SampleDesc.Count = 1;
    st_desc.Usage = D3D11_USAGE_STAGING;
    st_desc.CPUAccessFlags = D3D11_CPU_ACCESS_READ;
    d3d->CreateTexture2D(&st_desc, nullptr, &staging);

    std::vector<uint8_t> nv12_buf(static_cast<size_t>(enc_w) * enc_h * 3 / 2);
    int current_bitrate = 8000000;
    auto start_tp = std::chrono::steady_clock::now();
    auto last_kf_tp = start_tp - std::chrono::seconds(1);

    while (running.load()) {
      int target_br = current_bitrate;
      bool want_kf = false;
      if (!EngineLive(&target_br, &want_kf)) break;
      if (codec_api) {
        if (target_br != current_bitrate) {
          VARIANT v{};
          v.vt = VT_UI4;
          v.ulVal = static_cast<ULONG>(target_br);
          codec_api->SetValue(&CODECAPI_AVEncCommonMeanBitRate, &v);
          current_bitrate = target_br;
        }
        auto now = std::chrono::steady_clock::now();
        if (want_kf && now - last_kf_tp > std::chrono::milliseconds(200)) {
          VARIANT v{};
          v.vt = VT_UI4;
          v.ulVal = 1;
          codec_api->SetValue(&CODECAPI_AVEncVideoForceKeyFrame, &v);
          last_kf_tp = now;
        }
      }

      DXGI_OUTDUPL_FRAME_INFO fi{};
      ComPtr<IDXGIResource> res;
      HRESULT hr = dup->AcquireNextFrame(33, &fi, &res);
      if (hr == DXGI_ERROR_ACCESS_LOST) {
        std::this_thread::sleep_for(std::chrono::milliseconds(50));
        acquire_dup();
        continue;
      }
      if (hr == DXGI_ERROR_WAIT_TIMEOUT) {
        continue;
      }
      if (FAILED(hr)) {
        std::this_thread::sleep_for(std::chrono::milliseconds(10));
        continue;
      }

      ComPtr<ID3D11Texture2D> desktop_tex;
      if (SUCCEEDED(res.As(&desktop_tex)) && staging) {
        ctx->CopyResource(staging.Get(), desktop_tex.Get());
        D3D11_MAPPED_SUBRESOURCE mapped{};
        if (SUCCEEDED(ctx->Map(staging.Get(), 0, D3D11_MAP_READ, 0, &mapped))) {
          BgraToNv12(static_cast<const uint8_t*>(mapped.pData), src_w, src_h,
                     static_cast<int>(mapped.RowPitch), nv12_buf.data(), enc_w, enc_h);
          ctx->Unmap(staging.Get(), 0);
        }
      }
      dup->ReleaseFrame();

      const uint64_t pts_us = static_cast<uint64_t>(
          std::chrono::duration_cast<std::chrono::microseconds>(
              std::chrono::steady_clock::now() - start_tp)
              .count());

      ComPtr<IMFMediaBuffer> in_mb;
      if (SUCCEEDED(MFCreateMemoryBuffer(static_cast<DWORD>(nv12_buf.size()), &in_mb))) {
        BYTE* ptr = nullptr;
        if (SUCCEEDED(in_mb->Lock(&ptr, nullptr, nullptr))) {
          std::memcpy(ptr, nv12_buf.data(), nv12_buf.size());
          in_mb->Unlock();
          in_mb->SetCurrentLength(static_cast<DWORD>(nv12_buf.size()));
        }
        ComPtr<IMFSample> in_sample;
        MFCreateSample(&in_sample);
        in_sample->AddBuffer(in_mb.Get());
        in_sample->SetSampleTime(static_cast<LONGLONG>(pts_us) * 10);
        in_sample->SetSampleDuration(333333);
        enc->ProcessInput(0, in_sample.Get(), 0);
        input_frames.fetch_add(1);
      }

      for (;;) {
        MFT_OUTPUT_STREAM_INFO info{};
        enc->GetOutputStreamInfo(0, &info);
        MFT_OUTPUT_DATA_BUFFER out_buf{};
        ComPtr<IMFSample> out_sample;
        if ((info.dwFlags & (MFT_OUTPUT_STREAM_PROVIDES_SAMPLES |
                             MFT_OUTPUT_STREAM_CAN_PROVIDE_SAMPLES)) == 0) {
          MFCreateSample(&out_sample);
          ComPtr<IMFMediaBuffer> out_mb;
          MFCreateMemoryBuffer(info.cbSize > 0 ? info.cbSize : (2 << 20), &out_mb);
          out_sample->AddBuffer(out_mb.Get());
          out_buf.pSample = out_sample.Get();
        }
        DWORD out_status = 0;
        HRESULT ohr = enc->ProcessOutput(0, 1, &out_buf, &out_status);
        if (out_buf.pEvents) out_buf.pEvents->Release();
        if (ohr == MF_E_TRANSFORM_NEED_MORE_INPUT || FAILED(ohr)) break;
        IMFSample* encoded = out_buf.pSample ? out_buf.pSample : out_sample.Get();
        if (encoded) {
          ComPtr<IMFMediaBuffer> out_mb;
          if (SUCCEEDED(encoded->ConvertToContiguousBuffer(&out_mb))) {
            BYTE* data = nullptr;
            DWORD len = 0;
            if (SUCCEEDED(out_mb->Lock(&data, nullptr, &len)) && len > 0) {
              const int key = IsAnnexBKeyframe(data, len) ? 1 : 0;
              push(handle, data, static_cast<int>(len), pts_us, key);
              out_mb->Unlock();
            }
          }
          if (out_buf.pSample && out_buf.pSample != out_sample.Get()) {
            out_buf.pSample->Release();
          }
        }
      }
    }

    enc->ProcessMessage(MFT_MESSAGE_NOTIFY_END_OF_STREAM, 0);
    if (SUCCEEDED(com_hr)) CoUninitialize();
  }
};

CrocWindowsMediaNative::CrocWindowsMediaNative(
    HWND hwnd, flutter::TextureRegistrar* texture_registrar)
    : impl_(std::make_unique<Impl>(hwnd, texture_registrar)) {}

CrocWindowsMediaNative::~CrocWindowsMediaNative() = default;

void CrocWindowsMediaNative::Stop() { impl_->Stop(); }

void CrocWindowsMediaNative::ReleaseInput() { impl_->ReleaseHeldInput(); }

bool CrocWindowsMediaNative::HandleMethodCall(
    const flutter::MethodCall<flutter::EncodableValue>& call,
    std::unique_ptr<flutter::MethodResult<flutter::EncodableValue>>& result) {
  const std::string& method = call.method_name();
  if (method == "attach") {
    int64_t h = 0;
    if (const auto* v64 = std::get_if<int64_t>(call.arguments())) {
      h = *v64;
    } else if (const auto* v32 = std::get_if<int32_t>(call.arguments())) {
      h = *v32;
    }
    if (h != 0 && impl_->Attach(static_cast<uint64_t>(h))) {
      result->Success();
    } else {
      result->Error("engine_unavailable", "Không gắn được croc_engine.dll");
    }
    return true;
  }
  if (method == "remoteControlEnable") {
    const auto* on = std::get_if<bool>(call.arguments());
    std::string err;
    bool ok = false;
    {
      std::lock_guard<std::mutex> lock(impl_->input_mu);
      ok = impl_->input.allow(on != nullptr && *on, err);
    }
    if (ok) {
      if (on && *on) impl_->StartInputThread();
      result->Success();
    } else {
      result->Error("input_permission", err);
    }
    return true;
  }
  if (method == "mediaProbe") {
    std::string reason;
    const bool ok = impl_->Probe(reason);
    flutter::EncodableMap map;
    map[flutter::EncodableValue("available")] = flutter::EncodableValue(ok);
    map[flutter::EncodableValue("reason")] = flutter::EncodableValue(reason);
    result->Success(flutter::EncodableValue(map));
    return true;
  }
  if (method == "mediaMetrics") {
    flutter::EncodableMap map;
    map[flutter::EncodableValue("input_frames")] =
        flutter::EncodableValue(static_cast<int64_t>(impl_->input_frames.load()));
    map[flutter::EncodableValue("decoded_frames")] =
        flutter::EncodableValue(static_cast<int64_t>(impl_->decoded_frames.load()));
    map[flutter::EncodableValue("width")] =
        flutter::EncodableValue(impl_->video_width.load());
    map[flutter::EncodableValue("height")] =
        flutter::EncodableValue(impl_->video_height.load());
    {
      std::lock_guard<std::mutex> lock(impl_->error_mu);
      if (impl_->last_error.empty()) {
        map[flutter::EncodableValue("error")] = flutter::EncodableValue();
      } else {
        map[flutter::EncodableValue("error")] =
            flutter::EncodableValue(impl_->last_error);
      }
    }
    result->Success(flutter::EncodableValue(map));
    return true;
  }
  if (method == "mediaStop") {
    impl_->Stop();
    result->Success();
    return true;
  }
  if (method == "mediaView") {
    std::string err;
    int64_t id = impl_->StartView(err);
    if (id < 0) {
      result->Error("decode_unavailable", err);
    } else {
      result->Success(flutter::EncodableValue(id));
    }
    return true;
  }
  if (method == "mediaCapture") {
    std::string err;
    if (impl_->StartCapture(err)) {
      result->Success();
    } else {
      result->Error("capture_unavailable", err);
    }
    return true;
  }
  return false;
}
