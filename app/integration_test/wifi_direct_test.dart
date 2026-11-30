import 'dart:async';
import 'dart:io';
import 'dart:convert';
import 'package:crypto/crypto.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:integration_test/integration_test.dart';
import 'package:croc_nearby_app/engine.dart';
import 'package:croc_nearby_app/media.dart';
import 'package:croc_nearby_app/platform_files.dart';
import 'device_test.dart' show peer;

void main() {
  IntegrationTestWidgetsFlutterBinding.ensureInitialized();
  const reverseOnly = bool.fromEnvironment('CROC_TEST_ANDROID_INITIATES');
  const bidirectionalControl =
      bool.fromEnvironment('CROC_TEST_BIDIRECTIONAL_CONTROL');
  const rounds = int.fromEnvironment('CROC_TEST_P2P_ROUNDS', defaultValue: 1);
  if (rounds < 1 || rounds > 5) {
    throw ArgumentError('CROC_TEST_P2P_ROUNDS must be between 1 and 5');
  }
  for (var round = 1; round <= rounds; round++) {
    testWidgets(
        'real Wi-Fi Direct transfer in both directions ($round/$rounds)',
        (tester) async {
      await tester.runAsync(() async {
        debugPrint('P2P STEP native paths');
        await AppPlatform.initialize();
        await nativeChannel.invokeMethod('keepAwake', true);
      });
      debugPrint('P2P STEP render');
      await tester.pumpWidget(const MaterialApp(
          home: Scaffold(
              body: SafeArea(
                  child: Text('Croc · Kiểm thử Wi-Fi Direct với Linux')))));
      final base = Directory(
          '${AppPlatform.paths!['home']}/bluetooth-${DateTime.now().microsecondsSinceEpoch}')
        ..createSync();
      AppPlatform.paths = {
        ...AppPlatform.paths!,
        'home': base.path,
        'config': '${base.path}/config',
        'cache': '${base.path}/cache'
      };
      final destination = Directory('${base.path}/received')..createSync();
      final engine = Engine.open();
      debugPrint('P2P STEP engine open');
      final media = MediaController(engine.nativeHandle, engine.nativeLibrary);
      Future<void> tick() async {
        await tester.pump(const Duration(milliseconds: 50));
      }

      Future<void> transfer() async {
        final deadline = DateTime.now().add(const Duration(minutes: 5));
        DateTime? directStarted;
        bool diagnosed = false;
        while (DateTime.now().isBefore(deadline)) {
          for (final event in engine.poll()) {
            debugPrint('P2P EVENT ${event['type']}');
            if (event['type'] == 'transfer.state' &&
                (event['payload'] as Map?)?['route'] == 'wifi_direct') {
              directStarted ??= DateTime.now();
            }
            if (event['type'] == 'transfer.consent_requested') {
              final req = event['payload'] as Map<String, dynamic>;
              if (req['kind'] == 'verify') {
                while (!(await peer('/sas', {'sas': req['sas']}))['match']) {
                  await tick();
                }
              }
              if (req['kind'] == 'receive_directory') {
                engine.respondReceiveDirectory(
                    req['request_id'] as String, destination.path);
              } else {
                engine.respond(req['request_id'] as String, true);
              }
            }
            if (event['type'] == 'transfer.failed' ||
                event['type'] == 'transfer.cancelled') {
              fail('Wi-Fi Direct failed: $event');
            }
            if (event['type'] == 'transfer.completed') {
              expect((event['payload'] as Map)['route'], 'wifi_direct');
              expect((event['payload'] as Map)['bytes_total'], 65553);
              return;
            }
          }
          if (!diagnosed &&
              directStarted != null &&
              DateTime.now().difference(directStarted).inMilliseconds > 100) {
            diagnosed = true;
            final platform =
                await nativeChannel.invokeMethod('platformDiagnostics');
            debugPrint('P2P_PLATFORM ${jsonEncode(platform)}');
            File('${base.path}/diagnostic.json').writeAsStringSync(jsonEncode(
                {...engine.diagnostics(stacks: true), 'platform': platform}));
            debugPrint('P2P diagnostic saved: ${base.path}/diagnostic.json');
          }
          await tick();
        }
        throw TimeoutException('Wi-Fi Direct hardware transfer');
      }

      try {
        await tester.runAsync(() => media.ready);
        debugPrint('P2P STEP permissions');
        await tester.runAsync(() => AppPlatform.setNearby(true));
        const staleGroup = String.fromEnvironment('CROC_TEST_RESET_GROUP_B64');
        if (staleGroup.isNotEmpty) {
          await tester.runAsync(() => nativeChannel.invokeMethod(
              'resetWiFiDirectFixture', utf8.decode(base64Decode(staleGroup))));
        }
        final status = await engine.startNearby(
            'Croc Direct Android', destination.path, {'local_only': true});
        debugPrint(
            'P2P STEP discovery ${status.bleStatus} / ${status.wifiDirectStatus}');
        expect(status.wifiDirectStatus, 'available');
        // A fresh fixture round can start during Android's scan cooldown.
        // Require recovery before continuing, rather than treating the honest
        // advertise_only transitional state as a permanent radio failure.
        final scanDeadline = DateTime.now().add(const Duration(seconds: 12));
        while (engine.nearbyStatus()['ble_status'] != 'available' &&
            DateTime.now().isBefore(scanDeadline)) {
          await tick();
        }
        expect(engine.nearbyStatus()['ble_status'], 'available',
            reason:
                'Android advertising and scanning must recover after cooldown');
        final payload = List.generate(65553, (i) => (i * 31 + 7) & 255);
        if (!reverseOnly) {
          await peer('/command', {'action': 'send'});
          debugPrint('P2P STEP polling incoming transfer');
          await transfer();
          expect(
              await sha256
                  .bind(File('${destination.path}/direct-fixture/tệp.bin')
                      .openRead())
                  .first,
              sha256.convert(payload));
          expect(
              File('${destination.path}/direct-fixture/zero.bin').lengthSync(),
              0);
          expect(
              Directory('${destination.path}/direct-fixture/empty')
                  .existsSync(),
              isTrue);
          debugPrint(
              'PASS Linux -> Android Wi-Fi Direct SHA256=${sha256.convert(payload)}');
          for (var i = 0; i < 20; i++) {
            await tick();
          }
        }
        final source = Directory('${base.path}/direct-fixture')..createSync();
        Directory('${source.path}/empty').createSync();
        File('${source.path}/zero.bin').writeAsBytesSync([]);
        File('${source.path}/tệp.bin').writeAsBytesSync(payload);
        String destinationToken = '';
        if (bidirectionalControl) {
          final discoveryDeadline =
              DateTime.now().add(const Duration(seconds: 40));
          while (destinationToken.isEmpty &&
              DateTime.now().isBefore(discoveryDeadline)) {
            for (final candidate in engine.nearbyPeers()) {
              if (candidate['display_name'] == 'Croc Direct Linux' &&
                  (candidate['sources'] as List?)?.contains('ble') == true) {
                expect((candidate['sources'] as List).contains('udp'), isFalse,
                    reason: 'The BLE fixture must not expose LAN control');
                destinationToken = candidate['discovery_token'] as String;
                debugPrint('P2P BLE TARGET ${jsonEncode(candidate)}');
              }
            }
            if (destinationToken.isEmpty) await tick();
          }
          expect(destinationToken, isNotEmpty,
              reason: 'Android must discover the Linux Service Data beacon');
          debugPrint('PASS Android discovered Linux beacon; initiating GATT');
        }
        // Do not race the previous session's deferred GATT disconnect. Wait
        // for local cleanup and for the peer to acknowledge that it is idle.
        final cleanupDeadline = DateTime.now().add(const Duration(seconds: 12));
        while (engine.diagnostics()['transfer_active'] == true &&
            DateTime.now().isBefore(cleanupDeadline)) {
          await tick();
        }
        expect(engine.diagnostics()['transfer_active'], isFalse);
        await peer('/command', {'action': 'receive'});
        engine.sendNearby({
          'peer_token': destinationToken,
          'paths': [source.path],
          'wait_for_peer': !bidirectionalControl,
          'prefer_wifi_direct': true,
          'relay': {'local_only': true}
        });
        await transfer();
        debugPrint('PASS Android -> Linux Wi-Fi Direct');
        await peer('/done');
      } finally {
        media.dispose();
        engine.close();
        await AppPlatform.setNearby(false);
      }
    }, timeout: const Timeout(Duration(minutes: 12)));
  }
}
