import '../models/transfer_models.dart';

class TransferStartResult {
  final String transferId;
  final String attemptId;

  const TransferStartResult({
    required this.transferId,
    required this.attemptId,
  });
}

class CoreException implements Exception {
  final CoreError error;

  const CoreException(this.error);

  @override
  String toString() => 'CoreException(${error.code}): ${error.message}';
}

abstract class CoreApi {
  Stream<EventEnvelope> get events;
  bool get isInitialized;
  String? get initError;

  Future<void> init();
  Future<void> shutdown();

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
  });

  Future<TransferStartResult> receiveByCode({
    required String codePhrase,
    required String outputDir,
    String? relayAddress,
    String? relayPorts,
    String? relayPassword,
    bool onlyLocal = false,
  });

  Future<bool> cancelTransfer(String transferId);
  Future<QrMatrix?> encodeQr(String text);
  Future<String> webReceiveUrl(String code);
  Future<String> generateShareCode();

  Future<void> startDiscovery(String displayName);
  Future<void> stopDiscovery();
  Future<List<NearbyPeer>> listPeers();
  Future<List<RuntimeCapability>> getCapabilities({bool offlineOnly = false});
  Future<TransferStartResult> sendToPeer({
    required NearbyPeer peer,
    required List<String> paths,
    bool offlineOnly = false,
    String? relayAddress,
    String? relayPorts,
    String? relayPassword,
  });
}
