import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:integration_test/integration_test.dart';
import 'package:croc_nearby_app/engine.dart';
import 'package:croc_nearby_app/media.dart';
import 'package:croc_nearby_app/platform_files.dart';
import 'device_test.dart' show peer;

const serverRole = bool.fromEnvironment('CROC_MEDIA_SERVER');
const forwardOnly = bool.fromEnvironment('CROC_MEDIA_FORWARD_ONLY');
const fixtureSecret = String.fromEnvironment('CROC_TEST_SECRET');
const soakSeconds =
    int.fromEnvironment('CROC_MEDIA_SOAK_SECONDS', defaultValue: 5);

int processCpuTicks() {
  final stat = File('/proc/self/stat').readAsStringSync();
  final fields = stat.substring(stat.lastIndexOf(')') + 2).split(' ');
  return int.parse(fields[11]) + int.parse(fields[12]);
}

void main() {
  IntegrationTestWidgetsFlutterBinding.ensureInitialized().framePolicy =
      LiveTestWidgetsFlutterBindingFramePolicy.fullyLive;
  testWidgets('native screen capture, croc UDP and native textures both ways',
      (tester) async {
    expect(fixtureSecret, isNotEmpty);
    await tester.runAsync(() async {
      await AppPlatform.initialize();
      if (Platform.isAndroid) {
        await nativeChannel.invokeMethod('keepAwake', true);
      }
    });
    final root = Platform.isAndroid
        ? Directory(
            '${AppPlatform.paths!['home']}/native-media-${DateTime.now().microsecondsSinceEpoch}')
        : Directory.systemTemp.createTempSync('croc-native-media-');
    root.createSync(recursive: true);
    AppPlatform.paths = {
      'home': root.path,
      'config': '${root.path}/config',
      'cache': '${root.path}/cache',
      'downloads': '${root.path}/received'
    };
    Directory('${root.path}/received').createSync();
    final engine = Engine.open();
    final media = MediaController(engine.nativeHandle, engine.nativeLibrary);
    final fixtureTick = ValueNotifier<int>(0);
    Timer? fixtureClock;
    await tester.runAsync(() async {
      fixtureClock = Timer.periodic(const Duration(milliseconds: 33), (_) {
        fixtureTick.value++;
      });
    });
    await tester.pumpWidget(MaterialApp(
        home: Scaffold(
            body: AnimatedBuilder(
                animation: media,
                builder: (context, child) => Column(children: [
                      Text(
                          'Croc · Native media ${serverRole ? 'Android' : 'Linux'}'),
                      ValueListenableBuilder<int>(
                          valueListenable: fixtureTick,
                          builder: (_, value, child) => Column(children: [
                                Text('Fixture frame $value'),
                                LinearProgressIndicator(
                                    value: (value % 120) / 120),
                              ])),
                      Expanded(
                          child: media.texture == null
                              ? const Center(
                                  child: Text('Đang kiểm thử chia sẻ màn hình'))
                              : Texture(textureId: media.texture!)),
                    ])))));
    await tester.runAsync(() => media.ready);
    expect(media.available, isTrue, reason: media.reason);
    await tester.runAsync(() => AppPlatform.setNearby(true));
    await engine.startNearby(
        serverRole ? 'Croc Native Android' : 'Croc Native Linux',
        '${root.path}/received',
        {'local_only': true},
        media: true);
    String? sas, remoteSAS;
    Map<String, dynamic>? pending;
    String? terminalError;
    bool done = false, sendRequested = false;
    int starts = 0;
    HttpServer? server;

    Future<void> events() async {
      for (final event in engine.poll()) {
        final kind = event['type'];
        if (kind == 'transfer.consent_requested') {
          final request = event['payload'] as Map<String, dynamic>;
          if (request['kind'] == 'verify') {
            sas = request['sas'] as String;
            pending = request;
          } else {
            expect(request['kind'], anyOf('connect', 'accept'));
            engine.respond(request['request_id'] as String, true);
          }
        } else if (kind == 'media.started') {
          starts++;
          final direction = (event['payload'] as Map)['direction'] as String;
          debugPrint('NATIVE MEDIA started $direction');
          unawaited(media.started(direction));
        } else if (kind == 'transfer.failed') {
          terminalError = '${event['error']}';
        }
      }
      if (pending != null) {
        bool matched;
        if (serverRole) {
          matched = sas != null && remoteSAS == sas;
        } else {
          matched = (await peer('/sas', {'sas': sas}))['match'] == true;
        }
        if (matched) {
          engine.respond(pending!['request_id'] as String, true);
          pending = null;
        }
      }
      media.update(engine.mediaStatus());
      expect(terminalError, isNull, reason: terminalError);
      expect(media.error, isNull, reason: media.error);
    }

    Future<void> tick() async {
      await events();
      await tester.pump(const Duration(milliseconds: 30));
    }

    Future<void> until(bool Function() condition, Duration timeout) async {
      final deadline = DateTime.now().add(timeout);
      while (!condition() && DateTime.now().isBefore(deadline)) {
        await tick();
      }
      expect(condition(), isTrue, reason: 'Native media deadline exceeded');
    }

    String? peerToken() {
      for (final p in engine.nearbyPeers()) {
        if (p['display_name'] ==
                (serverRole ? 'Croc Native Linux' : 'Croc Native Android') &&
            p['lan_addr'] != null &&
            ((p['capabilities'] as num).toInt() & 32) != 0) {
          return p['discovery_token'] as String;
        }
      }
      return null;
    }

    Future<Map<String, dynamic>> metrics() async =>
        (await nativeChannel.invokeMapMethod<String, dynamic>('mediaMetrics'))!;
    try {
      if (serverRole) {
        server = await tester
            .runAsync(() => HttpServer.bind(InternetAddress.anyIPv4, 43192));
        server!.listen((request) async {
          try {
            if (request.headers.value('Authorization') !=
                'Bearer $fixtureSecret') {
              request.response.statusCode = 403;
              await request.response.close();
              return;
            }
            final input =
                jsonDecode(await utf8.decoder.bind(request).join()) as Map;
            Map<String, dynamic> reply = {};
            switch (request.uri.path) {
              case '/sas':
                remoteSAS = input['sas'] as String?;
                reply = {'match': sas != null && sas == remoteSAS};
              case '/state':
                reply = {
                  'metrics': await metrics(),
                  'transport': engine.mediaStatus(),
                  'starts': starts,
                  'error': terminalError ?? media.error,
                  'rss': ProcessInfo.currentRss,
                  'cpu_ticks': processCpuTicks(),
                  'engine': engine.diagnostics()
                };
              case '/reset':
                sas = null;
                remoteSAS = null;
                reply = {'ok': true};
              case '/stop':
                media.stop();
                reply = {'ok': true};
              case '/send':
                sendRequested = true;
                reply = {'ok': true};
              case '/done':
                done = true;
                reply = {'ok': true};
              default:
                request.response.statusCode = 404;
            }
            request.response.headers.contentType = ContentType.json;
            request.response.write(jsonEncode(reply));
            await request.response.close();
          } catch (error) {
            terminalError = '$error';
            request.response.statusCode = 500;
            await request.response.close();
          }
        });
        debugPrint('READY native Android media peer :43192');
        final deadline = DateTime.now().add(const Duration(minutes: 55));
        while (!done && DateTime.now().isBefore(deadline)) {
          if (sendRequested && peerToken() != null) {
            sendRequested = false;
            engine.startMedia(peerToken()!);
          }
          await tick();
        }
        expect(done, isTrue);
      } else {
        await until(() => peerToken() != null, const Duration(seconds: 30));
        await peer('/reset');
        engine.connectNearby(peerToken()!);
        await until(() => engine.nearbyStatus()['connection'] != null,
            const Duration(seconds: 15));
        engine.startMedia(peerToken()!);
        await until(() => starts == 1, const Duration(seconds: 30));
        var decoded = 0;
        final deadline = DateTime.now().add(const Duration(minutes: 10));
        while (decoded < 60 && DateTime.now().isBefore(deadline)) {
          final status = await peer('/state');
          expect(status['error'], isNull);
          decoded =
              ((status['metrics'] as Map)['decoded_frames'] as num).toInt();
          await tick();
        }
        expect(decoded, greaterThanOrEqualTo(60));
        debugPrint(
            'PASS Linux native capture -> croc UDP -> Android texture: $decoded frames');
        final soakUntil = DateTime.now().add(Duration(seconds: soakSeconds));
        var nextSample = DateTime.now();
        var lastDecoded = decoded;
        var lastProgress = DateTime.now();
        var peakLocalRss = ProcessInfo.currentRss;
        var peakRemoteRss = 0;
        var samples = 0;
        final sampleFile = File('${root.path}/soak.jsonl');
        debugPrint('SOAK samples: ${sampleFile.path}');
        while (DateTime.now().isBefore(soakUntil)) {
          await tick();
          if (DateTime.now().isAfter(nextSample)) {
            final sample = await peer('/state');
            expect(sample['error'], isNull);
            expect((sample['transport'] as Map)['state'], 'streaming');
            expect(engine.mediaStatus()['state'], 'streaming');
            final currentDecoded =
                ((sample['metrics'] as Map)['decoded_frames'] as num).toInt();
            if (currentDecoded > lastDecoded) {
              lastProgress = DateTime.now();
              lastDecoded = currentDecoded;
            }
            expect(
                DateTime.now().difference(lastProgress).inSeconds, lessThan(10),
                reason: 'Decoder stalled during soak');
            final remoteRss = (sample['rss'] as num).toInt();
            if (remoteRss > peakRemoteRss) {
              peakRemoteRss = remoteRss;
            }
            if (ProcessInfo.currentRss > peakLocalRss) {
              peakLocalRss = ProcessInfo.currentRss;
            }
            sampleFile.writeAsStringSync(
                '${jsonEncode({
                      'time': DateTime.now().toUtc().toIso8601String(),
                      'linux_rss': ProcessInfo.currentRss,
                      'linux_cpu_ticks': processCpuTicks(),
                      'linux_metrics': await metrics(),
                      'linux_transport': engine.mediaStatus(),
                      'android': sample,
                    })}\n',
                mode: FileMode.append);
            samples++;
            if (samples % 60 == 0) {
              debugPrint(
                  'SOAK progress sample $samples: decoded=$currentDecoded; RSS Linux=${ProcessInfo.currentRss} Android=$remoteRss');
            }
            nextSample = DateTime.now().add(const Duration(seconds: 1));
          }
        }
        final state = await peer('/state');
        expect(state['error'], isNull);
        debugPrint(
            'SOAK Linux -> Android ${soakSeconds}s: peak RSS Linux=$peakLocalRss Android=$peakRemoteRss; Linux engine=${engine.diagnostics()}; Android=$state');
        media.stop();
        await peer('/stop');
        await until(() => engine.mediaStatus()['state'] == 'off',
            const Duration(seconds: 10));
        if (forwardOnly) {
          await peer('/done');
          return;
        }
        await peer('/reset');
        sas = null;
        remoteSAS = null;
        await peer('/send');
        await until(() => starts == 2, const Duration(seconds: 30));
        decoded = 0;
        final reverseDeadline = DateTime.now().add(const Duration(minutes: 10));
        while (decoded < 60 && DateTime.now().isBefore(reverseDeadline)) {
          final result = await metrics();
          expect(result['error'], isNull);
          decoded = (result['decoded_frames'] as num).toInt();
          await tick();
        }
        expect(decoded, greaterThanOrEqualTo(60));
        debugPrint(
            'PASS Android native capture -> croc UDP -> Linux texture: $decoded frames');
        media.stop();
        await peer('/stop');
        await peer('/done');
      }
    } finally {
      fixtureClock?.cancel();
      fixtureTick.dispose();
      await server?.close(force: true);
      media.dispose();
      engine.close();
      await AppPlatform.setNearby(false);
    }
  }, timeout: const Timeout(Duration(minutes: 60)));
}
