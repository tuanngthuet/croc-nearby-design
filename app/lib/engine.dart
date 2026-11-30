import 'dart:convert';
import 'dart:ffi';
import 'dart:io';
import 'dart:isolate';

import 'package:ffi/ffi.dart';
import 'platform_files.dart';

typedef _CommandNative = Pointer<Utf8> Function(Uint64, Pointer<Utf8>);
typedef _Command = Pointer<Utf8> Function(int, Pointer<Utf8>);
typedef _PollNative = Pointer<Utf8> Function(Uint64, Int32);
typedef _Poll = Pointer<Utf8> Function(int, int);
typedef _CancelNative = Int32 Function(Uint64, Pointer<Utf8>);
typedef _Cancel = int Function(int, Pointer<Utf8>);
typedef _ConsentNative = Int32 Function(Uint64, Pointer<Utf8>, Int32);
typedef _Consent = int Function(int, Pointer<Utf8>, int);

class EngineException implements Exception {
  const EngineException(this.message);
  final String message;

  @override
  String toString() => message;
}

typedef StartedTransfer = ({String transferId, String attemptId});
typedef PartialUsage = ({int sets, int files, int bytes});
typedef NearbyStatus = ({
  String credentialMode,
  String wifiDirectStatus,
  String bleStatus,
});

class Engine {
  Engine.open() {
    final executable = File(Platform.resolvedExecutable).parent.path;
    _libraryPath = Platform.environment['CROC_ENGINE_LIBRARY'] ??
        (Platform.isAndroid
            ? 'libcroc_engine.so'
            : Platform.isWindows
                ? '$executable\\croc_engine.dll'
                : '$executable/lib/libcroc_engine.so');
    final library = DynamicLibrary.open(_libraryPath);
    nativeLibrary = library;
    if (AppPlatform.paths != null) {
      using((arena) {
        final configure = library.lookupFunction<Int32 Function(Pointer<Utf8>),
            int Function(Pointer<Utf8>)>('CrocEngineConfigurePaths');
        if (configure(
                jsonEncode(AppPlatform.paths).toNativeUtf8(allocator: arena)) !=
            1) {
          throw const EngineException('Không mở được thư mục riêng của app.');
        }
      });
    }
    final version = library.lookupFunction<Int32 Function(), int Function()>(
      'CrocEngineAPIVersion',
    )();
    if (version != 1) {
      throw EngineException('Phiên bản engine không tương thích ($version).');
    }
    _send = library.lookupFunction<_CommandNative, _Command>(
      'CrocEngineSendByCode',
    );
    _receive = library.lookupFunction<_CommandNative, _Command>(
      'CrocEngineReceiveByCode',
    );
    _sendNearby = library.lookupFunction<_CommandNative, _Command>(
      'CrocEngineSendNearby',
    );
    _receiveNearby = library.lookupFunction<_CommandNative, _Command>(
      'CrocEngineReceiveNearby',
    );
    _nearbyStop =
        library.lookupFunction<Void Function(Uint64), void Function(int)>(
      'CrocEngineNearbyStop',
    );
    _nearbyPeers = library.lookupFunction<Pointer<Utf8> Function(Uint64),
        Pointer<Utf8> Function(int)>('CrocEngineNearbyPeers');
    _nearbyStatus = library.lookupFunction<Pointer<Utf8> Function(Uint64),
        Pointer<Utf8> Function(int)>('CrocEngineNearbyStatus');
    _nearbyTrusted = library.lookupFunction<Pointer<Utf8> Function(Uint64),
        Pointer<Utf8> Function(int)>('CrocEngineNearbyTrusted');
    _nearbyForget = library.lookupFunction<_CommandNative, _Command>(
      'CrocEngineNearbyForget',
    );
    _poll = library.lookupFunction<_PollNative, _Poll>('CrocEnginePollEvents');
    _cancel =
        library.lookupFunction<_CancelNative, _Cancel>('CrocEngineCancel');
    _consent = library.lookupFunction<_ConsentNative, _Consent>(
      'CrocEngineReplyConsent',
    );
    _trust = library.lookupFunction<_CancelNative, _Cancel>(
      'CrocEngineReplyAndTrust',
    );
    _destroy =
        library.lookupFunction<Void Function(Uint64), void Function(int)>(
      'CrocEngineDestroy',
    );
    _free = library.lookupFunction<Void Function(Pointer<Utf8>),
        void Function(Pointer<Utf8>)>(
      'CrocEngineFreeString',
    );
    _handle = library.lookupFunction<Uint64 Function(), int Function()>(
      'CrocEngineCreate',
    )();
  }

  String? savedInitializationError;
  Map<String, dynamic> savedStatus() {
    if (savedInitializationError != null) {
      return {'available': false, 'error': savedInitializationError};
    }
    final p = nativeLibrary.lookupFunction<Pointer<Utf8> Function(Uint64),
        Pointer<Utf8> Function(int)>('CrocEngineSavedStatus')(_handle);
    try {
      return jsonDecode(p.toDartString()) as Map<String, dynamic>;
    } finally {
      _free(p);
    }
  }

