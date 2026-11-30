import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'engine.dart';
import 'platform_files.dart';
import 'media.dart';
import 'radio_requirements.dart';
import 'saved_push.dart';

enum TransferDirection { send, receive }

enum NearbyConnectionMethod { lan, bleWiFiDirect }

class TransferJob {
  TransferJob(this.direction, this.request, this.id, this.attemptId);

  final TransferDirection direction;
  // Requests are available for retry while this instance of the app is open.
  final Map<String, Object?> request;
  final String id;
  final String attemptId;
  String state = 'preparing';
  String? code;
  String? error;
  String? text;
  String? destination;
  String route = 'croc_code';
  String? peerKind;
  int bytesDone = 0;
  int bytesTotal = 0;
  int resumedBytes = 0;
  double speed = 0;
  int skippedCount = 0;
  List<String> skippedPaths = const [];
  DateTime? finishedAt;

  bool get terminal => finishedAt != null;
  Duration? get estimatedRemaining {
    final remaining = bytesTotal - bytesDone;
    if (terminal ||
        state != 'transferring' ||
        remaining <= 0 ||
        !speed.isFinite ||
        speed <= 0 ||
        bytesDone <= resumedBytes) {
      return null;
    }
    final seconds = remaining / speed;
    if (!seconds.isFinite || seconds > 31536000) return null;
    return Duration(seconds: seconds.ceil());
  }

  Map<String, dynamic>? consent;
}

class TransferHistory {
  const TransferHistory(this.direction, this.state, this.bytes, this.at,
      {this.destination, this.peerKind});

  factory TransferHistory.fromJson(Map<String, dynamic> json) =>
      TransferHistory(
        TransferDirection.values.byName(json['direction'] as String),
        json['state'] as String,
        json['bytes'] as int,
        DateTime.parse(json['at'] as String),
        destination: json['destination'] as String?,
        peerKind: json['peer_kind'] as String?,
      );

  final TransferDirection direction;
  final String state;
  final int bytes;
  final DateTime at;
  final String? destination;
  final String? peerKind;

  Map<String, Object?> toJson() => {
        'direction': direction.name,
        'state': state,
        'bytes': bytes,
        'at': at.toIso8601String(),
        if (destination != null) 'destination': destination,
        if (peerKind != null) 'peer_kind': peerKind,
      };
}

typedef NearbyPeer = ({String token, String name, String link});

class Transfers extends ChangeNotifier {
  Transfers(this.preferences) {
    for (final entry in preferences.getStringList(_historyKey) ?? <String>[]) {
      try {
        history.add(
          TransferHistory.fromJson(jsonDecode(entry) as Map<String, dynamic>),
        );
      } on Object {
        // An invalid saved entry does not prevent restoring the others.
      }
    }
    open();
  }

  static const _historyKey = 'transfer_history';
  final SharedPreferences preferences;
  final List<TransferHistory> history = [];
  final Set<String> _notifiedSavedOffers = {};
  Map<String, dynamic> savedDevices = {};
  Future<Map<String, dynamic>> savedAction(Map<String, Object?> request) async {
    if (_engine == null) throw const EngineException('Engine chưa sẵn sàng.');
    final result = await _engine!.savedCommand(request);
    savedDevices = _engine!.savedStatus();
    notifyListeners();
    return result;
  }

  Future<void> pairSaved(String code) async {
    if (busy || _engine == null) {
      throw const EngineException('Một tác vụ khác đang chạy.');
    }
    final result =
        _engine!.savedCommandSync({'operation': 'pair', 'code': code.trim()});
    final started = result['transfer'] as Map<String, dynamic>;
    job = TransferJob(
        code.trim().isEmpty
            ? TransferDirection.send
            : TransferDirection.receive,
        {'saved_pair': true},
        started['transfer_id'] as String,
        started['attempt_id'] as String);
    notifyListeners();
  }

  Future<void> renameSaved(String name) async {
    await savedAction({'operation': 'name', 'name': name});
    await preferences.setString('device_name', name.trim());
    notifyListeners();
  }

