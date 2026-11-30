import 'package:croc_nearby_app/media.dart';
import 'package:croc_nearby_app/platform_files.dart';
import 'package:croc_nearby_app/streaming.dart';
import 'package:croc_nearby_app/transfers.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

class FakeVideo extends ChangeNotifier implements MediaController {
  @override
  String state = 'streaming';
  @override
  bool controlAllowed = false;
  @override
  bool controlling = false;
  @override
  int targetBitrate = 8000000;
  @override
  int? texture = 42;
  @override
  int videoWidth = 720;
  @override
  int videoHeight = 1600;
  @override
  bool available = true;
  @override
  String? error;
  @override
  int frames = 120;
  @override
  int dropped = 0;
  @override
  String direction = 'receive';
  @override
  bool starting = false;
  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

class VideoTransfers extends Transfers {
  VideoTransfers(super.preferences);
  int stops = 0;
  @override
  void open() {}
  @override
  void stopSharing() {
    stops++;
  }
}

void main() {
  late FakeVideo video;
  late VideoTransfers transfers;
  late List<bool> fullscreenCalls;
  setUp(() async {
    SharedPreferences.setMockInitialValues({});
    video = FakeVideo();
    transfers = VideoTransfers(await SharedPreferences.getInstance())
      ..media = video
      ..connection = {
        'id': 'same-session',
        'name': 'OPPO',
        'peer_token': 'peer'
      };
    video.addListener(transfers.notifyListeners);
    fullscreenCalls = [];
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(nativeChannel, (call) async {
      if (call.method == 'windowFullscreen') {
        fullscreenCalls.add(call.arguments as bool);
      }
      return null;
    });
  });
  tearDown(() {
    transfers.dispose();
  });

  Future<void> show(WidgetTester tester, Size size) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    await tester.pumpWidget(MaterialApp(
        home: Scaffold(
      body: ListenableBuilder(
          listenable: transfers,
          builder: (context, child) => StreamingView(transfers: transfers)),
    )));
    await tester.pumpAndSettle();
  }

  void expectContained(WidgetTester tester, double ratio) {
    final frame =
        tester.getRect(find.byKey(const ValueKey('stream-video-frame')).last);
    final player = tester.getRect(find.byType(ScreenVideoPlayer).last);
    expect(frame.width / frame.height, closeTo(ratio, .001));
    expect(frame.left, greaterThanOrEqualTo(player.left - .01));
    expect(frame.top, greaterThanOrEqualTo(player.top - .01));
    expect(frame.right, lessThanOrEqualTo(player.right + .01));
    expect(frame.bottom, lessThanOrEqualTo(player.bottom + .01));
    final widget =
        tester.widget<ScreenVideoPlayer>(find.byType(ScreenVideoPlayer).last);
    final surface = tester
        .getRect(find.byKey(const ValueKey('stream-player-surface')).last);
    if (!widget.fullscreen) {
      expect(surface, frame,
          reason: 'Normal view must hug the video without black bars');
      final button =
          tester.getRect(find.byKey(const ValueKey('stream-fullscreen')).last);
      expect(button.right, lessThanOrEqualTo(frame.right));
      expect(button.bottom, lessThanOrEqualTo(frame.bottom));
    } else {
      expect(surface, player,
          reason: 'Fullscreen keeps a black background across the viewport');
    }
  }

  for (final size in [
    const Size(1100, 700),
    const Size(320, 260),
    const Size(430, 850)
  ]) {
    testWidgets('portrait and landscape video fit viewport $size',
        (tester) async {
      await show(tester, size);
      expectContained(tester, 720 / 1600);
      expect(find.text('Dừng chia sẻ'), findsOneWidget);
      expect(
          tester
              .getRect(find.byKey(const ValueKey('stream-fullscreen')))
              .bottom,
          lessThanOrEqualTo(size.height));
      video.videoWidth = 1920;
      video.videoHeight = 1080;
      video.notifyListeners();
      await tester.pump();
      expectContained(tester, 1920 / 1080);
      tester.view.physicalSize = Size(size.height, size.width);
      await tester.pumpAndSettle();
      expectContained(tester, 1920 / 1080);
      expect(tester.takeException(), isNull);
    });
  }

  testWidgets(
      'fullscreen reuses texture, tracks rotation and exits with Escape',
      (tester) async {
    await show(tester, const Size(1100, 700));
    await tester.tap(find.byTooltip('Toàn màn hình'));
    await tester.pumpAndSettle();
    expect(fullscreenCalls, [true]);
    expect(tester.getSize(find.byType(ScreenVideoPlayer).last),
        const Size(1100, 700));
    expect(tester.widget<Texture>(find.byType(Texture).last).textureId, 42);
    video.videoWidth = 1600;
    video.videoHeight = 720;
    video.notifyListeners();
    await tester.pump();
    expectContained(tester, 1600 / 720);
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pumpAndSettle();
    expect(fullscreenCalls, [true, false]);
    expect(find.byTooltip('Toàn màn hình'), findsOneWidget);
    expect(transfers.stops, 0);
    expect(transfers.connection!['id'], 'same-session');
    expect(tester.takeException(), isNull);
  });

  testWidgets(
      'exit button and remote stop close fullscreen without disconnecting',
      (tester) async {
    await show(tester, const Size(1100, 700));
    await tester.tap(find.byTooltip('Toàn màn hình'));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('Thoát toàn màn hình (Esc)'));
    await tester.pumpAndSettle();
    expect(fullscreenCalls, [true, false]);
    await tester.tap(find.byTooltip('Toàn màn hình'));
    await tester.pumpAndSettle();
    video.state = 'off';
    video.texture = null;
    video.notifyListeners();
    await tester.pumpAndSettle();
    expect(fullscreenCalls, [true, false, true, false]);
    expect(find.byType(ScreenVideoPlayer), findsNothing);
    expect(transfers.stops, 0);
    expect(transfers.connection!['id'], 'same-session');
    expect(tester.takeException(), isNull);
  });
}
