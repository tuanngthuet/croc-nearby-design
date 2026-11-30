import 'dart:ui';
import 'dart:async';
import 'package:croc_nearby_app/crocdrop.dart';
import 'package:croc_nearby_app/main.dart';
import 'package:croc_nearby_app/transfers.dart';
import 'package:desktop_drop/desktop_drop.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

class TestTransfers extends Transfers {
  TestTransfers(super.preferences) {
    peers = const [(token: 'peer-token', name: 'Test Linux', link: 'LAN')];
  }
  int discoveryStarts = 0;
  final discoveryChanges = <bool>[];
  Completer<void>? discoveryGate;
  bool failDiscovery = false;
  @override
  void open() {}
  @override
  bool get ready => true;
  @override
  Future<void> setNearby(bool enabled) async {
    discoveryChanges.add(enabled);
    if (!enabled && discoveryGate != null) await discoveryGate!.future;
    if (enabled && failDiscovery) throw StateError('discovery unavailable');
    nearbyActive = enabled;
    if (enabled) discoveryStarts++;
    notifyListeners();
  }
}

Map<String, dynamic> connected() => {
      'id': 'connection-1',
      'peer_token': 'peer-token',
      'name': 'Test Linux',
      'route': 'lan_direct',
      'remote_busy': false
    };

