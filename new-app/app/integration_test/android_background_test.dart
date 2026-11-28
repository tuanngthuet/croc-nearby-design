import 'dart:io';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:integration_test/integration_test.dart';
import 'package:croc_nearby_app/engine.dart';
import 'package:croc_nearby_app/media.dart';
import 'package:croc_nearby_app/platform_files.dart';
import 'device_test.dart' show peer;

void main() {
  IntegrationTestWidgetsFlutterBinding.ensureInitialized();
  testWidgets('Android Back keeps an accepted file transfer alive',
      (tester) async {
    await tester.runAsync(() async {
      await AppPlatform.initialize();
      await nativeChannel.invokeMethod('keepAwake', true);
    });
    await tester.pumpWidget(const MaterialApp(
        home: Scaffold(body: Text('Croc · Kiểm thử truyền nền'))));
    await tester.runAsync(() async {
      final root = Directory(
          '${AppPlatform.paths!['home']}/background-${DateTime.now().microsecondsSinceEpoch}')
        ..createSync();
      AppPlatform.paths = {
        ...AppPlatform.paths!,
        'home': root.path,
        'config': '${root.path}/config'
      };
      final source = Directory('${root.path}/android-fixture')..createSync();
      Directory('${source.path}/empty').createSync();
      File('${source.path}/zero.bin').writeAsBytesSync([]);
      final block = List.generate(256 * 1024, (i) => (i * 31 + 7) & 255);
      final output =
          File('${source.path}/tệp.bin').openSync(mode: FileMode.write);
      try {
        for (var i = 0; i < 256; i++) {
          output.writeFromSync(block);
        }
      } finally {
        output.closeSync();
      }
      final engine = Engine.open();
      final media = MediaController(engine.nativeHandle, engine.nativeLibrary);
      var backgrounded = false, completed = false;
      try {
        await media.ready;
        await AppPlatform.setNearby(true);
        await engine.startNearby(
            'Croc Test Android', '${root.path}/received', {'local_only': true});
        String? token;
        final deadline = DateTime.now().add(const Duration(minutes: 3));
        while (token == null && DateTime.now().isBefore(deadline)) {
          for (final candidate in engine.nearbyPeers()) {
            if (candidate['display_name'] == 'Croc Test Linux' &&
                candidate['lan_addr'] != null) {
              token = candidate['discovery_token'] as String;
            }
          }
          await Future<void>.delayed(const Duration(milliseconds: 50));
        }
        expect(token, isNotNull);
        engine.sendNearby({
          'peer_token': token,
          'paths': [source.path],
          'relay': {'local_only': true}
        });
        await nativeChannel.invokeMethod('busy', true);
        while (!completed && DateTime.now().isBefore(deadline)) {
          for (final event in engine.poll()) {
            if (event['type'] == 'transfer.consent_requested') {
              final request = event['payload'] as Map;
              expect(request['kind'], 'verify');
              while ((await peer('/sas', {'sas': request['sas']}))['match'] !=
                  true) {
                await Future<void>.delayed(const Duration(milliseconds: 30));
              }
              engine.respond(request['request_id'] as String, true);
            }
            if (event['type'] == 'transfer.state' &&
                (event['payload'] as Map)['state'] == 'transferring' &&
                !backgrounded) {
              expect(
                  await nativeChannel.invokeMethod<bool>('backgroundActivity'),
                  isTrue);
              backgrounded = true;
              debugPrint(
                  'BACKGROUND fixture moved behind launcher during transfer');
            }
            if (event['type'] == 'transfer.completed') {
              expect((event['payload'] as Map)['route'], 'lan_direct');
              completed = true;
            }
            if (event['type'] == 'transfer.failed' ||
                event['type'] == 'transfer.cancelled') {
              fail('Background transfer ended: $event');
            }
          }
          await Future<void>.delayed(const Duration(milliseconds: 10));
        }
        expect(backgrounded, isTrue);
        expect(completed, isTrue);
        await peer('/check');
        debugPrint(
            'PASS Android Back + foreground service: 64 MiB transfer in background, SHA256 checked by Linux');
      } finally {
        await nativeChannel.invokeMethod('foregroundActivity');
        await nativeChannel.invokeMethod('busy', false);
        media.dispose();
        engine.close();
        await AppPlatform.setNearby(false);
      }
    });
    await tester.pump(const Duration(seconds: 1));
  }, timeout: const Timeout(Duration(minutes: 5)));
}
