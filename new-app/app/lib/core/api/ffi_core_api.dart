import 'dart:async';
import 'dart:convert';
import 'dart:ffi';
import 'dart:io';

import 'package:ffi/ffi.dart';
import 'package:path/path.dart' as p;

import '../models/transfer_models.dart';
import 'core_api.dart';

typedef _NoArgStrNative = Pointer<Utf8> Function();
typedef _NoArgStrDart = Pointer<Utf8> Function();

typedef _StrArgStrNative = Pointer<Utf8> Function(Pointer<Utf8>);
typedef _StrArgStrDart = Pointer<Utf8> Function(Pointer<Utf8>);

typedef _StrArgIntNative = Int32 Function(Pointer<Utf8>);
typedef _StrArgIntDart = int Function(Pointer<Utf8>);

typedef _IntArgStrNative = Pointer<Utf8> Function(Int32);
typedef _IntArgStrDart = Pointer<Utf8> Function(int);

typedef _FreeStrNative = Void Function(Pointer<Utf8>);
typedef _FreeStrDart = void Function(Pointer<Utf8>);

class FfiCoreApi implements CoreApi {
  static const int expectedApiVersion = 1;

  DynamicLibrary? _lib;
  _NoArgStrDart? _appCoreVersion;
  _StrArgStrDart? _appCoreInit;
  _NoArgStrDart? _appCoreShutdown;
  _StrArgStrDart? _transferSendByCode;
  _StrArgStrDart? _transferReceiveByCode;
  _StrArgIntDart? _transferCancel;
  _IntArgStrDart? _eventsPoll;
  _StrArgStrDart? _appCoreQRCode;
  _StrArgStrDart? _appCoreWebReceiveURL;
  _NoArgStrDart? _appCoreGenerateCode;
  _StrArgStrDart? _discoveryStart;
  _NoArgStrDart? _discoveryStop;
  _NoArgStrDart? _discoveryPeers;
  _IntArgStrDart? _appCoreCapabilities;
  _StrArgStrDart? _transferSendToPeer;
  _FreeStrDart? _freeString;

  final StreamController<EventEnvelope> _eventController =
      StreamController<EventEnvelope>.broadcast();
  Timer? _pollTimer;
  bool _initialized = false;
  String? _initError;

  @override
  Stream<EventEnvelope> get events => _eventController.stream;

  @override
  bool get isInitialized => _initialized;

  @override
  String? get initError => _initError;

  @override
  Future<void> init() async {
    if (_initialized) return;
    try {
      _lib = _openLibrary();
      _bindSymbols(_lib!);

      final versionJson = _takeString(_appCoreVersion!());
      final versionMap = jsonDecode(versionJson) as Map<String, dynamic>;
      final apiVer = (versionMap['api_version'] as num?)?.toInt() ?? 0;
      if (apiVer != expectedApiVersion) {
        throw CoreException(CoreError(
          code: 'unsupported_capability',
          message:
              'Backend C ABI version $apiVer does not match expected $expectedApiVersion',
          retryable: false,
        ));
      }

      final initPayload = jsonEncode({'expected_api_version': expectedApiVersion});
      final initResp = _callWithString(_appCoreInit!, initPayload);
      _checkErrorResponse(initResp);

      _initialized = true;
      _initError = null;
      _pollTimer = Timer.periodic(
        const Duration(milliseconds: 100),
        (_) => _pollBatch(),
      );
    } catch (e) {
      _initialized = false;
      _initError = e.toString();
      rethrow;
    }
  }

  DynamicLibrary _openLibrary() {
    if (Platform.isWindows) {
      final exeDir = p.dirname(Platform.resolvedExecutable);
      final candidates = [
        p.join(exeDir, 'core.dll'),
        p.join(Directory.current.path, 'core.dll'),
      ];
      for (final c in candidates) {
        if (File(c).existsSync()) {
          return DynamicLibrary.open(c);
        }
      }
      return DynamicLibrary.open('core.dll');
    }
    if (Platform.isLinux) {
      final exeDir = p.dirname(Platform.resolvedExecutable);
      final candidate = p.join(exeDir, 'lib', 'libcore.so');
      if (File(candidate).existsSync()) {
        return DynamicLibrary.open(candidate);
      }
      return DynamicLibrary.open('libcore.so');
    }
    if (Platform.isAndroid) {
      return DynamicLibrary.open('libcore.so');
    }
    throw UnsupportedError('Unsupported OS: ${Platform.operatingSystem}');
  }

