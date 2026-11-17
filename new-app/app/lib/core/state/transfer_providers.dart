import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:path/path.dart' as p;
import 'package:path_provider/path_provider.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../api/core_api.dart';
import '../api/ffi_core_api.dart';
import '../models/transfer_models.dart';

final coreApiProvider = Provider<CoreApi>((ref) {
  final api = FfiCoreApi();
  ref.onDispose(() {
    api.shutdown();
  });
  return api;
});

final coreInitProvider = FutureProvider<bool>((ref) async {
  final api = ref.read(coreApiProvider);
  await api.init();
  return api.isInitialized;
});

class SettingsNotifier extends Notifier<AppSettings> {
  static const _kDisplayName = 'settings.display_name';
  static const _kSaveDir = 'settings.save_dir';
  static const _kRelayAddr = 'settings.relay_addr';
  static const _kRelayPorts = 'settings.relay_ports';
  static const _kRelayPass = 'settings.relay_pass';
  static const _kOnlyLocal = 'settings.only_local';

  @override
  AppSettings build() {
    _load();
    return const AppSettings();
  }

  Future<void> _load() async {
    final prefs = await SharedPreferences.getInstance();
    var saveDir = prefs.getString(_kSaveDir) ?? '';
    if (saveDir.isEmpty) {
      saveDir = await _resolveDefaultSaveDir();
    }
    state = AppSettings(
      displayName: prefs.getString(_kDisplayName) ?? 'Thiết bị của tôi',
      defaultSaveDir: saveDir,
      relayAddress: prefs.getString(_kRelayAddr) ?? '',
      relayPorts: prefs.getString(_kRelayPorts) ?? '',
      relayPassword: prefs.getString(_kRelayPass) ?? '',
      onlyLocal: prefs.getBool(_kOnlyLocal) ?? false,
    );
  }

  Future<String> _resolveDefaultSaveDir() async {
    try {
      final dl = await getDownloadsDirectory();
      if (dl != null) return p.join(dl.path, 'CrocNearby');
    } catch (_) {}
    final docs = await getApplicationDocumentsDirectory();
    return p.join(docs.path, 'CrocNearby');
  }

  Future<void> update(AppSettings next) async {
    state = next;
    final prefs = await SharedPreferences.getInstance();
    await prefs.setString(_kDisplayName, next.displayName);
    await prefs.setString(_kSaveDir, next.defaultSaveDir);
    await prefs.setString(_kRelayAddr, next.relayAddress);
    await prefs.setString(_kRelayPorts, next.relayPorts);
    await prefs.setString(_kRelayPass, next.relayPassword);
    await prefs.setBool(_kOnlyLocal, next.onlyLocal);
  }
}

final settingsProvider = NotifierProvider<SettingsNotifier, AppSettings>(
  SettingsNotifier.new,
);

class HistoryNotifier extends Notifier<List<HistoryEntry>> {
  static const _kHistory = 'history.entries_v1';

  @override
  List<HistoryEntry> build() {
    _load();
    return const [];
  }

  Future<void> _load() async {
    final prefs = await SharedPreferences.getInstance();
    final raw = prefs.getString(_kHistory);
    if (raw == null || raw.isEmpty) return;
    final list = jsonDecode(raw) as List<dynamic>;
    state = list
        .whereType<Map<String, dynamic>>()
        .map(HistoryEntry.fromJson)
        .toList();
  }

  Future<void> add(HistoryEntry entry) async {
    state = [entry, ...state].take(200).toList();
    await _persist();
  }

  Future<void> clearAll() async {
    state = const [];
    final prefs = await SharedPreferences.getInstance();
    await prefs.remove(_kHistory);
  }

  Future<void> _persist() async {
    final prefs = await SharedPreferences.getInstance();
    await prefs.setString(
      _kHistory,
      jsonEncode(state.map((e) => e.toJson()).toList()),
    );
  }
}

final historyProvider = NotifierProvider<HistoryNotifier, List<HistoryEntry>>(
  HistoryNotifier.new,
);

class TransferControllerState {
  final TransferTask? activeTask;
  final List<TransferTask> recentTasks;
  final String? uiError;

  const TransferControllerState({
    this.activeTask,
    this.recentTasks = const [],
    this.uiError,
  });

  TransferControllerState copyWith({
    TransferTask? activeTask,
    bool clearActive = false,
    List<TransferTask>? recentTasks,
    String? uiError,
    bool clearUiError = false,
  }) {
    return TransferControllerState(
      activeTask: clearActive ? null : (activeTask ?? this.activeTask),
      recentTasks: recentTasks ?? this.recentTasks,
      uiError: clearUiError ? null : (uiError ?? this.uiError),
    );
  }
}

class TransferController extends Notifier<TransferControllerState> {
  StreamSubscription<EventEnvelope>? _sub;
  int _lastSeq = 0;

