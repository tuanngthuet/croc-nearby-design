enum TaskDirection { send, receive }

enum TaskState {
  queued,
  preparing,
  awaitingPeer,
  awaitingAcceptance,
  connecting,
  transferring,
  verifying,
  completed,
  rejected,
  cancelled,
  failed;

  bool get isTerminal =>
      this == completed ||
      this == rejected ||
      this == cancelled ||
      this == failed;

  static TaskState fromWire(String? raw) {
    return switch (raw) {
      'queued' => TaskState.queued,
      'preparing' => TaskState.preparing,
      'awaiting_peer' => TaskState.awaitingPeer,
      'awaiting_acceptance' => TaskState.awaitingAcceptance,
      'connecting' => TaskState.connecting,
      'transferring' => TaskState.transferring,
      'verifying' => TaskState.verifying,
      'completed' => TaskState.completed,
      'rejected' => TaskState.rejected,
      'cancelled' => TaskState.cancelled,
      'failed' => TaskState.failed,
      _ => TaskState.queued,
    };
  }
}

class CoreError {
  final String code;
  final String message;
  final bool retryable;

  const CoreError({
    required this.code,
    required this.message,
    required this.retryable,
  });

  factory CoreError.fromJson(Map<String, dynamic> json) {
    return CoreError(
      code: (json['code'] as String?) ?? 'internal_error',
      message: (json['message'] as String?) ?? 'Unknown error',
      retryable: (json['retryable'] as bool?) ?? false,
    );
  }

  /// Localized Vietnamese action hint per Section 12.3 of design spec.
  String get localizedHint {
    return switch (code) {
      'permission_denied' => 'Thiếu quyền truy cập tệp/thư mục. Hãy cấp quyền và thử lại.',
      'disk_full' => 'Không đủ dung lượng trống tại nơi lưu. Hãy dọn bộ nhớ hoặc chọn thư mục khác.',
      'path_invalid' => 'Đường dẫn tệp hoặc thư mục lưu không hợp lệ.',
      'relay_unavailable' => 'Không kết nối được relay/mạng. Kiểm tra kết nối Internet hoặc cấu hình relay.',
      'checksum_mismatch' => 'Xác thực PAKE hoặc checksum thất bại. Kiểm tra lại mã nhận và thử lại.',
      'cancelled' => 'Tác vụ đã được hủy.',
      'transfer_in_progress' => 'Đang có một tác vụ truyền khác hoạt động. Vui lòng chờ hoàn tất hoặc hủy trước.',
      'invalid_argument' => 'Dữ liệu đầu vào chưa hợp lệ. Kiểm tra lại tệp hoặc mã nhận.',
      'radio_off' => 'Wi-Fi hoặc Bluetooth đang tắt. Hãy bật kết nối và thử lại.',
      'unsupported_capability' => 'Phần cứng hoặc hệ điều hành hiện tại chưa hỗ trợ tính năng này.',
      'authentication_failed' => 'Xác thực TLS 1.3 / SAS thất bại. Vui lòng kiểm tra lại thiết bị nhận.',
      'request_rejected' => 'Người nhận đã từ chối yêu cầu truyền.',
      'route_timeout' => 'Hết thời gian kết nối qua mọi đường truyền (LAN / Relay / Bluetooth Classic).',
      'source_changed' => 'Tệp nguồn đã bị thay đổi trong lúc gửi. Vui lòng chọn lại tệp.',
      _ => message,
    };
  }
}

class NearbyPeer {
  final String discoveryToken;
  final String? peerId;
  final bool verified;
  final bool trusted;
  final String displayName;
  final String? lanAddr;
  final String? bleAddress;
  final List<String> sources;

  const NearbyPeer({
    required this.discoveryToken,
    this.peerId,
    required this.verified,
    required this.trusted,
    required this.displayName,
    this.lanAddr,
    this.bleAddress,
    required this.sources,
  });