  Future<void> retrySavedPublication(String request) async {
    if (busy || _engine == null) return;
    final rows =
        (savedDevices['jobs'] as List? ?? []).cast<Map<String, dynamic>>();
    final row = rows.firstWhere((r) => r['request_id'] == request);
    if (row['incoming'] != true ||
        row['published'] == true ||
        !{'received', 'completed', 'save_failed'}.contains(row['state']) ||
        row['attempt_id'] == null) {
      throw const EngineException('Bản nhận chưa sẵn sàng để lưu lại.');
    }
    job = TransferJob(TransferDirection.receive, {'saved_request_id': request},
        row['transfer_id'] as String, row['attempt_id'] as String);
    _engine!.savedCommandSync({'operation': 'recover', 'request_id': request});
    notifyListeners();
  }

  Engine? _engine;
  MediaController? media;
  final Set<String> mediaPeers = {};
  bool _foregroundBusy = false;
  Timer? _timer;
  TransferJob? job;
  String? engineError;
  bool nearbyActive = false;
  bool nearbyChanging = false;
  bool discoveryRefreshing = false;
  String? nearbyCredentialMode;
  String? wifiDirectStatus;
  String? wifiDirectHostStatus;
  String? wifiDirectNameStatus;
  String? bleStatus;
  String? discoveryError;
  String? bluetoothRadioStatus;
  bool get bleWiFiDirectReady =>
      radioProbeError == null &&
      const ['available', 'scan_only', 'advertise_only'].contains(bleStatus) &&
      wifiDirectStatus == 'available' &&
      missingRadioRequirements.every((issue) => !issue.blocking);
  final Map<String, bool> peerWiFiDirectSupport = {};
  Map<String, dynamic> radioState = const {};
  String? radioProbeError;
  bool _radioRefreshing = false;
  List<RadioRequirement> get missingRadioRequirements => [
        ...radioRequirements(
            android: AppPlatform.isAndroid,
            native: radioState,
            bluetoothRadio: bluetoothRadioStatus,
            ble: bleStatus,
            wifiDirect: wifiDirectStatus,
            wifiDirectHost: wifiDirectHostStatus,
            wifiDirectName: wifiDirectNameStatus),
        if (radioProbeError != null)
          const RadioRequirement(
              'probe',
              'Chưa kiểm tra được trạng thái kết nối',
              'Thử kiểm tra lại Bluetooth, Wi-Fi và quyền của ứng dụng.',
              action: 'retry',
              actionLabel: 'Kiểm tra lại'),
      ];
  List<NearbyPeer> peers = const [];
  Map<String, dynamic>? connection;
  String? lastReceivedText;
  bool get connecting => busy && job?.request['connection'] == true;
  bool get peerBusy => connection?['remote_busy'] == true;
  int _discoveryTicks = 0;
  int _mediaTicks = 0;
  bool get busy => job != null && !job!.terminal;
  bool get ready => _engine != null;

  String get destination =>
      preferences.getString('destination') ?? AppPlatform.defaultDestination;
  String get address => preferences.getString('relay_address') ?? '';
  String get deviceName {
    final saved = preferences.getString('device_name')?.trim();
    return saved == null || saved.isEmpty || saved == 'Croc Nearby'
        ? AppPlatform.deviceName
        : saved;
  }

  bool get localOnly => true;
  bool get preferWiFiDirect =>
      preferences.getBool('prefer_wifi_direct') ?? false;
  // Kept in memory until an OS credential-store provider is available.
  String relayPassword = '';

  void open() {
    if (_engine != null) return;
    try {
      _engine = Engine.open();
      media = MediaController(_engine!.nativeHandle, _engine!.nativeLibrary);
      media!.addListener(notifyListeners);
      engineError = null;
      _timer =
          Timer.periodic(const Duration(milliseconds: 125), (_) => _poll());
      unawaited(refreshRadioRequirements());
      unawaited(_initializeSaved());
    } on Object catch (error) {
      engineError = error.toString();
    }
    notifyListeners();
  }

  Future<void> _initializeSaved() async {
    try {
      await nativeChannel.invokeMethod('attach', _engine!.nativeHandle);
      await _engine!.savedCommand({
        'operation': 'initialize',
        'name': deviceName,
        'directory': engineDestination,
        if (AppPlatform.paths?['device_binding'] != null)
          'binding': AppPlatform.paths!['device_binding']
      });
      try {
        final config =
            _engine!.savedStatus()['firebase'] as Map<String, dynamic>? ?? {};
        await SavedPush.initialize(config);
        final token = await SavedPush.token();
        if (token.isNotEmpty) {
          await _engine!.savedCommand({
            'operation': 'configure',
            'token': token,
            'platform': 'android'
          });
        }
      } on Object catch (e) {
        debugPrint('FCM chưa sẵn sàng: ${e.runtimeType}');
      }
    } on Object catch (e) {
      _engine?.savedInitializationError = e.toString();
    }
  }