  void _bindSymbols(DynamicLibrary lib) {
    _appCoreVersion =
        lib.lookupFunction<_NoArgStrNative, _NoArgStrDart>('AppCoreVersion');
    _appCoreInit =
        lib.lookupFunction<_StrArgStrNative, _StrArgStrDart>('AppCoreInit');
    _appCoreShutdown =
        lib.lookupFunction<_NoArgStrNative, _NoArgStrDart>('AppCoreShutdown');
    _transferSendByCode = lib.lookupFunction<_StrArgStrNative, _StrArgStrDart>(
        'TransferSendByCode');
    _transferReceiveByCode =
        lib.lookupFunction<_StrArgStrNative, _StrArgStrDart>(
            'TransferReceiveByCode');
    _transferCancel =
        lib.lookupFunction<_StrArgIntNative, _StrArgIntDart>('TransferCancel');
    _eventsPoll =
        lib.lookupFunction<_IntArgStrNative, _IntArgStrDart>('EventsPoll');
    _appCoreQRCode =
        lib.lookupFunction<_StrArgStrNative, _StrArgStrDart>('AppCoreQRCode');
    _appCoreWebReceiveURL =
        lib.lookupFunction<_StrArgStrNative, _StrArgStrDart>(
            'AppCoreWebReceiveURL');
    _appCoreGenerateCode =
        lib.lookupFunction<_NoArgStrNative, _NoArgStrDart>(
            'AppCoreGenerateCode');
    _discoveryStart =
        lib.lookupFunction<_StrArgStrNative, _StrArgStrDart>('DiscoveryStart');
    _discoveryStop =
        lib.lookupFunction<_NoArgStrNative, _NoArgStrDart>('DiscoveryStop');
    _discoveryPeers =
        lib.lookupFunction<_NoArgStrNative, _NoArgStrDart>('DiscoveryPeers');
    _appCoreCapabilities =
        lib.lookupFunction<_IntArgStrNative, _IntArgStrDart>(
            'AppCoreCapabilities');
    _transferSendToPeer =
        lib.lookupFunction<_StrArgStrNative, _StrArgStrDart>(
            'TransferSendToPeer');
    _freeString =
        lib.lookupFunction<_FreeStrNative, _FreeStrDart>('AppCoreFreeString');
  }

  void _pollBatch() {
    if (!_initialized || _eventsPoll == null) return;
    final raw = _takeString(_eventsPoll!(32));
    if (raw.isEmpty || raw == '[]') return;
    final list = jsonDecode(raw) as List<dynamic>;
    for (final item in list) {
      if (item is Map<String, dynamic>) {
        _eventController.add(EventEnvelope.fromJson(item));
      }
    }
  }

  @override
  Future<void> shutdown() async {
    _pollTimer?.cancel();
    _pollTimer = null;
    if (_initialized && _appCoreShutdown != null) {
      _takeString(_appCoreShutdown!());
    }
    _initialized = false;
    await _eventController.close();
  }

  @override
  Future<TransferStartResult> sendByCode({
    required List<String> paths,
    String? textContent,
    bool sendingText = false,
    String? codePhrase,
    String? tempDir,
    String? relayAddress,
    String? relayPorts,
    String? relayPassword,
    bool onlyLocal = false,
    bool zipFolder = false,
  }) async {
    _ensureInit();
    final req = jsonEncode({
      'paths': paths,
      if (textContent != null) 'text_content': textContent,
      'sending_text': sendingText,
      if (codePhrase != null && codePhrase.isNotEmpty) 'code_phrase': codePhrase,
      if (tempDir != null && tempDir.isNotEmpty) 'temp_dir': tempDir,
      if (relayAddress != null && relayAddress.isNotEmpty)
        'relay_address': relayAddress,
      if (relayPorts != null && relayPorts.isNotEmpty) 'relay_ports': relayPorts,
      if (relayPassword != null && relayPassword.isNotEmpty)
        'relay_password': relayPassword,
      'only_local': onlyLocal,
      'zip_folder': zipFolder,
    });
    final resp = _callWithString(_transferSendByCode!, req);
    final map = _checkErrorResponse(resp);
    return TransferStartResult(
      transferId: map['transfer_id'] as String,
      attemptId: map['attempt_id'] as String,
    );
  }

  @override
  Future<TransferStartResult> receiveByCode({
    required String codePhrase,
    required String outputDir,
    String? relayAddress,
    String? relayPorts,
    String? relayPassword,
    bool onlyLocal = false,
  }) async {
    _ensureInit();
    final req = jsonEncode({
      'code_phrase': codePhrase,
      'output_dir': outputDir,
      if (relayAddress != null && relayAddress.isNotEmpty)
        'relay_address': relayAddress,
      if (relayPorts != null && relayPorts.isNotEmpty) 'relay_ports': relayPorts,
      if (relayPassword != null && relayPassword.isNotEmpty)
        'relay_password': relayPassword,
      'only_local': onlyLocal,
    });
    final resp = _callWithString(_transferReceiveByCode!, req);
    final map = _checkErrorResponse(resp);
    return TransferStartResult(
      transferId: map['transfer_id'] as String,
      attemptId: map['attempt_id'] as String,
    );
  }

