import 'dart:async';
import 'dart:ffi';
import 'dart:convert';
import 'package:ffi/ffi.dart';
import 'package:flutter/foundation.dart';
import 'platform_files.dart';

/// Only session metadata crosses the platform channel; codecs use C ABI/JNI.
class MediaController extends ChangeNotifier {
  MediaController(this.handle, this.library) {
    _enable = library.lookupFunction<Void Function(Uint64, Int32),
        void Function(int, int)>('CrocEngineEnableMedia');
    ready = _probe();
  }
  final int handle;
  final DynamicLibrary library;
  late final Future<void> ready;
  late final void Function(int, int) _enable;
  bool controlAllowed = false;
  bool controlling = false;
  String? inputError;
  int targetBitrate = 8000000;
  double rttMS = 0, queueMS = 0;
  bool available = false;
  bool capturing = false;
  bool starting = false;
  String reason = 'Đang kiểm tra H.264…';
  String? error;
  int? texture;
  String state = 'off';
  String direction = '';
  int frames = 0;
  int dropped = 0;
  int videoWidth = 1280;
  int videoHeight = 720;
  bool _metricsPending = false;
  bool _disposed = false;
  int _generation = 0;

  Future<void> _probe() async {
    try {
      await nativeChannel.invokeMethod('attach', handle);
      final probe =
          await nativeChannel.invokeMapMethod<String, dynamic>('mediaProbe');
      if (_disposed) return;
      available = probe?['available'] == true;
      reason = probe?['reason'] as String? ?? 'Thiếu H.264';
      _enable(handle, available ? 1 : 0);
    } on Object catch (e) {
      reason = 'Không mở được bộ xử lý video: $e';
    }
    if (!_disposed) notifyListeners();
  }

  Future<void> started(String value) async {
    if (_disposed) return;
    final generation = ++_generation;
    direction = value;
    state = 'streaming';
    starting = true;
    error = null;
    notifyListeners();
    try {
      if (value == 'send') {
        await nativeChannel.invokeMethod('mediaCapture');
        if (_disposed || generation != _generation) return;
        capturing = true;
      } else {
        final id = await nativeChannel.invokeMethod<int>('mediaView');
        if (_disposed || generation != _generation) return;
        texture = id;
      }
    } on Object catch (e) {
      error = e.toString();
      stop();
    }
    if (!_disposed) {
      starting = false;
      notifyListeners();
    }
  }

  void update(Map<String, dynamic> status) {
    final next = status['state'] as String? ?? 'off';
    controlAllowed = status['control_allowed'] == true;
    if (!controlAllowed) controlling = false;
    targetBitrate = status['target_bitrate'] as int? ?? targetBitrate;
    rttMS = (status['rtt_ms'] as num? ?? 0).toDouble();
    queueMS = (status['queue_ms'] as num? ?? 0).toDouble();
    frames = status['frames'] as int? ?? frames;
    dropped = status['dropped'] as int? ?? dropped;
    if (next == 'off' && state != 'off') {
      unawaited(ended());
    }
    state = next;
    if (next == 'streaming' && !_metricsPending) {
      unawaited(_refreshMetrics());
    }
    if (!_disposed) notifyListeners();
  }

  Future<void> _refreshMetrics() async {
    _metricsPending = true;
    final generation = _generation;
    try {
      final metrics =
          await nativeChannel.invokeMapMethod<String, dynamic>('mediaMetrics');
      if (_disposed || generation != _generation) return;
      final width = metrics?['width'] as int? ?? videoWidth;
      final height = metrics?['height'] as int? ?? videoHeight;
      if (width > 0 && height > 0 && width <= 4096 && height <= 4096) {
        videoWidth = width;
        videoHeight = height;
      }
      error = metrics?['error'] as String? ?? error;
      notifyListeners();
    } on Object {
      /* A terminal engine event also ends the native pipeline. */
    } finally {
      _metricsPending = false;
    }
  }

  Future<void> ended([String? reason]) async {
    final generation = ++_generation;
    texture = null;
    capturing = false;
    starting = false;
    state = 'off';
    controlAllowed = false;
    controlling = false;
    if (reason != null) error = reason;
    if (!_disposed) notifyListeners();
    {
      try {
        final metrics = await nativeChannel
            .invokeMapMethod<String, dynamic>('mediaMetrics');
        if (_disposed || generation != _generation) return;
        error = metrics?['error'] as String? ?? error;
      } on Object {/* The engine's terminal error remains available. */}
    }
    if (_disposed || generation != _generation) return;
    await nativeChannel
        .invokeMethod('remoteControlEnable', false)
        .catchError((Object _) {});
    await nativeChannel.invokeMethod('mediaStop').catchError((Object _) {});
    if (!_disposed) notifyListeners();
  }

  void stop() {
    library.lookupFunction<Void Function(Uint64), void Function(int)>(
        'CrocEngineMediaStop')(handle);
    _generation++;
    texture = null;
    capturing = false;
    starting = false;
    state = 'off';
    controlAllowed = false;
    controlling = false;
    unawaited(nativeChannel
        .invokeMethod('remoteControlEnable', false)
        .catchError((Object _) {}));
    unawaited(
        nativeChannel.invokeMethod('mediaStop').catchError((Object _) {}));
    if (!_disposed) notifyListeners();
  }

  Map<String, dynamic> _controlResult(Pointer<Utf8> pointer) {
    try {
      return jsonDecode(pointer.toDartString()) as Map<String, dynamic>;
    } finally {
      library.lookupFunction<Void Function(Pointer<Utf8>),
          void Function(Pointer<Utf8>)>('CrocEngineFreeString')(pointer);
    }
  }

  void setControlling(bool enabled) {
    if (controlling && !enabled) {
      sendInput([
        {'type': 'releaseAll'}
      ]);
    }
    controlling = enabled &&
        controlAllowed &&
        direction == 'receive' &&
        state == 'streaming';
    inputError = null;
    notifyListeners();
  }

  bool sendInput(List<Map<String, dynamic>> events) {
    if (!controlling ||
        !controlAllowed ||
        direction != 'receive' ||
        state != 'streaming') {
      return false;
    }
    final raw = jsonEncode(events).toNativeUtf8();
    try {
      final call = library.lookupFunction<
          Pointer<Utf8> Function(Uint64, Pointer<Utf8>),
          Pointer<Utf8> Function(
              int, Pointer<Utf8>)>('CrocEngineSendRemoteInput');
      final result = _controlResult(call(handle, raw));
      if (result['error'] != null) {
        inputError = (result['error'] as Map)['message'] as String?;
        controlling = false;
        notifyListeners();
        return false;
      }
      return result['accepted'] == true;
    } finally {
      malloc.free(raw);
    }
  }

  Future<void> setControlAllowed(bool enabled) async {
    if (direction != 'send' || state != 'streaming') return;
    if (enabled) await nativeChannel.invokeMethod('remoteControlEnable', true);
    final call = library.lookupFunction<Pointer<Utf8> Function(Uint64, Int32),
        Pointer<Utf8> Function(int, int)>('CrocEngineAllowRemoteControl');
    final result = _controlResult(call(handle, enabled ? 1 : 0));
    if (result['error'] != null) {
      await nativeChannel.invokeMethod('remoteControlEnable', false);
      throw StateError((result['error'] as Map)['message'] as String? ??
          'Không đổi được quyền điều khiển');
    }
    controlAllowed = enabled;
    if (!enabled) {
      await nativeChannel.invokeMethod('remoteControlEnable', false);
    }
    notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    stop();
    super.dispose();
  }
}
