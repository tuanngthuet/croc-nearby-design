#pragma once

#include <flutter/encodable_value.h>
#include <flutter/method_channel.h>
#include <flutter/texture_registrar.h>
#include <windows.h>

#include <memory>

class CrocWindowsMediaNative {
 public:
  CrocWindowsMediaNative(HWND hwnd,
                         flutter::TextureRegistrar* texture_registrar);
  ~CrocWindowsMediaNative();

  // Returns true if the method was handled by the media/input subsystem.
  bool HandleMethodCall(
      const flutter::MethodCall<flutter::EncodableValue>& call,
      std::unique_ptr<flutter::MethodResult<flutter::EncodableValue>>& result);

  void Stop();
  void ReleaseInput();

 private:
  struct Impl;
  std::unique_ptr<Impl> impl_;
};