  Map<String, dynamic> savedCommandSync(Map<String, Object?> request) =>
      _command(
          nativeLibrary.lookupFunction<_CommandNative, _Command>(
              'CrocEngineSavedCommand'),
          request);
  Future<Map<String, dynamic>> savedCommand(Map<String, Object?> request) {
    final path = _libraryPath, handle = _handle;
    return Isolate.run(() => _savedCommandWorker(path, handle, request));
  }

  late final int _handle;
  late final DynamicLibrary nativeLibrary;
  int get nativeHandle => _handle;
  late final String _libraryPath;
  late final _Command _send;
  late final _Command _receive;
  late final _Command _sendNearby;
  late final _Command _receiveNearby;
  late final void Function(int) _nearbyStop;
  late final Pointer<Utf8> Function(int) _nearbyPeers;
  late final Pointer<Utf8> Function(int) _nearbyStatus;
  late final Pointer<Utf8> Function(int) _nearbyTrusted;
  late final _Command _nearbyForget;
  late final _Poll _poll;
  late final _Cancel _cancel;
  late final _Consent _consent;
  late final _Cancel _trust;
  late final void Function(int) _destroy;
  late final void Function(Pointer<Utf8>) _free;
  bool _closed = false;

  StartedTransfer send(Map<String, Object?> request) => _start(_send, request);

  StartedTransfer receive(Map<String, Object?> request) =>
      _start(_receive, request);

  StartedTransfer sendNearby(Map<String, Object?> request) =>
      _start(_sendNearby, request);

  StartedTransfer receiveNearby(Map<String, Object?> request) =>
      _start(_receiveNearby, request);

  StartedTransfer connectNearby(String token,
          {bool preferWiFiDirect = false, String? controlRoute}) =>
      _start(
          nativeLibrary.lookupFunction<_CommandNative, _Command>(
              'CrocEngineConnectNearby'),
          {
            'peer_token': token,
            'prefer_wifi_direct': preferWiFiDirect,
            if (controlRoute != null) 'control_route': controlRoute
          });

  bool respondReceiveDirectory(String requestId, String directory) =>
      _command(
          nativeLibrary.lookupFunction<_CommandNative, _Command>(
              'CrocEngineReplyReceiveDirectory'),
          {'request_id': requestId, 'directory': directory})['accepted'] ==
      true;

  void disconnectNearby() =>
      nativeLibrary.lookupFunction<Void Function(Uint64), void Function(int)>(
          'CrocEngineDisconnectNearby')(_handle);

  Future<NearbyStatus> startNearby(
      String name, String destination, Map<String, Object?> relay,
      {bool media = false}) {
    final path = _libraryPath;
    final handle = _handle;
    return Isolate.run(
        () => _startNearby(path, handle, name, destination, relay, media));
  }

  StartedTransfer startMedia(String token) => _start(
      nativeLibrary
          .lookupFunction<_CommandNative, _Command>('CrocEngineStartMedia'),
      {'peer_token': token});

  Map<String, dynamic> mediaStatus() => _read(nativeLibrary.lookupFunction<
          Pointer<Utf8> Function(Uint64),
          Pointer<Utf8> Function(int)>('CrocEngineMediaStatus')(_handle))
      as Map<String, dynamic>;

  Map<String, dynamic> diagnostics({bool stacks = false}) =>
      _read(nativeLibrary.lookupFunction<Pointer<Utf8> Function(Uint64, Int32),
              Pointer<Utf8> Function(int, int)>('CrocEngineDiagnostics')(
          _handle, stacks ? 1 : 0)) as Map<String, dynamic>;

  Future<PartialUsage> managePartials(String directory, {bool clear = false}) {
    final path = _libraryPath;
    final handle = _handle;
    return Isolate.run(() => _managePartials(path, handle, directory, clear));
  }

  void stopNearby() => _nearbyStop(_handle);

  List<Map<String, dynamic>> nearbyPeers() =>
      (_read(_nearbyPeers(_handle)) as List<dynamic>)
          .cast<Map<String, dynamic>>();

  Map<String, dynamic> nearbyStatus() =>
      _read(_nearbyStatus(_handle)) as Map<String, dynamic>;

  List<Map<String, dynamic>> nearbyTrusted() =>
      (_read(_nearbyTrusted(_handle)) as List<dynamic>)
          .cast<Map<String, dynamic>>();

  void forgetNearby(String fingerprint) {
    final response = using((arena) {
      final key = fingerprint.toNativeUtf8(allocator: arena);
      return _read(_nearbyForget(_handle, key)) as Map<String, dynamic>;
    });
    _check(response);
  }