  factory NearbyPeer.fromJson(Map<String, dynamic> json) {
    return NearbyPeer(
      discoveryToken: (json['discovery_token'] as String?) ?? '',
      peerId: json['peer_id'] as String?,
      verified: (json['verified'] as bool?) ?? false,
      trusted: (json['trusted'] as bool?) ?? false,
      displayName: (json['display_name'] as String?)?.isNotEmpty == true
          ? (json['display_name'] as String)
          : 'Thiết bị không tên',
      lanAddr: json['lan_addr'] as String?,
      bleAddress: json['ble_address'] as String?,
      sources: (json['sources'] as List<dynamic>?)
              ?.whereType<String>()
              .toList() ??
          const [],
    );
  }
}

class RuntimeCapability {
  final String name;
  final String status;
  final String? reason;

  const RuntimeCapability({
    required this.name,
    required this.status,
    this.reason,
  });

  factory RuntimeCapability.fromJson(Map<String, dynamic> json) {
    return RuntimeCapability(
      name: (json['name'] as String?) ?? '',
      status: (json['status'] as String?) ?? 'unsupported',
      reason: json['reason'] as String?,
    );
  }
}

class EventEnvelope {
  final int apiVersion;
  final int sequence;
  final String type;
  final String transferId;
  final String attemptId;
  final Map<String, dynamic>? payload;
  final CoreError? error;

  const EventEnvelope({
    required this.apiVersion,
    required this.sequence,
    required this.type,
    required this.transferId,
    required this.attemptId,
    this.payload,
    this.error,
  });

  factory EventEnvelope.fromJson(Map<String, dynamic> json) {
    return EventEnvelope(
      apiVersion: (json['api_version'] as num?)?.toInt() ?? 1,
      sequence: (json['sequence'] as num?)?.toInt() ?? 0,
      type: (json['type'] as String?) ?? '',
      transferId: (json['transfer_id'] as String?) ?? '',
      attemptId: (json['attempt_id'] as String?) ?? '',
      payload: json['payload'] as Map<String, dynamic>?,
      error: json['error'] != null
          ? CoreError.fromJson(json['error'] as Map<String, dynamic>)
          : null,
    );
  }
}

class QrMatrix {
  final int size;
  final String modules;

  const QrMatrix({required this.size, required this.modules});

  factory QrMatrix.fromJson(Map<String, dynamic> json) {
    return QrMatrix(
      size: (json['size'] as num?)?.toInt() ?? 0,
      modules: (json['modules'] as String?) ?? '',
    );
  }
}

class TransferTask {
  final String transferId;
  final String attemptId;
  final TaskDirection direction;
  final TaskState state;
  final String route;
  final String? codePhrase;
  final QrMatrix? qrMatrix;
  final String phase;
  final int totalFiles;
  final int currentFileIndex;
  final String currentFile;
  final int bytesTransferred;
  final int bytesTotal;
  final double speedBytesPerSec;
  final String? statusNotice;
  final String? destinationDir;
  final List<String> receivedFiles;
  final String? receivedText;
  final CoreError? error;
  final DateTime startedAt;

  // Saved parameters for retry
  final List<String> sourcePaths;
  final String? sendText;
  final bool sendingText;

  const TransferTask({
    required this.transferId,
    required this.attemptId,
    required this.direction,
    required this.state,
    required this.route,
    this.codePhrase,
    this.qrMatrix,
    this.phase = 'waiting',
    this.totalFiles = 0,
    this.currentFileIndex = 0,
    this.currentFile = '',
    this.bytesTransferred = 0,
    this.bytesTotal = 0,
    this.speedBytesPerSec = 0,
    this.statusNotice,
    this.destinationDir,
    this.receivedFiles = const [],
    this.receivedText,
    this.error,
    required this.startedAt,
    this.sourcePaths = const [],
    this.sendText,
    this.sendingText = false,
  });

  double get progressRatio =>
      bytesTotal > 0 ? (bytesTransferred / bytesTotal).clamp(0.0, 1.0) : 0.0;

