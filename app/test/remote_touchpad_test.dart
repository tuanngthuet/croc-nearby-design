import 'package:croc_nearby_app/remote_input.dart';
import 'package:croc_nearby_app/remote_keyboard.dart';
import 'package:croc_nearby_app/streaming.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'remote_input_test.dart' show InputMedia;

void main() {
  late InputMedia media;
  Future<void> mount(WidgetTester tester) async {
    await tester.pumpWidget(MaterialApp(
        home: Scaffold(
            body: Center(
      child: SizedBox(
          width: 300,
          height: 200,
          child: RemoteInputSurface(
              touchpad: true,
              media: media,
              child: const ColoredBox(color: Colors.blue))),
    ))));
  }

  setUp(() => media = InputMedia());

  testWidgets('fullscreen mobile background also works as touchpad',
      (tester) async {
    await tester.pumpWidget(MaterialApp(
        home: Scaffold(
            body: Center(
                child: SizedBox(
      width: 600,
      height: 400,
      child: ScreenVideoPlayer(
        media: media,
        texture: 1,
        width: 100,
        height: 200,
        fullscreen: true,
        onFullscreen: () {},
      ),
    )))));
    final bounds =
        tester.getRect(find.byKey(const ValueKey('stream-player-surface')));
    await tester.tapAt(bounds.topLeft + const Offset(30, 200));
    expect(media.events, [
      {'type': 'mouseButton', 'button': 'left', 'down': true},
      {'type': 'mouseButton', 'button': 'left', 'down': false},
    ]);
  });

  testWidgets('one finger moves relatively and taps click at existing cursor',
      (tester) async {
    await mount(tester);
    final p = tester.getCenter(find.byType(RemoteInputSurface));
    await tester.tapAt(p);
    expect(media.events, [
      {'type': 'mouseButton', 'button': 'left', 'down': true},
      {'type': 'mouseButton', 'button': 'left', 'down': false},
    ]);
    media.events.clear();
    final finger = await tester.startGesture(p);
    await finger.moveBy(const Offset(25, 10));
    await finger.up();
    expect(media.events, [
      {'type': 'mouseDelta', 'dx': 50.0, 'dy': 20.0}
    ]);
  });

  testWidgets('two finger tap right clicks once; lifting one never moves mouse',
      (tester) async {
    await mount(tester);
    final p = tester.getCenter(find.byType(RemoteInputSurface));
    final a = await tester.startGesture(p - const Offset(40, 0), pointer: 1);
    final b = await tester.startGesture(p + const Offset(40, 0), pointer: 2);
    await a.up();
    await b.up();
    expect(media.events, [
      {'type': 'mouseButton', 'button': 'right', 'down': true},
      {'type': 'mouseButton', 'button': 'right', 'down': false},
    ]);
  });

  testWidgets('two finger drag scrolls without click or pointer motion',
      (tester) async {
    await mount(tester);
    final p = tester.getCenter(find.byType(RemoteInputSurface));
    final a = await tester.startGesture(p - const Offset(40, 0), pointer: 1);
    final b = await tester.startGesture(p + const Offset(40, 0), pointer: 2);
    await a.moveBy(const Offset(0, 30));
    await b.moveBy(const Offset(0, 30));
    await a.up();
    await b.moveBy(const Offset(10, 0));
    await b.up();
    expect(media.events, isNotEmpty);
    expect(media.events.every((e) => e['type'] == 'wheel'), isTrue);
    expect(media.events.any((e) => (e['dy'] as double) < 0), isTrue);
  });

  testWidgets('pinch zooms local video without remote scroll', (tester) async {
    await mount(tester);
    final p = tester.getCenter(find.byType(RemoteInputSurface));
    final a = await tester.startGesture(p - const Offset(40, 0), pointer: 1);
    final b = await tester.startGesture(p + const Offset(40, 0), pointer: 2);
    await a.moveBy(const Offset(-30, 0));
    await b.moveBy(const Offset(30, 0));
    await tester.pump();
    expect(
        tester
            .widget<Transform>(find.descendant(
                of: find.byType(RemoteInputSurface),
                matching: find.byType(Transform)))
            .transform
            .storage[0],
        greaterThan(1));
    await a.up();
    await b.up();
    expect(media.events, isEmpty);
  });

  testWidgets('hold drags and cancellation releases left button',
      (tester) async {
    await mount(tester);
    final finger = await tester
        .startGesture(tester.getCenter(find.byType(RemoteInputSurface)));
    await tester.pump(const Duration(milliseconds: 500));
    expect(media.events.last,
        {'type': 'mouseButton', 'button': 'left', 'down': true});
    await finger.moveBy(const Offset(25, 0));
    expect(media.events.last['type'], 'mouseDelta');
    await finger.cancel();
    expect(
        media.events,
        contains(
            equals({'type': 'mouseButton', 'button': 'left', 'down': false})));
  });

  testWidgets('revocation cancels pending long press', (tester) async {
    await mount(tester);
    final finger = await tester
        .startGesture(tester.getCenter(find.byType(RemoteInputSurface)));
    media.controlAllowed = false;
    await mount(tester);
    await tester.pump(const Duration(seconds: 1));
    await finger.up();
    expect(media.events, isEmpty);
  });

  testWidgets(
      'OS keyboard sends live text, IME corrections, emoji and backspace',
      (tester) async {
    await tester.pumpWidget(
        MaterialApp(home: Scaffold(body: RemoteKeyboardButton(media: media))));
    await tester.tap(find.byTooltip('Bàn phím thiết bị'));
    await tester.pump();
    expect(tester.testTextInput.isVisible, isTrue);
    tester.testTextInput.updateEditingValue(const TextEditingValue(
        text: '\u200ba',
        selection: TextSelection.collapsed(offset: 2),
        composing: TextRange(start: 1, end: 2)));
    expect(media.events.last, {'type': 'text', 'text': 'a'});
    tester.testTextInput.updateEditingValue(const TextEditingValue(
        text: '\u200bá', selection: TextSelection.collapsed(offset: 2)));
    expect(media.events.sublist(1), [
      {'type': 'key', 'code': 'Backspace', 'down': true},
      {'type': 'key', 'code': 'Backspace', 'down': false},
      {'type': 'text', 'text': 'á'},
    ]);
    tester.testTextInput.updateEditingValue(const TextEditingValue(
        text: '\u200bá😄', selection: TextSelection.collapsed(offset: 4)));
    expect(media.events.last, {'type': 'text', 'text': '😄'});
    tester.testTextInput.updateEditingValue(const TextEditingValue(
        text: '\u200bá😄\n', selection: TextSelection.collapsed(offset: 5)));
    expect(media.events.sublist(media.events.length - 2), [
      {'type': 'key', 'code': 'Enter', 'down': true},
      {'type': 'key', 'code': 'Enter', 'down': false},
    ]);
    media.controlAllowed = false;
    media.notifyListeners();
    await tester.pump();
    final count = media.events.length;
    tester
        .widget<TextField>(find.byKey(const ValueKey('remote-ime')))
        .controller!
        .text = 'blocked';
    expect(media.events.length, count);
  });

  testWidgets('backspace on an empty mobile editor is forwarded',
      (tester) async {
    await tester.pumpWidget(
        MaterialApp(home: Scaffold(body: RemoteKeyboardButton(media: media))));
    await tester.tap(find.byTooltip('Bàn phím thiết bị'));
    await tester.pump();
    tester.testTextInput.updateEditingValue(const TextEditingValue(
        text: '', selection: TextSelection.collapsed(offset: 0)));
    expect(media.events, [
      {'type': 'key', 'code': 'Backspace', 'down': true},
      {'type': 'key', 'code': 'Backspace', 'down': false},
    ]);
  });
}
