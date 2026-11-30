import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'package:crypto/crypto.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:integration_test/integration_test.dart';
import 'package:croc_nearby_app/engine.dart';
import 'package:croc_nearby_app/media.dart';
import 'package:croc_nearby_app/platform_files.dart';

const peerUrl = String.fromEnvironment('CROC_TEST_PEER');
const secret = String.fromEnvironment('CROC_TEST_SECRET');
const capture = bool.fromEnvironment('CROC_TEST_CAPTURE');
const videoOnly = bool.fromEnvironment('CROC_TEST_VIDEO_ONLY');

Future<Map<String, dynamic>> peer(String path,
    [Map<String, Object?> body = const {}]) async {
  final client = HttpClient()..connectionTimeout = const Duration(seconds: 5);
  try {
    final request = await client.postUrl(Uri.parse('$peerUrl$path'));
    request.headers.set('Authorization', 'Bearer $secret');
    request.headers.contentType = ContentType.json;
    final bytes = utf8.encode(jsonEncode(body));
    request.contentLength = bytes.length;
    request.add(bytes);
    final response = await request.close();
    if (response.statusCode != 200) {
      throw StateError('Test peer ${response.statusCode}');
    }
    return jsonDecode(await utf8.decoder.bind(response).join())
        as Map<String, dynamic>;
  } finally {
    client.close(force: true);
  }
}