  StartedTransfer _start(_Command command, Map<String, Object?> request) {
    final response = _command(command, request);
    final attempt = response['transfer'] as Map<String, dynamic>;
    return (
      transferId: attempt['transfer_id'] as String,
      attemptId: attempt['attempt_id'] as String
    );
  }

  Map<String, dynamic> _command(
      _Command command, Map<String, Object?> request) {
    final response = using((arena) {
      final input = jsonEncode(request).toNativeUtf8(allocator: arena);
      return _read(command(_handle, input)) as Map<String, dynamic>;
    });
    return _check(response);
  }

  static Map<String, dynamic> _check(Map<String, dynamic> response) {
    final error = response['error'] as Map<String, dynamic>?;
    if (error != null) {
      throw EngineException(error['message'] as String);
    }
    return response;
  }

  List<Map<String, dynamic>> poll() =>
      (_read(_poll(_handle, 64)) as List<dynamic>).cast<Map<String, dynamic>>();

  bool cancel(String transferId) => using((arena) {
        final id = transferId.toNativeUtf8(allocator: arena);
        return _cancel(_handle, id) != 0;
      });

  bool respondPairingCode(String requestId, String code) => using((arena) {
        final call = nativeLibrary.lookupFunction<
            Int32 Function(Uint64, Pointer<Utf8>, Pointer<Utf8>),
            int Function(int, Pointer<Utf8>,
                Pointer<Utf8>)>('CrocEngineReplyPairingCode');
        return call(_handle, requestId.toNativeUtf8(allocator: arena),
                code.toNativeUtf8(allocator: arena)) !=
            0;
      });

  bool respond(String requestId, bool accept, {bool trust = false}) =>
      using((arena) {
        final id = requestId.toNativeUtf8(allocator: arena);
        return (trust
                ? _trust(_handle, id)
                : _consent(_handle, id, accept ? 1 : 0)) !=
            0;
      });

  void close() {
    if (_closed) return;
    _closed = true;
    _destroy(_handle);
  }

  Object? _read(Pointer<Utf8> response) {
    if (response == nullptr) {
      throw const EngineException('Engine không phản hồi.');
    }
    try {
      return jsonDecode(response.toDartString());
    } finally {
      _free(response);
    }
  }
}

NearbyStatus _startNearby(String path, int handle, String name,
    String destination, Map<String, Object?> relay, bool media) {
  final library = DynamicLibrary.open(path);
  final start =
      library.lookupFunction<_CommandNative, _Command>('CrocEngineNearbyStart');
  final free = library.lookupFunction<Void Function(Pointer<Utf8>),
      void Function(Pointer<Utf8>)>('CrocEngineFreeString');
  return using((arena) {
    final input = jsonEncode({
      'name': name,
      'destination': destination,
      'relay': relay,
      'media': media
    }).toNativeUtf8(allocator: arena);
    final pointer = start(handle, input);
    try {
      final response = Engine._check(
          jsonDecode(pointer.toDartString()) as Map<String, dynamic>);
      return (
        credentialMode: response['credential_mode'] as String,
        wifiDirectStatus: response['wifi_direct_status'] as String,
        bleStatus: response['ble_status'] as String,
      );
    } finally {
      free(pointer);
    }
  });
}

PartialUsage _managePartials(
    String path, int handle, String directory, bool clear) {
  final library = DynamicLibrary.open(path);
  final command = library
      .lookupFunction<_CommandNative, _Command>('CrocEngineNearbyPartials');
  final free = library.lookupFunction<Void Function(Pointer<Utf8>),
      void Function(Pointer<Utf8>)>('CrocEngineFreeString');
  return using((arena) {
    final input = jsonEncode({'directory': directory, 'clear': clear})
        .toNativeUtf8(allocator: arena);
    final pointer = command(handle, input);
    try {
      final result = Engine._check(
          jsonDecode(pointer.toDartString()) as Map<String, dynamic>);
      return (
        sets: result['sets'] as int,
        files: result['files'] as int,
        bytes: result['bytes'] as int
      );
    } finally {
      free(pointer);
    }
  });
}

Map<String, dynamic> _savedCommandWorker(
    String path, int handle, Map<String, Object?> request) {
  final lib = DynamicLibrary.open(path);
  final call =
      lib.lookupFunction<_CommandNative, _Command>('CrocEngineSavedCommand');
  final free = lib.lookupFunction<Void Function(Pointer<Utf8>),
      void Function(Pointer<Utf8>)>('CrocEngineFreeString');
  final input = jsonEncode(request).toNativeUtf8();
  try {
    final p = call(handle, input);
    try {
      final result = jsonDecode(p.toDartString()) as Map<String, dynamic>;
      if (result['error'] != null) {
        throw EngineException((result['error'] as Map)['message'] as String);
      }
      return result;
    } finally {
      free(p);
    }
  } finally {
    malloc.free(input);
  }
}