  Map<String, Object?> _relay() => {'local_only': true};
  Map<String, Object?> _codeRelay() => {'relay_only': true};

  void send({List<String> paths = const [], String text = ''}) =>
      _start(TransferDirection.send, {
        'paths': paths,
        'text': text,
        'relay': _codeRelay(),
      });

  Future<bool> ensureReceiveDirectory() async {
    final current = preferences.getString('destination');
    if (preferences.getBool('receive_directory_selected') == true &&
        current != null &&
        await AppPlatform.canReceiveInto(current)) {
      return true;
    }
    final chosen = await getDirectoryPath();
    if (chosen == null) return false;
    await preferences.setString('destination', chosen);
    await preferences.setBool('receive_directory_selected', true);
    notifyListeners();
    return true;
  }

  String get engineDestination =>
      AppPlatform.isAndroid ? AppPlatform.defaultDestination : destination;

  Future<void> setNearby(bool enabled) async {
    final engine = _engine;
    if (engine == null || enabled == nearbyActive || nearbyChanging) return;
    nearbyChanging = true;
    notifyListeners();
    try {
      if (enabled) {
        await media?.ready;
        await AppPlatform.setNearby(true);
        final status = await engine.startNearby(
            deviceName, engineDestination, _relay(),
            media: media?.available ?? false);
        nearbyCredentialMode = status.credentialMode;
        wifiDirectStatus = status.wifiDirectStatus;
        bleStatus = status.bleStatus;
      } else {
        engine.stopNearby();
        await AppPlatform.setNearby(false);
        peers = const [];
        discoveryError = null;
        connection = null;
        lastReceivedText = null;
      }
      nearbyActive = enabled;
      unawaited(refreshRadioRequirements());
    } finally {
      nearbyChanging = false;
      if (!_disposed) notifyListeners();
    }
  }

  Future<void> refreshNearby() async {
    if (!ready ||
        nearbyChanging ||
        discoveryRefreshing ||
        busy ||
        connection != null) {
      return;
    }
    discoveryRefreshing = true;
    notifyListeners();
    try {
      if (nearbyActive) await setNearby(false);
      await setNearby(true);
      await refreshRadioRequirements();
    } finally {
      discoveryRefreshing = false;
      if (!_disposed) notifyListeners();
    }
  }

  List<Map<String, dynamic>> get trustedPeers => _engine?.nearbyTrusted() ?? [];

  void forgetPeer(String fingerprint) {
    _engine?.forgetNearby(fingerprint);
    notifyListeners();
  }

  Future<PartialUsage> managePartials(String directory, {bool clear = false}) {
    final engine = _engine;
    if (engine == null) throw const EngineException('Engine chưa sẵn sàng.');
    return engine.managePartials(directory, clear: clear);
  }

  void sendNearby(List<String> paths, String token,
      {String text = '', bool waitForPeer = false}) {
    if (connection == null || connection!['peer_token'] != token) {
      throw const EngineException('Kết nối thiết bị trước khi gửi nội dung.');
    }
    if (peerBusy) throw const EngineException('Thiết bị kia đang truyền.');
    _start(TransferDirection.send, {
      'paths': paths,
      'peer_token': token,
      'text': text,
      'wait_for_peer': waitForPeer,
      'prefer_wifi_direct': preferWiFiDirect,
      'relay': _relay()
    });
  }

  void connectNearby(String token, {required NearbyConnectionMethod method}) {
    if (!ready || busy || connection != null) {
      throw const EngineException('Chưa thể mở kết nối mới.');
    }
    final direct = method == NearbyConnectionMethod.bleWiFiDirect;
    if (direct && missingRadioRequirements.isNotEmpty) {
      final issue = missingRadioRequirements.first;
      throw EngineException('${issue.title}. ${issue.description}');
    }
    final attempt = _engine!.connectNearby(token,
        controlRoute: direct ? 'ble_wifi_direct' : 'lan',
        preferWiFiDirect: direct);
    job = TransferJob(TransferDirection.send, {'connection': true},
        attempt.transferId, attempt.attemptId)
      ..route = 'peer_connection';
    _syncService();
    notifyListeners();
  }