void main() {
  IntegrationTestWidgetsFlutterBinding.ensureInitialized();
  testWidgets(
      'real Android ↔ Linux: LAN, rejection, cancel, H264 UDP and restart',
      (tester) async {
    expect(peerUrl, isNotEmpty,
        reason:
            'Set CROC_TEST_PEER and CROC_TEST_SECRET to the isolated Linux fixture peer');
    debugPrint('STEP initialize native paths');
    await tester.runAsync(() async {
      await AppPlatform.initialize();
      await nativeChannel.invokeMethod('keepAwake', true);
    });
    debugPrint('STEP create engine');
    final base = Directory(
        '${AppPlatform.paths!['home']}/integration-${DateTime.now().microsecondsSinceEpoch}')
      ..createSync();
    AppPlatform.paths = {
      ...AppPlatform.paths!,
      'home': base.path,
      'config': '${base.path}/config',
      'cache': '${base.path}/cache'
    };
    final destination = Directory(
        '${AppPlatform.defaultDestination}/integration-${DateTime.now().microsecondsSinceEpoch}')
      ..createSync(recursive: true);
    final engine = Engine.open();
    final media = MediaController(engine.nativeHandle, engine.nativeLibrary);
    final texture = ValueNotifier<int?>(null);
    await tester.pumpWidget(MaterialApp(
        home: Scaffold(
            body: Column(children: [
      const Text('Croc · Kiểm thử Linux ↔ Android',
          textDirection: TextDirection.ltr),
      Expanded(
          child: ValueListenableBuilder<int?>(
              valueListenable: texture,
              builder: (context, id, child) => id == null
                  ? const Center(child: Text('Đang kiểm thử dữ liệu mẫu'))
                  : Texture(textureId: id))),
    ]))));
    Future<void> tick() async {
      await tester.pump(const Duration(milliseconds: 50));
    }

    Future<Map<String, dynamic>> waitEvent(String kind,
        {bool reject = false, bool cancel = false}) async {
      final deadline = DateTime.now().add(const Duration(seconds: 120));
      while (DateTime.now().isBefore(deadline)) {
        for (final event in engine.poll()) {
          if (event['type'] == 'transfer.consent_requested') {
            final req = event['payload'] as Map<String, dynamic>;
            if (req['kind'] == 'receive_directory') {
              engine.respondReceiveDirectory(
                  req['request_id'] as String, destination.path);
            } else if (req['kind'] == 'verify') {
              while (!(await peer('/sas', {'sas': req['sas']}))['match']) {
                await tick();
              }
              engine.respond(req['request_id'] as String, true);
            } else {
              engine.respond(req['request_id'] as String, !reject);
              if (cancel) engine.cancel(event['transfer_id'] as String);
            }
          }
          if (event['type'] == kind) return event;
          if (event['type'] == 'transfer.failed' && kind != 'transfer.failed') {
            fail('Android transfer failed: ${event['error']}');
          }
        }
        await tick();
      }
      throw TimeoutException(kind);
    }

    try {
      debugPrint('STEP probe media');
      await tester.runAsync(() => media.ready);
      expect(media.available, isTrue, reason: media.reason);
      debugPrint('STEP start discovery');
      await tester.runAsync(() => AppPlatform.setNearby(true));
      final status = await engine.startNearby(
          'Croc Test Android', destination.path, {'local_only': true},
          media: true);
      debugPrint(
          'Android Bluetooth: ${status.bleStatus} / ${status.wifiDirectStatus}');
      expect(status.credentialMode, 'android_keystore');
      String? token;
      final until = DateTime.now().add(const Duration(seconds: 30));
      while (token == null && DateTime.now().isBefore(until)) {
        for (final candidate in engine.nearbyPeers()) {
          if (candidate['display_name'] == 'Croc Test Linux') {
            token = candidate['discovery_token'] as String;
          }
        }
        await tick();
      }
      expect(token, isNotNull,
          reason: 'UDP discovery must find the Linux fixture peer');
      if (!videoOnly) {
        final source = Directory('${base.path}/android-fixture')..createSync();
        Directory('${source.path}/empty').createSync();
        File('${source.path}/zero.bin').writeAsBytesSync([]);
        File('${source.path}/tệp.bin').writeAsBytesSync(
            List.generate(1024 * 1024 + 17, (i) => (i * 31 + 7) & 255));
        engine.sendNearby({
          'peer_token': token,
          'paths': [source.path],
          'relay': {'local_only': true}
        });
        final sent = await waitEvent('transfer.completed');
        expect((sent['payload'] as Map)['route'], 'lan_direct');
        await peer('/check');
        debugPrint('PASS Android -> Linux LAN + folder/Unicode/empty/hash');
        await peer('/command', {'action': 'send'});
        final received = await waitEvent('transfer.completed');
        expect((received['payload'] as Map)['route'], 'lan_direct');
        final file = File('${destination.path}/desktop-fixture/tệp.bin');
        final expected =
            List.generate(2 * 1024 * 1024 + 31, (i) => (i * 31 + 7) & 255);
        expect(
            await sha256.bind(file.openRead()).first, sha256.convert(expected));
        expect(
            Directory('${destination.path}/desktop-fixture/empty').existsSync(),
            isTrue);
        expect(
            File('${destination.path}/desktop-fixture/zero.bin').lengthSync(),
            0);
        debugPrint(
            'PASS Linux -> Android LAN SHA256=${sha256.convert(expected)}');
        await peer('/command', {'action': 'reject'});
        final rejected = await waitEvent('transfer.failed', reject: true);
        expect((rejected['error'] as Map)['code'], 'request_rejected');
        expect(
            File('${destination.path}/desktop-fixture/tệp (1).bin')
                .existsSync(),
            isFalse);
        debugPrint('PASS rejection leaves received file intact');
        await peer('/command', {'action': 'cancel'});
        await waitEvent('transfer.cancelled', cancel: true);
        debugPrint('PASS cancel');
      }
      for (var i = 0; i < 15; i++) {
        await tick();
      }
      await peer('/command', {'action': 'media_send'});
      await waitEvent('media.started');
      texture.value = await nativeChannel.invokeMethod<int>('mediaView');
      var decoded = 0;
      final videoDeadline = DateTime.now().add(const Duration(seconds: 20));
      while (decoded < 60 && DateTime.now().isBefore(videoDeadline)) {
        for (final event in engine.poll()) {
          if (event['type'] == 'transfer.failed' ||
              event['type'] == 'transfer.cancelled') {
            fail(
                'Video transport ended before decoding: $event; codec=${await nativeChannel.invokeMapMethod<String, dynamic>('mediaMetrics')}');
          }
        }
        final metrics = await nativeChannel
            .invokeMapMethod<String, dynamic>('mediaMetrics');
        expect(metrics?['error'], isNull);
        decoded = metrics?['decoded_frames'] as int? ?? 0;
        await tick();
      }
      debugPrint(
          'VIDEO transport=${engine.mediaStatus()} codec=${await nativeChannel.invokeMapMethod<String, dynamic>('mediaMetrics')}');
      expect(decoded, greaterThanOrEqualTo(60));
      expect(engine.mediaStatus()['route'], 'quic_udp_lan');
      debugPrint(
          'PASS Linux H264 -> croc QUIC UDP -> Android MediaCodec: $decoded decoded frames');
      await peer('/command', {'action': 'stop_media'});
      await waitEvent('transfer.cancelled');
      texture.value = null;
      await nativeChannel.invokeMethod('mediaStop');
      for (var i = 0; i < 15; i++) {
        await tick();
      }
      if (capture) {
        engine.startMedia(token!);
        await waitEvent('media.started');
        debugPrint(
            'CAPTURE CONSENT: accept the Android screen sharing dialog to continue');
        await nativeChannel.invokeMethod('mediaCapture');
        var frames = 0;
        final captureDeadline = DateTime.now().add(const Duration(seconds: 30));
        while (frames < 60 && DateTime.now().isBefore(captureDeadline)) {
          frames = (await peer('/state'))['media_frames'] as int;
          await tick();
        }
        expect(frames, greaterThanOrEqualTo(60));
        debugPrint(
            'PASS Android MediaProjection/MediaCodec -> croc QUIC UDP -> Linux: $frames frames');
        media.stop();
        await waitEvent('transfer.cancelled');
      }
      engine.stopNearby();
      await engine.startNearby(
          'Croc Test Android', destination.path, {'local_only': true},
          media: true);
      debugPrint('PASS Nearby restart with persistent identity');
    } finally {
      texture.value = null;
      media.dispose();
      engine.close();
      await AppPlatform.setNearby(false);
      texture.dispose();
    }
  }, timeout: const Timeout(Duration(minutes: 10)));
}