  TransferTask copyWith({
    TaskState? state,
    String? route,
    String? codePhrase,
    QrMatrix? qrMatrix,
    String? phase,
    int? totalFiles,
    int? currentFileIndex,
    String? currentFile,
    int? bytesTransferred,
    int? bytesTotal,
    double? speedBytesPerSec,
    String? statusNotice,
    String? destinationDir,
    List<String>? receivedFiles,
    String? receivedText,
    CoreError? error,
  }) {
    return TransferTask(
      transferId: transferId,
      attemptId: attemptId,
      direction: direction,
      state: state ?? this.state,
      route: route ?? this.route,
      codePhrase: codePhrase ?? this.codePhrase,
      qrMatrix: qrMatrix ?? this.qrMatrix,
      phase: phase ?? this.phase,
      totalFiles: totalFiles ?? this.totalFiles,
      currentFileIndex: currentFileIndex ?? this.currentFileIndex,
      currentFile: currentFile ?? this.currentFile,
      bytesTransferred: bytesTransferred ?? this.bytesTransferred,
      bytesTotal: bytesTotal ?? this.bytesTotal,
      speedBytesPerSec: speedBytesPerSec ?? this.speedBytesPerSec,
      statusNotice: statusNotice ?? this.statusNotice,
      destinationDir: destinationDir ?? this.destinationDir,
      receivedFiles: receivedFiles ?? this.receivedFiles,
      receivedText: receivedText ?? this.receivedText,
      error: error ?? this.error,
      startedAt: startedAt,
      sourcePaths: sourcePaths,
      sendText: sendText,
      sendingText: sendingText,
    );
  }
}

/// Minimal history metadata per Section 12.2:
/// Never stores plaintext croc code or full text payload.
class HistoryEntry {
  final String transferId;
  final TaskDirection direction;
  final TaskState result;
  final String route;
  final int filesCount;
  final int bytesTotal;
  final String? destinationDir;
  final String? summaryLabel;
  final DateTime timestamp;

  const HistoryEntry({
    required this.transferId,
    required this.direction,
    required this.result,
    required this.route,
    required this.filesCount,
    required this.bytesTotal,
    this.destinationDir,
    this.summaryLabel,
    required this.timestamp,
  });

  Map<String, dynamic> toJson() => {
        'transfer_id': transferId,
        'direction': direction.name,
        'result': result.name,
        'route': route,
        'files_count': filesCount,
        'bytes_total': bytesTotal,
        'destination_dir': destinationDir,
        'summary_label': summaryLabel,
        'timestamp': timestamp.toIso8601String(),
      };

  factory HistoryEntry.fromJson(Map<String, dynamic> json) {
    return HistoryEntry(
      transferId: (json['transfer_id'] as String?) ?? '',
      direction: TaskDirection.values.firstWhere(
        (e) => e.name == json['direction'],
        orElse: () => TaskDirection.receive,
      ),
      result: TaskState.values.firstWhere(
        (e) => e.name == json['result'],
        orElse: () => TaskState.completed,
      ),
      route: (json['route'] as String?) ?? 'croc_code',
      filesCount: (json['files_count'] as num?)?.toInt() ?? 0,
      bytesTotal: (json['bytes_total'] as num?)?.toInt() ?? 0,
      destinationDir: json['destination_dir'] as String?,
      summaryLabel: json['summary_label'] as String?,
      timestamp: DateTime.tryParse((json['timestamp'] as String?) ?? '') ??
          DateTime.now(),
    );
  }
}

class AppSettings {
  final String displayName;
  final String defaultSaveDir;
  final String relayAddress;
  final String relayPorts;
  final String relayPassword;
  final bool onlyLocal;

  const AppSettings({
    this.displayName = 'Thiết bị của tôi',
    this.defaultSaveDir = '',
    this.relayAddress = '',
    this.relayPorts = '',
    this.relayPassword = '',
    this.onlyLocal = false,
  });

  AppSettings copyWith({
    String? displayName,
    String? defaultSaveDir,
    String? relayAddress,
    String? relayPorts,
    String? relayPassword,
    bool? onlyLocal,
  }) {
    return AppSettings(
      displayName: displayName ?? this.displayName,
      defaultSaveDir: defaultSaveDir ?? this.defaultSaveDir,
      relayAddress: relayAddress ?? this.relayAddress,
      relayPorts: relayPorts ?? this.relayPorts,
      relayPassword: relayPassword ?? this.relayPassword,
      onlyLocal: onlyLocal ?? this.onlyLocal,
    );
  }
}