  void disconnectNearby() {
    if (busy) {
      throw const EngineException('Dừng tác vụ trước khi ngắt kết nối.');
    }
    _engine?.disconnectNearby();
    connection = null;
    lastReceivedText = null;
    _syncService();
    notifyListeners();
  }

  Future<void> receiveNearby(String token, String directory) async {
    if (!await ensureReceiveDirectory()) return;
    _start(TransferDirection.receive, {
      'peer_token': token,
      'directory': AppPlatform.isAndroid
          ? '$engineDestination/manual-${DateTime.now().microsecondsSinceEpoch}'
          : destination,
      'relay': _relay(),
    });
  }

  Future<void> receive(String code, String directory) async {
    if (!await ensureReceiveDirectory()) return;
    _start(TransferDirection.receive, {
      'code': code,
      'directory': AppPlatform.isAndroid
          ? '$engineDestination/code-${DateTime.now().microsecondsSinceEpoch}'
          : destination,
      'relay': _codeRelay(),
    });
  }

  void startMedia(String token) {
    if (connection == null || connection!['peer_token'] != token) {
      throw const EngineException(
          'Hãy kết nối thiết bị trước khi chia sẻ màn hình.');
    }
    if (busy) throw const EngineException('Đang có tác vụ truyền.');
    final attempt = _engine!.startMedia(token);
    job = TransferJob(TransferDirection.send, const {'media': true},
        attempt.transferId, attempt.attemptId)
      ..route = 'quic_udp_lan';
    _syncService();
    notifyListeners();
  }

  void _syncService() {
    final active = busy || connection != null;
    if (_foregroundBusy == active) return;
    _foregroundBusy = active;
    unawaited(AppPlatform.setBusy(active).catchError((Object _) {}));
  }

  void onResumed() {
    unawaited(refreshRadioRequirements());
    if (busy || connection != null) {
      _foregroundBusy = false;
      _syncService();
    }
  }

  Future<void> refreshRadioRequirements() async {
    if (_radioRefreshing || _disposed) return;
    _radioRefreshing = true;
    try {
      final state = await AppPlatform.radioRequirements();
      if (_disposed) return;
      final changed = !mapEquals(state, radioState) || radioProbeError != null;
      radioState = state;
      radioProbeError = null;
      if (changed) notifyListeners();
    } on Object catch (error) {
      if (!_disposed && radioProbeError != error.toString()) {
        radioProbeError = error.toString();
        notifyListeners();
      }
    } finally {
      _radioRefreshing = false;
    }
  }

  Future<void> resolveRadioRequirement(String action) async {
    if (action != 'retry') await AppPlatform.openRadioSettings(action);
    if ((action == 'retry' || action == 'p2p_setup') &&
        nearbyActive &&
        !busy &&
        connection == null) {
      await setNearby(false);
      await setNearby(true);
    }
    await refreshRadioRequirements();
  }

  void _start(TransferDirection direction, Map<String, Object?> request) {
    final engine = _engine;
    if (engine == null) throw const EngineException('Engine chưa sẵn sàng.');
    if (busy) throw const EngineException('Đang có tác vụ truyền.');
    final nearby = request.containsKey('peer_token');
    final attempt = nearby
        ? direction == TransferDirection.send
            ? engine.sendNearby(request)
            : engine.receiveNearby(request)
        : switch (direction) {
            TransferDirection.send => engine.send(request),
            TransferDirection.receive => engine.receive(request),
          };
    job = TransferJob(direction, request, attempt.transferId, attempt.attemptId)
      ..route = nearby ? 'nearby' : 'croc_code';
    _syncService();
    notifyListeners();
  }

  void retry() {
    final last = job;
    if (last == null || !last.terminal || last.request.isEmpty) return;
    _start(last.direction, {
      ...last.request,
      'relay': _relay(),
      if (last.request.containsKey('peer_token')) 'retry_transfer_id': last.id,
    });
  }

  void stopSharing() {
    // Only retire this media attempt. Keep the accepted device session and
    // its transport alive so either side can send files or share again.
    media?.stop();
    if (busy &&
        (job!.request['media'] == true || job!.route == 'quic_udp_lan')) {
      _engine?.cancel(job!.id);
    }
  }

  void cancel() {
    if (busy) _engine?.cancel(job!.id);
  }

  bool respondPairingCode(String code) {
    final active = job;
    final request = active?.consent;
    if (request == null) return false;
    if (_engine?.respondPairingCode(request['request_id'] as String, code) !=
        true) {
      return false;
    }
    active!.consent = null;
    notifyListeners();
    return true;
  }