  @override
  TransferControllerState build() {
    final api = ref.read(coreApiProvider);
    _sub?.cancel();
    _sub = api.events.listen(_handleEvent);
    ref.onDispose(() {
      _sub?.cancel();
    });
    return const TransferControllerState();
  }

  void clearError() {
    state = state.copyWith(clearUiError: true);
  }

  void dismissActiveTask() {
    state = state.copyWith(clearActive: true, clearUiError: true);
  }

  Future<void> sendFiles(
    List<String> paths, {
    String? customCode,
    bool zipFolder = false,
  }) async {
    if (paths.isEmpty) {
      state = state.copyWith(uiError: 'Vui lòng chọn ít nhất một tệp hoặc thư mục.');
      return;
    }
    state = state.copyWith(clearUiError: true);
    final api = ref.read(coreApiProvider);
    final settings = ref.read(settingsProvider);

    try {
      final tmpDir = (await getTemporaryDirectory()).path;
      final res = await api.sendByCode(
        paths: paths,
        codePhrase: customCode?.trim(),
        tempDir: tmpDir,
        relayAddress: settings.relayAddress,
        relayPorts: settings.relayPorts,
        relayPassword: settings.relayPassword,
        onlyLocal: settings.onlyLocal,
        zipFolder: zipFolder,
      );

      final task = TransferTask(
        transferId: res.transferId,
        attemptId: res.attemptId,
        direction: TaskDirection.send,
        state: TaskState.preparing,
        route: 'croc_code',
        codePhrase: customCode?.trim().isNotEmpty == true
            ? customCode!.trim()
            : null,
        startedAt: DateTime.now(),
        sourcePaths: paths,
      );
      _setActive(task);
    } on CoreException catch (e) {
      state = state.copyWith(uiError: e.error.localizedHint);
    } catch (e) {
      state = state.copyWith(uiError: e.toString());
    }
  }

  Future<void> sendText(String text, {String? customCode}) async {
    if (text.isEmpty) {
      state = state.copyWith(uiError: 'Vui lòng nhập nội dung văn bản cần gửi.');
      return;
    }
    state = state.copyWith(clearUiError: true);
    final api = ref.read(coreApiProvider);
    final settings = ref.read(settingsProvider);

    try {
      final tmpDir = (await getTemporaryDirectory()).path;
      final res = await api.sendByCode(
        paths: const [],
        textContent: text,
        sendingText: true,
        codePhrase: customCode?.trim(),
        tempDir: tmpDir,
        relayAddress: settings.relayAddress,
        relayPorts: settings.relayPorts,
        relayPassword: settings.relayPassword,
        onlyLocal: settings.onlyLocal,
      );

      final task = TransferTask(
        transferId: res.transferId,
        attemptId: res.attemptId,
        direction: TaskDirection.send,
        state: TaskState.preparing,
        route: 'croc_code',
        codePhrase: customCode?.trim().isNotEmpty == true
            ? customCode!.trim()
            : null,
        startedAt: DateTime.now(),
        sendText: text,
        sendingText: true,
      );
      _setActive(task);
    } on CoreException catch (e) {
      state = state.copyWith(uiError: e.error.localizedHint);
    } catch (e) {
      state = state.copyWith(uiError: e.toString());
    }
  }

  Future<void> receiveByCode(String code, {String? outputDir}) async {
    final trimmed = code.trim();
    if (trimmed.isEmpty) {
      state = state.copyWith(uiError: 'Vui lòng nhập mã nhận croc.');
      return;
    }
    state = state.copyWith(clearUiError: true);
    final api = ref.read(coreApiProvider);
    final settings = ref.read(settingsProvider);
    final dest = (outputDir != null && outputDir.isNotEmpty)
        ? outputDir
        : settings.defaultSaveDir;

    if (dest.isNotEmpty) {
      await Directory(dest).create(recursive: true);
    }

    try {
      final res = await api.receiveByCode(
        codePhrase: trimmed,
        outputDir: dest,
        relayAddress: settings.relayAddress,
        relayPorts: settings.relayPorts,
        relayPassword: settings.relayPassword,
        onlyLocal: settings.onlyLocal,
      );

      final task = TransferTask(
        transferId: res.transferId,
        attemptId: res.attemptId,
        direction: TaskDirection.receive,
        state: TaskState.connecting,
        route: 'croc_code',
        codePhrase: trimmed,
        destinationDir: dest,
        startedAt: DateTime.now(),
      );
      _setActive(task);
    } on CoreException catch (e) {
      state = state.copyWith(uiError: e.error.localizedHint);
    } catch (e) {
      state = state.copyWith(uiError: e.toString());
    }
  }

  Future<void> cancelActive() async {
    final active = state.activeTask;
    if (active == null || active.state.isTerminal) return;
    await ref.read(coreApiProvider).cancelTransfer(active.transferId);
  }