  @override
  Future<bool> cancelTransfer(String transferId) async {
    _ensureInit();
    final ptr = transferId.toNativeUtf8();
    try {
      return _transferCancel!(ptr) == 1;
    } finally {
      calloc.free(ptr);
    }
  }

  @override
  Future<QrMatrix?> encodeQr(String text) async {
    _ensureInit();
    final resp = _callWithString(_appCoreQRCode!, text);
    final map = _checkErrorResponse(resp);
    return QrMatrix.fromJson(map);
  }

  @override
  Future<String> webReceiveUrl(String code) async {
    _ensureInit();
    return _callWithString(_appCoreWebReceiveURL!, code);
  }

  @override
  Future<String> generateShareCode() async {
    _ensureInit();
    return _takeString(_appCoreGenerateCode!());
  }

  @override
  Future<void> startDiscovery(String displayName) async {
    _ensureInit();
    final resp = _callWithString(_discoveryStart!, displayName);
    _checkErrorResponse(resp);
  }

  @override
  Future<void> stopDiscovery() async {
    if (!_initialized || _discoveryStop == null) return;
    _takeString(_discoveryStop!());
  }

  @override
  Future<List<NearbyPeer>> listPeers() async {
    if (!_initialized || _discoveryPeers == null) return const [];
    final raw = _takeString(_discoveryPeers!());
    if (raw.isEmpty || raw == '[]') return const [];
    final list = jsonDecode(raw) as List<dynamic>;
    return list
        .whereType<Map<String, dynamic>>()
        .map(NearbyPeer.fromJson)
        .toList();
  }

  @override
  Future<List<RuntimeCapability>> getCapabilities({
    bool offlineOnly = false,
  }) async {
    if (!_initialized || _appCoreCapabilities == null) return const [];
    final raw = _takeString(_appCoreCapabilities!(offlineOnly ? 1 : 0));
    if (raw.isEmpty || raw == '[]') return const [];
    final list = jsonDecode(raw) as List<dynamic>;
    return list
        .whereType<Map<String, dynamic>>()
        .map(RuntimeCapability.fromJson)
        .toList();
  }

  @override
  Future<TransferStartResult> sendToPeer({
    required NearbyPeer peer,
    required List<String> paths,
    bool offlineOnly = false,
    String? relayAddress,
    String? relayPorts,
    String? relayPassword,
  }) async {
    _ensureInit();
    final req = jsonEncode({
      if (peer.peerId != null) 'peer_id': peer.peerId,
      if (peer.lanAddr != null) 'lan_addr': peer.lanAddr,
      if (peer.bleAddress != null) 'classic_addr': peer.bleAddress,
      'paths': paths,
      'offline_only': offlineOnly,
      if (relayAddress != null && relayAddress.isNotEmpty)
        'relay_address': relayAddress,
      if (relayPorts != null && relayPorts.isNotEmpty) 'relay_ports': relayPorts,
      if (relayPassword != null && relayPassword.isNotEmpty)
        'relay_password': relayPassword,
    });
    final resp = _callWithString(_transferSendToPeer!, req);
    final map = _checkErrorResponse(resp);
    return TransferStartResult(
      transferId: map['transfer_id'] as String,
      attemptId: map['attempt_id'] as String,
    );
  }

  void _ensureInit() {
    if (!_initialized) {
      throw CoreException(CoreError(
        code: 'internal_error',
        message: _initError ?? 'Core is not initialized',
        retryable: false,
      ));
    }
  }

  String _callWithString(_StrArgStrDart fn, String arg) {
    final ptr = arg.toNativeUtf8();
    try {
      return _takeString(fn(ptr));
    } finally {
      calloc.free(ptr);
    }
  }

  String _takeString(Pointer<Utf8> ptr) {
    if (ptr == nullptr) return '';
    try {
      return ptr.toDartString();
    } finally {
      _freeString?.call(ptr);
    }
  }

  Map<String, dynamic> _checkErrorResponse(String jsonStr) {
    final map = jsonDecode(jsonStr) as Map<String, dynamic>;
    if (map['error'] is Map<String, dynamic>) {
      throw CoreException(
        CoreError.fromJson(map['error'] as Map<String, dynamic>),
      );
    }
    return map;
  }
}