  void respond(bool accept, {bool trust = false}) {
    final active = job;
    final request = active?.consent;
    if (request == null) return;
    _engine?.respond(request['request_id'] as String, accept, trust: trust);
    active!.consent = null;
    notifyListeners();
  }

  Future<void> saveSettings(String directory, String relay, String password,
      bool offline, String name,
      {bool preferWiFiDirect = false}) async {
    final restartNearby = nearbyActive &&
        (directory != destination ||
            name != deviceName ||
            relay != address ||
            password != relayPassword ||
            offline != localOnly);
    if (restartNearby) await setNearby(false);
    await preferences.setString('destination', directory);
    await preferences.setBool('receive_directory_selected', true);
    if (name == AppPlatform.deviceName) {
      await preferences.remove('device_name');
    } else {
      await preferences.setString('device_name', name);
    }
    if (_engine != null) await savedAction({'operation': 'name', 'name': name});
    await preferences.setString('relay_address', relay);
    await preferences.setBool('local_only', offline);
    await preferences.setBool('prefer_wifi_direct', preferWiFiDirect);
    relayPassword = password;
    if (restartNearby) await setNearby(true);
    notifyListeners();
  }

  Future<void> clearHistory() async {
    history.clear();
    await preferences.remove(_historyKey);
    notifyListeners();
  }

  final List<Map<String, dynamic>> _pendingSaveEvents = [];

