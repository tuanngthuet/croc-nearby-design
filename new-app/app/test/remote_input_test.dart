import 'package:croc_nearby_app/media.dart';
import 'package:croc_nearby_app/remote_input.dart';
import 'package:flutter/gestures.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';

class InputMedia extends ChangeNotifier implements MediaController {
  @override
  bool controlling = true;
  @override
  bool controlAllowed = true;
  @override
  String state = 'streaming';
  final events = <Map<String, dynamic>>[];
  @override
  bool sendInput(List<Map<String, dynamic>> batch) {
    events.addAll(batch);
    return true;
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

void main() {
  late InputMedia media;
  Future<void> mount(WidgetTester tester) async {
    await tester.pumpWidget(MaterialApp(
        home: Scaffold(
            body: Center(
      child: SizedBox(
          width: 200,
          height: 100,
          child: RemoteInputSurface(
              media: media,
              touchpad: false,
              child: const ColoredBox(color: Colors.blue))),
    ))));
  }

  setUp(() => media = InputMedia());

  testWidgets('touch maps video coordinates and reuses bounded finger IDs',
      (tester) async {
    await mount(tester);
    final origin = tester.getTopLeft(find.byType(RemoteInputSurface));
    final finger =
        await tester.startGesture(origin + const Offset(50, 75), pointer: 103);
    expect(media.events.first, containsPair('id', 0));
    expect(media.events.first['x'], .25);
    expect(media.events.first['y'], .75);
    await finger.up();
    expect(media.events.last['phase'], 'up');
    media.events.clear();
    final next =
        await tester.startGesture(origin + const Offset(100, 50), pointer: 200);
    expect(media.events.first['id'], 0);
    await next.up();
  });

  testWidgets('outside video and revoked permission send no input',
      (tester) async {
    await mount(tester);
    await tester.tapAt(const Offset(5, 5));
    expect(media.events, isEmpty);
    media.controlAllowed = false;
    await mount(tester);
    await tester.tap(find.byType(RemoteInputSurface));
    expect(media.events, isEmpty);
  });

  testWidgets('mouse button and physical keyboard release on blur',
      (tester) async {
    await mount(tester);
    final center = tester.getCenter(find.byType(RemoteInputSurface));
    final mouse =
        await tester.startGesture(center, kind: PointerDeviceKind.mouse);
    await tester.pump();
    expect(media.events, contains(containsPair('button', 'left')));
    await tester.sendKeyDownEvent(LogicalKeyboardKey.keyA,
        physicalKey: PhysicalKeyboardKey.keyA);
    expect(media.events.last, containsPair('code', 'KeyA'));
    FocusManager.instance.primaryFocus?.unfocus();
    await tester.pump();
    expect(media.events.last['type'], 'releaseAll');
    await tester.sendKeyUpEvent(LogicalKeyboardKey.keyA,
        physicalKey: PhysicalKeyboardKey.keyA);
    await mouse.up();
  });

  testWidgets('backgrounding the app releases held input', (tester) async {
    await mount(tester);
    await tester.tap(find.byType(RemoteInputSurface));
    media.events.clear();
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
    expect(media.events.last['type'], 'releaseAll');
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
    await tester.pump();
  });

  testWidgets('coalesced moves cannot leak after control is revoked',
      (tester) async {
    await mount(tester);
    final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
    final center = tester.getCenter(find.byType(RemoteInputSurface));
    await mouse.addPointer(location: center);
    await mouse.moveTo(center + const Offset(10, 10));
    media.controlAllowed = false;
    await mount(tester);
    media.events.clear();
    await tester.pump(const Duration(milliseconds: 20));
    expect(media.events, isEmpty);
    await mouse.removePointer();
  });
}