void main() {
  late TestTransfers transfers;
  setUp(() async {
    SharedPreferences.setMockInitialValues({});
    transfers = TestTransfers(await SharedPreferences.getInstance());
  });
  tearDown(() => transfers.dispose());

  testWidgets('reload restarts active discovery and blocks duplicate taps',
      (tester) async {
    transfers.nearbyActive = true;
    transfers.discoveryGate = Completer<void>();
    await tester.pumpWidget(MaterialApp(home: Home(transfers: transfers)));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('Tìm lại thiết bị'));
    await tester.pump();
    expect(transfers.discoveryRefreshing, isTrue);
    expect(transfers.discoveryChanges, [false]);
    expect(
        tester
            .widget<IconButton>(find.byWidgetPredicate((widget) =>
                widget is IconButton && widget.tooltip == 'Tìm lại thiết bị'))
            .onPressed,
        isNull);
    await transfers.refreshNearby();
    expect(transfers.discoveryChanges, [false]);
    transfers.discoveryGate!.complete();
    await tester.pumpAndSettle();
    expect(transfers.discoveryChanges, [false, true]);
    expect(transfers.discoveryStarts, 1);
    expect(transfers.nearbyActive, isTrue);
    expect(transfers.discoveryRefreshing, isFalse);
    expect(tester.takeException(), isNull);
  });

  test('refresh preserves an accepted connection and active transfers',
      () async {
    transfers.nearbyActive = true;
    transfers.connection = connected();
    await transfers.refreshNearby();
    expect(transfers.connection!['id'], 'connection-1');
    expect(transfers.discoveryChanges, isEmpty);
    transfers.connection = null;
    transfers.job = TransferJob(TransferDirection.send, {}, 'tr', 'at');
    await transfers.refreshNearby();
    expect(transfers.discoveryChanges, isEmpty);
  });

  test('failed refresh releases its guard so it can be retried', () async {
    transfers.nearbyActive = true;
    transfers.failDiscovery = true;
    await expectLater(transfers.refreshNearby(), throwsStateError);
    expect(transfers.discoveryRefreshing, isFalse);
    expect(transfers.nearbyActive, isFalse);
    transfers.failDiscovery = false;
    await transfers.refreshNearby();
    expect(transfers.nearbyActive, isTrue);
    expect(transfers.discoveryChanges, [false, true, true]);
  });

  testWidgets(
      'LAN and BLE lists preserve the selected method for a shared peer',
      (tester) async {
    tester.view.physicalSize = const Size(430, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    transfers.nearbyActive = true;
    transfers.bleStatus = 'available';
    transfers.bluetoothRadioStatus = 'available';
    transfers.wifiDirectStatus = 'available';
    transfers.peers = const [
      (token: 'shared', name: 'Shared device', link: 'LAN · BLE'),
      (token: 'lan', name: 'LAN only', link: 'LAN'),
      (token: 'ble', name: 'BLE only', link: 'BLE'),
    ];
    final choices = <(String, NearbyConnectionMethod)>[];
    await tester.pumpWidget(MaterialApp(
        home: Scaffold(
            body: CrocDropView(
      transfers: transfers,
      onConnect: (token, method) => choices.add((token, method)),
      onSend: (_, text, token, wait) {},
      onRetryDiscovery: () {},
    ))));
    expect(find.text('Shared device'), findsNWidgets(2));
    expect(find.text('LAN only'), findsOneWidget);
    expect(find.text('BLE only'), findsOneWidget);
    await tester.tap(find.text('Shared device').first);
    await tester.ensureVisible(find.text('Shared device').last);
    await tester.tap(find.text('Shared device').last);
    expect(choices, [
      ('shared', NearbyConnectionMethod.lan),
      ('shared', NearbyConnectionMethod.bleWiFiDirect)
    ]);
    expect(tester.takeException(), isNull);
  });

  testWidgets('missing Bluetooth disables BLE while the LAN peer stays usable',
      (tester) async {
    transfers.nearbyActive = true;
    transfers.bluetoothRadioStatus = 'radio_off';
    transfers.wifiDirectStatus = 'unsupported';
    transfers.peers = const [
      (token: 'same', name: 'Shared device', link: 'LAN · BLE')
    ];
    final choices = <NearbyConnectionMethod>[];
    await tester.pumpWidget(MaterialApp(
        home: Scaffold(
            body: CrocDropView(
      transfers: transfers,
      onConnect: (token, method) => choices.add(method),
      onSend: (_, text, token, wait) {},
      onRetryDiscovery: () {},
    ))));
    final rows = tester.widgetList<ListTile>(find.byType(ListTile)).toList();
    expect(rows.map((row) => row.enabled), [true, false]);
    await tester.tap(find.text('Shared device').first);
    expect(choices, [NearbyConnectionMethod.lan]);
    expect(find.text('Bluetooth Linux đang tắt'), findsOneWidget);
    expect(find.text('Wi-Fi Direct không được hỗ trợ trên cấu hình hiện tại'),
        findsOneWidget);
    expect(find.text('Điều kiện còn thiếu'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets(
      'CrocDrop opens only the device list and connects before selecting content',
      (tester) async {
    tester.view.physicalSize = const Size(430, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    transfers.nearbyActive = true;
    final connects = <String>[];
    Widget view() => MaterialApp(
        home: Scaffold(
            body: CrocDropView(
                transfers: transfers,
                onConnect: (token, method) => connects.add(token),
                onSend: (paths, text, token, wait) =>
                    fail('sent before connection'),
                onRetryDiscovery: () {})));
    await tester.pumpWidget(view());
    expect(find.text('Test Linux'), findsOneWidget);
    expect(find.text('Chọn tệp'), findsNothing);
    expect(find.byType(DropTarget), findsNothing);
    await tester.tap(find.text('Test Linux'));
    expect(connects, ['peer-token']);
    expect(find.text('Chọn tệp'), findsNothing);
    transfers.connection = connected();
    await tester.pumpWidget(view());
    expect(find.text('Chọn tệp'), findsOneWidget);
    expect(find.text('Thư mục'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('connected peer selects text then explicitly sends it',
      (tester) async {
    transfers.nearbyActive = true;
    transfers.connection = connected();
    final sends = <(String, String)>[];
    await tester.pumpWidget(MaterialApp(
        home: Scaffold(
            body: CrocDropView(
                transfers: transfers,
                onConnect: (_, method) {},
                onSend: (paths, text, token, wait) => sends.add((text, token)),
                onRetryDiscovery: () {}))));
    await tester.tap(find.text('Văn bản'));
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(TextField), 'CrocDrop fixture');
    await tester.tap(find.text('Chọn văn bản'));
    await tester.pumpAndSettle();
    expect(sends, isEmpty);
    await tester.ensureVisible(find.text('Gửi nội dung'));
    await tester.tap(find.text('Gửi nội dung'));
    expect(sends, [('CrocDrop fixture', 'peer-token')]);
  });

  testWidgets(
      'connected file drop prepares content without sending prematurely',
      (tester) async {
    transfers.nearbyActive = true;
    transfers.connection = connected();
    final sends = <List<String>>[];
    await tester.pumpWidget(MaterialApp(
        home: Scaffold(
            body: CrocDropView(
                transfers: transfers,
                onConnect: (_, method) {},
                onSend: (paths, text, token, wait) => sends.add(paths),
                onRetryDiscovery: () {}))));
    tester.widget<DropTarget>(find.byType(DropTarget)).onDragDone!(
        DropDoneDetails(
            files: [DropItemFile('/tmp/fixture.txt')],
            localPosition: Offset.zero,
            globalPosition: Offset.zero));
    await tester.pumpAndSettle();
    expect(sends, isEmpty);
    expect(find.text('fixture.txt'), findsOneWidget);
    await tester.ensureVisible(find.text('Gửi nội dung'));
    await tester.tap(find.text('Gửi nội dung'));
    expect(sends.single, ['/tmp/fixture.txt']);
  });

  testWidgets(
      'Streaming shares the connection screen and uses the accepted device',
      (tester) async {
    tester.view.physicalSize = const Size(1100, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    transfers.nearbyActive = true;
    await tester.pumpWidget(MaterialApp(home: Home(transfers: transfers)));
    await tester.pumpAndSettle();
    expect(find.byType(SegmentedButton<bool>), findsNothing);
    expect(find.text('Kết nối thiết bị'), findsOneWidget);
    expect(find.text('Kết nối qua LAN'), findsWidgets);
    expect(find.text('BLE → Wi-Fi Direct'), findsOneWidget);
    expect(find.widgetWithText(FilledButton, 'Chia sẻ màn hình'), findsNothing);
    expect(find.text('Streaming'), findsNothing);
    expect(find.text('CrocDrop + Streaming'), findsOneWidget);
    transfers.connection = connected();
    transfers.notifyListeners();
    await tester.pumpAndSettle();
    expect(find.byType(SegmentedButton<bool>), findsOneWidget);
    await tester.tap(find.descendant(
        of: find.byType(SegmentedButton<bool>),
        matching: find.text('Chia sẻ màn hình')));
    await tester.pumpAndSettle();
    expect(find.text('Đã kết nối với Test Linux'), findsOneWidget);
    expect(
        find.widgetWithText(FilledButton, 'Chia sẻ màn hình'), findsOneWidget);
    expect(find.text('Kết nối thiết bị'), findsNothing);
    await tester.tap(find.descendant(
        of: find.byType(SegmentedButton<bool>),
        matching: find.text('Gửi tệp')));
    await tester.pumpAndSettle();
    expect(find.text('Chọn tệp'), findsOneWidget);
    transfers.connection = null;
    transfers.notifyListeners();
    await tester.pumpAndSettle();
    expect(find.byType(SegmentedButton<bool>), findsNothing);
    expect(find.text('Kết nối thiết bị'), findsOneWidget);
    expect(find.widgetWithText(FilledButton, 'Chia sẻ màn hình'), findsNothing);
  });

  testWidgets(
      'mobile merged tab preserves the device across modes and navigation',
      (tester) async {
    tester.view.physicalSize = const Size(430, 940);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    transfers.nearbyActive = true;
    final session = connected();
    transfers.connection = session;
    await tester.pumpWidget(MaterialApp(home: Home(transfers: transfers)));
    await tester.pumpAndSettle();
    expect(
        tester.widget<NavigationBar>(find.byType(NavigationBar)).destinations,
        hasLength(2));
    await tester.tap(find.descendant(
        of: find.byType(SegmentedButton<bool>),
        matching: find.text('Chia sẻ màn hình')));
    await tester.pumpAndSettle();
    expect(find.text('Đã kết nối với Test Linux'), findsOneWidget);
    await tester.tap(find.descendant(
        of: find.byType(NavigationBar), matching: find.text('Croc Chat')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('CrocDrop + Streaming'));
    await tester.pumpAndSettle();
    expect(find.text('Đã kết nối với Test Linux'), findsOneWidget);
    expect(identical(transfers.connection, session), isTrue);
    await tester.tap(find.descendant(
        of: find.byType(SegmentedButton<bool>),
        matching: find.text('Gửi tệp')));
    await tester.pumpAndSettle();
    expect(find.text('Chọn tệp'), findsOneWidget);
    await tester.tap(find.byTooltip('Tác vụ'));
    await tester.pumpAndSettle();
    expect(
        tester.widget<NavigationBar>(find.byType(NavigationBar)).selectedIndex,
        0);
    expect(tester.takeException(), isNull);
  });

  test('Stopping sharing keeps the accepted device session', () {
    transfers.connection = connected();
    final session = transfers.connection;
    transfers.job = TransferJob(
        TransferDirection.send, const {'media': true}, 'screen-1', 'attempt-1')
      ..route = 'quic_udp_lan'
      ..state = 'transferring';
    transfers.stopSharing();
    expect(identical(transfers.connection, session), isTrue);
    expect(transfers.connection!['id'], 'connection-1');
  });

  for (final direction in TransferDirection.values) {
    testWidgets(
        '$direction shows progress, success check then returns to the connected composer',
        (tester) async {
      tester.view.physicalSize = const Size(430, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.resetPhysicalSize);
      addTearDown(tester.view.resetDevicePixelRatio);
      transfers.nearbyActive = true;
      transfers.connection = connected();
      await tester.pumpWidget(MaterialApp(home: Home(transfers: transfers)));
      await tester.pumpAndSettle();
      final job = TransferJob(
          direction, {'peer_token': 'peer-token'}, 'file-1', 'attempt-1')
        ..route = 'lan_direct'
        ..state = 'transferring'
        ..bytesTotal = 1000
        ..bytesDone = 500;
      transfers.job = job;
      transfers.notifyListeners();
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));
      expect(find.text('50%'), findsOneWidget);
      expect(find.byType(LinearProgressIndicator), findsOneWidget);
      job.state = 'completed';
      if (direction == TransferDirection.receive) {
        job.destination = '/tmp/received-fixture';
      }
      job.bytesDone = 1000;
      job.finishedAt = DateTime.now();
      transfers.notifyListeners();
      await tester.pump();
      expect(find.byIcon(Icons.check_circle_rounded), findsOneWidget);
      expect(
          find.text(direction == TransferDirection.send
              ? 'Gửi thành công'
              : 'Nhận thành công'),
          findsOneWidget);
      if (direction == TransferDirection.receive) {
        expect(find.text('Đã lưu tại /tmp/received-fixture'), findsOneWidget);
        expect(find.text('Mở thư mục đã nhận'), findsOneWidget);
      }
      await tester.pump(const Duration(seconds: 2));
      await tester.pumpAndSettle();
      if (direction == TransferDirection.receive) {
        expect(find.text('Mở thư mục'), findsOneWidget);
      }
      expect(find.text('Chọn tệp'), findsOneWidget);
      expect(transfers.connection?['id'], 'connection-1');
      expect(tester.takeException(), isNull);
    });
  }

  testWidgets('spatial cards respond to pointer hover', (tester) async {
    await tester.pumpWidget(const MaterialApp(
        home: Scaffold(
            body: Center(
                child: SizedBox(
                    width: 300,
                    height: 160,
                    child: SpatialSurface(child: Text('Peer')))))));
    final gesture = await tester.createGesture(kind: PointerDeviceKind.mouse);
    await gesture.addPointer(location: const Offset(5, 5));
    await gesture.moveTo(tester.getCenter(find.text('Peer')));
    await tester.pumpAndSettle();
    final surface =
        tester.widget<AnimatedContainer>(find.byType(AnimatedContainer));
    expect(surface.transform!.storage[13], lessThan(0));
    await gesture.removePointer();
  });
}