  void _poll() {
    // Do not consume a subsequent receive while its predecessor is still
    // being published through the document provider.
    if (job?.state == 'saving') return;
    final saved = _engine!.savedStatus();
    final savedChanged = jsonEncode(saved) != jsonEncode(savedDevices);
    savedDevices = saved;
    for (final offer in (saved['offers'] as List? ?? [])) {
      final id = (offer as Map)['request_id'] as String;
      if (_notifiedSavedOffers.add(id)) {
        unawaited(AppPlatform.notifySavedOffer(offer['name'] as String));
      }
    }
    final savedActive =
        (saved['active'] ?? saved['recovered']) as Map<String, dynamic>?;
    if (savedActive != null &&
        (savedActive['transfer_id'] != job?.id ||
            savedActive['attempt_id'] != job?.attemptId ||
            savedActive['request_id'] != job?.request['saved_request_id']) &&
        !busy) {
      job = TransferJob(
          savedActive['incoming'] == true
              ? TransferDirection.receive
              : TransferDirection.send,
          {'saved_request_id': savedActive['request_id']},
          savedActive['transfer_id'] as String,
          savedActive['attempt_id'] as String);
      if (saved['active'] == null) {
        _engine!.savedCommandSync(
            {'operation': 'recover', 'request_id': savedActive['request_id']});
      }
    }
    final events = [..._pendingSaveEvents, ..._engine!.poll()];
    _pendingSaveEvents.clear();
    bool updated = events.isNotEmpty || savedChanged;
    if (nearbyActive && ++_discoveryTicks % 8 == 0) {
      unawaited(refreshRadioRequirements());
      final status = _engine!.nearbyStatus();
      if (wifiDirectNameStatus != status['wifi_direct_name_status']) {
        wifiDirectNameStatus = status['wifi_direct_name_status'] as String?;
        updated = true;
      }
      if (wifiDirectHostStatus != status['wifi_direct_host_status']) {
        wifiDirectHostStatus = status['wifi_direct_host_status'] as String?;
        updated = true;
      }
      if (bluetoothRadioStatus != status['bluetooth_radio_status']) {
        bluetoothRadioStatus = status['bluetooth_radio_status'] as String?;
        updated = true;
      }
      final connected = status['connection'] as Map<String, dynamic>?;
      if (!mapEquals(connection, connected)) {
        connection = connected;
        updated = true;
      }
      final discoveryFailure = status['discovery_error'] as String?;
      final nextDiscoveryError =
          discoveryFailure == null || discoveryFailure.isEmpty
              ? null
              : discoveryFailure;
      if (discoveryError != nextDiscoveryError) {
        discoveryError = nextDiscoveryError;
        updated = true;
      }
      if (bleStatus != status['ble_status'] ||
          wifiDirectStatus != status['wifi_direct_status']) {
        bleStatus = status['ble_status'] as String;
        wifiDirectStatus = status['wifi_direct_status'] as String;
        updated = true;
      }
      mediaPeers.clear();
      peerWiFiDirectSupport.clear();
      final next = _engine!.nearbyPeers().map((peer) {
        peerWiFiDirectSupport[peer['discovery_token'] as String] =
            (peer['capabilities'] as int) & 64 != 0;
        if ((peer['capabilities'] as int) & 32 != 0 &&
            peer['lan_addr'] != null) {
          mediaPeers.add(peer['discovery_token'] as String);
        }
        final sources = peer['sources'] as List<dynamic>;
        return (
          token: peer['discovery_token'] as String,
          name: peer['display_name'] as String? ?? '',
          link: [
            if (sources.contains('udp')) 'LAN',
            if (sources.contains('ble')) 'BLE',
          ].join(' · '),
        );
      }).toList()
        ..sort((a, b) {
          final order = a.name.compareTo(b.name);
          return order != 0 ? order : a.token.compareTo(b.token);
        });
      if (!listEquals(next, peers)) {
        peers = next;
        updated = true;
      }
    }
    for (final event in events) {
      if (job?.state == 'saving') {
        _pendingSaveEvents.add(event);
        continue;
      }
      final payload = event['payload'] as Map<String, dynamic>?;
      final type = event['type'];
      if (type == 'connection.connected' || type == 'connection.state') {
        if (connection?['id'] != payload?['id']) lastReceivedText = null;
        connection = payload;
        if (type == 'connection.connected' && event['transfer_id'] == job?.id) {
          job = null;
        }
        continue;
      }
      if (type == 'connection.disconnected') {
        if (connection?['id'] == payload?['id']) {
          connection = null;
          lastReceivedText = null;
        }
        continue;
      }
      if (type == 'transfer.nearby_started' && !busy) {
        job = TransferJob(
            TransferDirection.receive,
            payload?['operation'] == 'connect'
                ? {'connection': true}
                : payload?['operation'] == 'media'
                    ? {'media': true}
                    : const {},
            event['transfer_id'] as String,
            event['attempt_id'] as String)
          ..route = payload!['route'] as String;
      }
      final active = job;
      if (active == null ||
          event['transfer_id'] != active.id ||
          event['attempt_id'] != active.attemptId ||
          active.terminal) {
        continue;
      }
      active.route = payload?['route'] as String? ?? active.route;
      switch (type) {
        case 'media.started':
          active.route = 'quic_udp_lan';
          active.state = 'transferring';
          unawaited(media?.started(payload!['direction'] as String));
        case 'transfer.code_ready':
          active.code = payload!['code_phrase'] as String;
        case 'transfer.state':
          active.state = payload!['state'] as String;
          if ({'pairing_display', 'pairing_input'}
                  .contains(active.consent?['kind']) &&
              {'connecting', 'awaiting_acceptance', 'transferring'}
                  .contains(active.state)) {
            active.consent = null;
          }
        case 'transfer.progress':
          active.bytesDone = payload!['bytes_transferred'] as int;
          active.bytesTotal = payload['bytes_total'] as int;
          active.resumedBytes = payload['resumed_bytes'] as int? ?? 0;
          active.speed = (payload['speed_bps'] as num? ?? 0).toDouble();
          active.state = 'transferring';
        case 'transfer.consent_requested':
          if (payload?['kind'] == 'receive_directory') {
            active.state = 'choosing_directory';
            unawaited(_prepareReceiveDirectory(
                active, payload!['request_id'] as String));
          } else {
            active.consent = payload;
          }
        case 'transfer.sources_skipped':
          active.skippedCount = payload!['count'] as int;
          active.skippedPaths =
              (payload['paths'] as List<dynamic>).cast<String>();
        case 'transfer.completed':
        case 'transfer.failed':
        case 'transfer.cancelled':
          if (type == 'transfer.completed') {
            active.peerKind = payload?['peer_kind'] as String?;
            if (payload?['saved_request_id'] case final String requestId
                when requestId.isNotEmpty) {
              active.request['saved_request_id'] = requestId;
            }
            active.text = payload?['text_content'] as String?;
          }
          if (type == 'transfer.completed' &&
              AppPlatform.isAndroid &&
              active.direction == TransferDirection.receive &&
              (payload?['text_content'] as String? ?? '').isEmpty &&
              (payload?['destination_dir'] as String? ?? '').isNotEmpty &&
              destination.startsWith('content://')) {
            active.state = 'saving';
            active.bytesTotal =
                payload?['bytes_total'] as int? ?? active.bytesTotal;
            active.bytesDone = active.bytesTotal;
            unawaited(_publishReceived(
                active, payload!['destination_dir'] as String));
            break;
          }
          active.state = (type as String).split('.').last;
          active.error =
              (event['error'] as Map<String, dynamic>?)?['message'] as String?;
          active.text = payload?['text_content'] as String?;
          if (active.state == 'completed' &&
              active.direction == TransferDirection.receive &&
              active.text != null) {
            lastReceivedText = active.text;
          }
          active.destination = payload?['destination_dir'] as String?;
          active.peerKind = payload?['peer_kind'] as String?;
          if (payload?['saved_request_id'] case final String requestId
              when requestId.isNotEmpty) {
            active.request['saved_request_id'] = requestId;
          }
          active.bytesTotal =
              payload?['bytes_total'] as int? ?? active.bytesTotal;
          if (active.state == 'completed') active.bytesDone = active.bytesTotal;
          active.finishedAt = DateTime.now();
          active.consent = null;
          active.code = null;
          if (active.route == 'quic_udp_lan') {
            unawaited(media?.ended(active.error));
          }
          if (active.request['connection'] != true &&
              active.request['saved_pair'] != true) {
            _record(active);
          }
      }
    }
    _syncService();
    if (++_mediaTicks % 4 == 0 && media?.state != 'off') {
      media?.update(_engine!.mediaStatus());
    }
    if (updated) notifyListeners();
  }

