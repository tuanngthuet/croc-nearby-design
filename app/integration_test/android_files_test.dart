import 'dart:io';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:integration_test/integration_test.dart';
import 'package:croc_nearby_app/engine.dart';
import 'package:croc_nearby_app/media.dart';
import 'package:croc_nearby_app/platform_files.dart';

const fixtureText = 'Croc SAF fixture · tiếng Việt · 2026-11-26\n';
void main() {
  IntegrationTestWidgetsFlutterBinding.ensureInitialized();
  testWidgets('Android SAF picker, export and Activity recreation',
      (tester) async {
    await tester.runAsync(() async {
      await AppPlatform.initialize();
      await nativeChannel.invokeMethod('keepAwake', true);
    });
    await tester.pumpWidget(const MaterialApp(
        home: Scaffold(
            body: SafeArea(child: Text('Croc · Kiểm thử chọn và xuất tệp')))));
    final engine = Engine.open();
    final media = MediaController(engine.nativeHandle, engine.nativeLibrary);
    try {
      await tester.runAsync(() => media.ready);
      debugPrint(
          'SAF STEP select croc-saf-fixture.txt in the Android file picker');
      final files = await tester.runAsync(openFiles);
      expect(files, hasLength(1));
      expect(await File(files!.single.path).readAsString(), fixtureText);
      expect(files.single.path,
          startsWith('${AppPlatform.paths!['cache']}/send-'));
      debugPrint('PASS SAF file import and content');
      debugPrint('SAF STEP select the croc-saf-fixture folder');
      final folder =
          await tester.runAsync(() => getDirectoryPath(forSending: true));
      expect(folder, isNotNull);
      expect(await File('$folder/croc-saf-fixture.txt').readAsString(),
          fixtureText);
      expect(File('$folder/zero.bin').lengthSync(), 0);
      expect(Directory('$folder/empty').existsSync(), isTrue);
      debugPrint('PASS SAF recursive folder, Unicode, empty file/directory');
      final received =
          Directory('${AppPlatform.paths!['home']}/received/saf-export-fixture')
            ..createSync(recursive: true);
      File('${received.path}/tệp.txt').writeAsStringSync(fixtureText);
      File('${received.path}/zero.bin').writeAsBytesSync([]);
      Directory('${received.path}/empty').createSync();
      debugPrint('SAF STEP choose Download/croc-saf-exports as the export parent');
      await tester.runAsync(() => AppPlatform.openFolder(received.path));
      debugPrint(
          'PASS SAF export completed; verify Download/croc-saf-exports/Croc-* on the device');
      final handle = engine.nativeHandle;
      await nativeChannel.invokeMethod('recreateActivity');
      await tester
          .runAsync(() => Future<void>.delayed(const Duration(seconds: 2)));
      final paths =
          await nativeChannel.invokeMapMethod<String, dynamic>('paths');
      expect(paths!['home'], AppPlatform.paths!['home']);
      expect(engine.nativeHandle, handle);
      expect(engine.mediaStatus()['state'], 'off');
      await nativeChannel.invokeMethod('keepAwake', true);
      debugPrint(
          'PASS Activity recreation preserves engine and platform channel');
    } finally {
      media.dispose();
      engine.close();
    }
  }, timeout: const Timeout(Duration(minutes: 10)));
}