  Future<void> retryTask(TransferTask task) async {
    if (task.direction == TaskDirection.send) {
      if (task.sendingText && task.sendText != null) {
        await sendText(task.sendText!, customCode: task.codePhrase);
      } else if (task.sourcePaths.isNotEmpty) {
        await sendFiles(task.sourcePaths, customCode: task.codePhrase);
      }
    } else if (task.codePhrase != null) {
      await receiveByCode(task.codePhrase!, outputDir: task.destinationDir);
    }
  }

  Future<void> sendToNearbyPeer(
    NearbyPeer peer,
    List<String> paths,
  ) async {
    if (paths.isEmpty) {
      state = state.copyWith(
        uiError: 'Vui lòng chọn ít nhất một tệp hoặc thư mục để gửi.',
      );
      return;
    }
    state = state.copyWith(clearUiError: true);
    final api = ref.read(coreApiProvider);
    final settings = ref.read(settingsProvider);

    try {
      final res = await api.sendToPeer(
        peer: peer,
        paths: paths,
        offlineOnly: settings.onlyLocal,
        relayAddress: settings.relayAddress,
        relayPorts: settings.relayPorts,
        relayPassword: settings.relayPassword,
      );

      final task = TransferTask(
        transferId: res.transferId,
        attemptId: res.attemptId,
        direction: TaskDirection.send,
        state: TaskState.preparing,
        route: 'lan_direct',
        startedAt: DateTime.now(),
        sourcePaths: paths,
      );
      _setActive(task);
    } on CoreException catch (e) {
      state = state.copyWith(uiError: e.error.localizedHint);
    } catch (e) {
      state = state.copyWith(uiError: e.toString());
    }
  }

  void _setActive(TransferTask task) {
    state = state.copyWith(
      activeTask: task,
      recentTasks: [task, ...state.recentTasks].take(50).toList(),
    );
  }

  void _updateTask(TransferTask updated) {
    final nextRecent = state.recentTasks
        .map((t) => t.transferId == updated.transferId ? updated : t)
        .toList();
    state = state.copyWith(
      activeTask:
          state.activeTask?.transferId == updated.transferId ? updated : null,
      recentTasks: nextRecent,
    );
  }

  Future<void> _handleEvent(EventEnvelope ev) async {
    if (ev.sequence > 0 && ev.sequence <= _lastSeq) {
      return;
    }
    if (ev.sequence > 0) {
      _lastSeq = ev.sequence;
    }

    final current = state.recentTasks.cast<TransferTask?>().firstWhere(
          (t) => t?.transferId == ev.transferId,
          orElse: () => null,
        );
    if (current == null) return;

    switch (ev.type) {
      case 'transfer.code_ready':
        final code = ev.payload?['code_phrase'] as String?;
        QrMatrix? qr;
        if (code != null && code.isNotEmpty) {
          try {
            final api = ref.read(coreApiProvider);
            final url = await api.webReceiveUrl(code);
            qr = await api.encodeQr(url.isNotEmpty ? url : code);
          } catch (_) {}
        }
        _updateTask(current.copyWith(codePhrase: code, qrMatrix: qr));
        break;

      case 'transfer.state':
        final nextState = TaskState.fromWire(ev.payload?['state'] as String?);
        final nextRoute = ev.payload?['route'] as String?;
        _updateTask(current.copyWith(
          state: nextState,
          route: (nextRoute != null && nextRoute.isNotEmpty)
              ? nextRoute
              : current.route,
        ));
        break;

      case 'transfer.status':
        _updateTask(
          current.copyWith(statusNotice: ev.payload?['notice'] as String?),
        );
        break;

      case 'transfer.progress':
        final p = ev.payload ?? const {};
        final phase = (p['phase'] as String?) ?? current.phase;
        _updateTask(current.copyWith(
          state: phase == 'transferring'
              ? TaskState.transferring
              : TaskState.awaitingPeer,
          phase: phase,
          totalFiles: (p['total_files'] as num?)?.toInt() ?? current.totalFiles,
          currentFileIndex:
              (p['current_file_index'] as num?)?.toInt() ??
                  current.currentFileIndex,
          currentFile: (p['current_file'] as String?) ?? current.currentFile,
          bytesTransferred:
              (p['bytes_transferred'] as num?)?.toInt() ??
                  current.bytesTransferred,
          bytesTotal: (p['bytes_total'] as num?)?.toInt() ?? current.bytesTotal,
          speedBytesPerSec:
              (p['speed_bps'] as num?)?.toDouble() ?? current.speedBytesPerSec,
        ));
        break;

      case 'transfer.completed':
        final p = ev.payload ?? const {};
        final files = (p['received_files'] as List<dynamic>?)
                ?.whereType<String>()
                .toList() ??
            const [];
        final bytesTotal =
            (p['bytes_total'] as num?)?.toInt() ?? current.bytesTotal;
        final filesCount =
            (p['files_count'] as num?)?.toInt() ?? current.totalFiles;
        final completed = current.copyWith(
          state: TaskState.completed,
          bytesTransferred: bytesTotal,
          bytesTotal: bytesTotal,
          totalFiles: filesCount,
          destinationDir:
              (p['destination_dir'] as String?) ?? current.destinationDir,
          receivedFiles: files,
          receivedText: p['text_content'] as String?,
        );
        _updateTask(completed);
        await _recordHistory(completed);
        break;

      case 'transfer.cancelled':
        final cancelled = current.copyWith(
          state: TaskState.cancelled,
          error: ev.error,
        );
        _updateTask(cancelled);
        await _recordHistory(cancelled);
        break;

      case 'transfer.failed':
        final failed = current.copyWith(
          state: TaskState.failed,
          error: ev.error,
        );
        _updateTask(failed);
        await _recordHistory(failed);
        break;
    }
  }