  Future<void> _prepareReceiveDirectory(
      TransferJob active, String requestId) async {
    try {
      final selected = await ensureReceiveDirectory();
      if (_disposed || !identical(job, active) || active.terminal) return;
      if (!selected) {
        _engine?.respond(requestId, false);
      } else if (_engine?.respondReceiveDirectory(
              requestId, engineDestination) !=
          true) {
        _engine?.respond(requestId, false);
      }
    } on Object catch (error) {
      if (!_disposed && identical(job, active) && !active.terminal) {
        active.error = 'Chưa chọn được thư mục nhận: $error';
        _engine?.respond(requestId, false);
        notifyListeners();
      }
    }
  }

  Future<void> _publishReceived(TransferJob active, String source) async {
    try {
      active.destination = await AppPlatform.publishReceived(
          source, destination,
          requestId: active.request['saved_request_id'] as String?);
      active.state = 'completed';
    } on Object catch (error) {
      active.state = 'failed';
      active.destination = source;
      active.error =
          'Đã nhận dữ liệu nhưng chưa lưu được vào thư mục đã chọn: $error. Bản nhận vẫn được giữ trong Croc để xuất lại.';
    }
    active.finishedAt = DateTime.now();
    _record(active);
    if (!_disposed) {
      _syncService();
      notifyListeners();
    }
  }

  void _record(TransferJob job) {
    final request = job.request['saved_request_id'];
    if (request != null && job.direction == TransferDirection.receive) {
      if (job.state == 'completed') {
        unawaited(savedAction({
          'operation': 'published',
          'request_id': request,
          'directory':
              (job.text?.isNotEmpty ?? false) ? '' : job.destination ?? ''
        }).catchError((Object _) => <String, dynamic>{}));
      } else if (job.error?.startsWith('Đã nhận dữ liệu nhưng chưa lưu') ??
          false) {
        unawaited(savedAction({
          'operation': 'publication_failed',
          'request_id': request,
          'text': job.error
        }).catchError((Object _) => <String, dynamic>{}));
      }
    }
    history.insert(
        0,
        TransferHistory(
          job.direction,
          job.state,
          job.bytesDone,
          job.finishedAt!,
          peerKind: job.peerKind,
          destination: job.direction == TransferDirection.receive &&
                  job.destination != null
              ? job.destination
              : null,
        ));
    if (history.length > 100) history.removeLast();
    unawaited(preferences.setStringList(_historyKey,
        history.map((item) => jsonEncode(item.toJson())).toList()));
  }

  @override
  void dispose() {
    _disposed = true;
    _timer?.cancel();
    media?.removeListener(notifyListeners);
    media?.dispose();
    unawaited(AppPlatform.setBusy(false).catchError((Object _) {}));
    _engine?.close();
    super.dispose();
  }

  bool _disposed = false;
}