  Future<void> _recordHistory(TransferTask task) async {
    String label;
    if (task.sendingText || task.receivedText != null) {
      label = 'Văn bản';
    } else if (task.receivedFiles.isNotEmpty) {
      label = task.receivedFiles.length == 1
          ? task.receivedFiles.first
          : '${task.receivedFiles.length} tệp';
    } else if (task.sourcePaths.isNotEmpty) {
      label = task.sourcePaths.length == 1
          ? p.basename(task.sourcePaths.first)
          : '${task.sourcePaths.length} mục';
    } else {
      label = '${task.totalFiles} tệp';
    }

    await ref.read(historyProvider.notifier).add(
          HistoryEntry(
            transferId: task.transferId,
            direction: task.direction,
            result: task.state,
            route: task.route,
            filesCount: task.totalFiles,
            bytesTotal: task.bytesTotal,
            destinationDir: task.destinationDir,
            summaryLabel: label,
            timestamp: DateTime.now(),
          ),
        );
  }
}

final transferControllerProvider =
    NotifierProvider<TransferController, TransferControllerState>(
  TransferController.new,
);

class NearbyDiscoveryState {
  final bool running;
  final List<NearbyPeer> peers;
  final List<RuntimeCapability> capabilities;
  final String? error;

  const NearbyDiscoveryState({
    this.running = false,
    this.peers = const [],
    this.capabilities = const [],
    this.error,
  });

  NearbyDiscoveryState copyWith({
    bool? running,
    List<NearbyPeer>? peers,
    List<RuntimeCapability>? capabilities,
    String? error,
    bool clearError = false,
  }) {
    return NearbyDiscoveryState(
      running: running ?? this.running,
      peers: peers ?? this.peers,
      capabilities: capabilities ?? this.capabilities,
      error: clearError ? null : (error ?? this.error),
    );
  }
}

class NearbyDiscoveryNotifier extends Notifier<NearbyDiscoveryState> {
  Timer? _peerPollTimer;

  @override
  NearbyDiscoveryState build() {
    ref.onDispose(() {
      _peerPollTimer?.cancel();
    });
    return const NearbyDiscoveryState();
  }

  Future<void> start() async {
    final api = ref.read(coreApiProvider);
    final settings = ref.read(settingsProvider);
    try {
      await api.startDiscovery(settings.displayName);
      final caps = await api.getCapabilities(offlineOnly: settings.onlyLocal);
      final peers = await api.listPeers();
      state = state.copyWith(
        running: true,
        peers: peers,
        capabilities: caps,
        clearError: true,
      );
      _peerPollTimer?.cancel();
      _peerPollTimer = Timer.periodic(
        const Duration(seconds: 2),
        (_) => refreshPeers(),
      );
    } on CoreException catch (e) {
      state = state.copyWith(running: false, error: e.error.localizedHint);
    } catch (e) {
      state = state.copyWith(running: false, error: e.toString());
    }
  }

  Future<void> stop() async {
    _peerPollTimer?.cancel();
    _peerPollTimer = null;
    await ref.read(coreApiProvider).stopDiscovery();
    state = state.copyWith(running: false, peers: const []);
  }

  Future<void> refreshPeers() async {
    if (!state.running) return;
    final api = ref.read(coreApiProvider);
    final settings = ref.read(settingsProvider);
    try {
      final peers = await api.listPeers();
      final caps = await api.getCapabilities(offlineOnly: settings.onlyLocal);
      state = state.copyWith(peers: peers, capabilities: caps);
    } catch (_) {}
  }
}

final nearbyDiscoveryProvider =
    NotifierProvider<NearbyDiscoveryNotifier, NearbyDiscoveryState>(
  NearbyDiscoveryNotifier.new,
);
