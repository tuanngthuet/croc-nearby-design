import 'package:croc_nearby_app/croc_chat.dart';
import 'package:croc_nearby_app/transfers.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

class ChatTransfers extends Transfers {
  ChatTransfers(super.preferences);
  final calls = <Map<String, Object?>>[];
  @override
  void open() {}
  @override
  bool get ready => true;
  @override
  void send({List<String> paths = const [], String text = ''}) {
    calls.add({'operation': 'code_send', 'paths': paths, 'text': text});
    job = TransferJob(TransferDirection.send, {'paths': paths},
        'send-${calls.length}', 'attempt-${calls.length}')
      ..code = 'alpha-bravo-charlie'
      ..state = 'awaiting_peer';
    notifyListeners();
  }

  @override
  Future<void> receive(String code, String directory) async {
    if (!await ensureReceiveDirectory()) return;
    calls.add(
        {'operation': 'code_receive', 'code': code, 'directory': destination});
    job = TransferJob(TransferDirection.receive, {'code': code},
        'receive-${calls.length}', 'attempt-${calls.length}')
      ..state = 'connecting';
    notifyListeners();
  }

  @override
  void respond(bool accept, {bool trust = false}) {
    calls.add({'operation': 'consent', 'accept': accept});
    job?.consent = null;
    job?.state = accept ? 'transferring' : 'cancelled';
    notifyListeners();
  }

  @override
  Future<Map<String, dynamic>> savedAction(Map<String, Object?> request) async {
    calls.add(request);
    return {'ok': true};
  }

  @override
  Future<void> pairSaved(String code) async {
    calls.add({'operation': 'pair', 'code': code});
    job = TransferJob(
        code.isEmpty ? TransferDirection.send : TransferDirection.receive,
        {'saved_pair': true},
        'pair',
        'attempt')
      ..code = code.isEmpty ? 'alpha-bravo-charlie' : null
      ..state = 'awaiting_peer';
    notifyListeners();
  }

  @override
  void cancel() {
    job?.state = 'cancelled';
    job?.finishedAt = DateTime.now();
    notifyListeners();
  }
}

void main() {
  late ChatTransfers transfers;
  setUp(() async {
    SharedPreferences.setMockInitialValues({});
    transfers = ChatTransfers(await SharedPreferences.getInstance());
    transfers.savedDevices = {
      'available': true,
      'name': 'Máy của tôi',
      'online_peers': [
        'peer-1'
      ], // Old native snapshots must not imply presence.
      'fcm_registered': true,
      'peers': [
        {
          'device_id': 'peer-1',
          'name': 'Điện thoại',
          'confirmed': true,
          'linked': true,
          'aliases': ['old-peer']
        }
      ],
      'jobs': [
        {
          'request_id': 'msg-1',
          'peer_id': 'old-peer',
          'state': 'sent',
          'incoming': false,
          'created_at': 1000,
          'kind': 'text',
          'text': 'Tin đã gửi',
          'delivered_at': 0
        }
      ]
    };
  });
  tearDown(() => transfers.dispose());
  Future<void> show(WidgetTester tester, {double width = 430}) async {
    tester.view.physicalSize = Size(width, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    await tester.pumpWidget(MaterialApp(
        home: Scaffold(
            body: CrocChatView(transfers: transfers, onLegacy: () {}))));
  }

  testWidgets('code transfer buttons sit above connect on mobile and desktop',
      (tester) async {
    for (final width in [360.0, 1100.0]) {
      await show(tester, width: width);
      for (final title in ['Nhận file', 'Gửi file']) {
        expect(tester.getCenter(find.text(title)).dy,
            lessThan(tester.getCenter(find.text('Kết nối thiết bị')).dy));
      }
      expect(tester.takeException(), isNull);
    }
  });

  testWidgets(
      'file picker stages files; send uses code transfer and can reopen',
      (tester) async {
    const picker = MethodChannel('plugins.flutter.io/file_selector');
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(picker, (call) async {
      expect(call.method, 'openFile');
      return ['/tmp/tệp thử.txt', '/tmp/photo.png'];
    });
    addTearDown(() => TestDefaultBinaryMessengerBinding
        .instance.defaultBinaryMessenger
        .setMockMethodCallHandler(picker, null));
    await show(tester);
    await tester.tap(find.text('Gửi file'));
    await tester.pumpAndSettle();
    expect(
        tester
            .widget<FilledButton>(find.widgetWithText(FilledButton, 'Gửi'))
            .onPressed,
        isNull);
    await tester.tap(find.text('Chọn file'));
    await tester.pumpAndSettle();
    expect(find.text('tệp thử.txt'), findsOneWidget);
    expect(transfers.calls, isEmpty);
    await tester.tap(find.widgetWithText(FilledButton, 'Gửi'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 350));
    expect(transfers.calls.single, {
      'operation': 'code_send',
      'paths': ['/tmp/tệp thử.txt', '/tmp/photo.png'],
      'text': ''
    });
    expect(find.text('alpha-bravo-charlie'), findsOneWidget);
    await tester.tap(find.text('Đóng'));
    await tester.pumpAndSettle();
    expect(transfers.busy, isTrue);
    await tester.tap(find.text('Xem lượt truyền bằng mã'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 350));
    expect(find.text('alpha-bravo-charlie'), findsOneWidget);
    await tester.tap(find.text('Hủy truyền'));
    await tester.pumpAndSettle();
    expect(transfers.job?.state, 'cancelled');
    expect(tester.takeException(), isNull);
  });

  testWidgets(
      'receive reuses the first chosen folder and accepts original codes',
      (tester) async {
    const picker = MethodChannel('plugins.flutter.io/file_selector');
    var folderPicks = 0;
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(picker, (call) async {
      expect(call.method, 'getDirectoryPath');
      folderPicks++;
      return '/tmp';
    });
    addTearDown(() => TestDefaultBinaryMessengerBinding
        .instance.defaultBinaryMessenger
        .setMockMethodCallHandler(picker, null));
    await show(tester);
    for (final code in ['alpha-bravo-charlie', '1234-alpha-bravo']) {
      await tester.tap(find.text('Nhận file'));
      await tester.pumpAndSettle();
      await tester.enterText(find.byType(TextField), code);
      await tester.pump();
      expect(transfers.busy, isFalse);
      await tester.tap(find.widgetWithText(FilledButton, 'Nhận'));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 350));
      expect(transfers.calls.last,
          {'operation': 'code_receive', 'code': code, 'directory': '/tmp'});
      transfers.job!.consent = {
        'kind': 'accept',
        'files_count': 1,
        'folder_count': 0
      };
      transfers.notifyListeners();
      await tester.pump();
      await tester.tap(find.widgetWithText(FilledButton, 'Đồng ý'));
      await tester.pump();
      expect(transfers.calls.last, {'operation': 'consent', 'accept': true});
      transfers.job!
        ..state = 'completed'
        ..finishedAt = DateTime.now();
      transfers.notifyListeners();
      await tester.pumpAndSettle();
      await tester.tap(find.text('Đóng'));
      await tester.pumpAndSettle();
    }
    expect(folderPicks, 1);
    expect(transfers.preferences.getBool('receive_directory_selected'), isTrue);
    expect(tester.takeException(), isNull);
  });

  testWidgets('cancelling first receive folder leaves the popup ready to retry',
      (tester) async {
    const picker = MethodChannel('plugins.flutter.io/file_selector');
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(picker, (call) async => null);
    addTearDown(() => TestDefaultBinaryMessengerBinding
        .instance.defaultBinaryMessenger
        .setMockMethodCallHandler(picker, null));
    await show(tester);
    await tester.tap(find.text('Nhận file'));
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(TextField), 'alpha-bravo-charlie');
    await tester.pump();
    await tester.tap(find.widgetWithText(FilledButton, 'Nhận'));
    await tester.pumpAndSettle();
    expect(transfers.calls, isEmpty);
    expect(transfers.job, isNull);
    expect(find.byType(TextField), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  test('chat uses Croc terminal status without delivery receipts', () {
    expect(
        chatDeliveryLabel({'state': 'completed', 'incoming': false}), 'Đã gửi');
    expect(
        chatDeliveryLabel({'state': 'completed', 'incoming': false}), 'Đã gửi');
    expect(chatDeliveryLabel({'state': 'received', 'incoming': true}),
        contains('Đang lưu'));
  });

  testWidgets(
      'mobile conversation retains OS UUID aliases and sends through engine',
      (tester) async {
    await show(tester);
    await tester.tap(find.text('Điện thoại'));
    await tester.pumpAndSettle();
    expect(find.text('Tin đã gửi'), findsOneWidget);
    expect(find.text('Đang online'), findsNothing);
    expect(find.text('Chưa kết nối'), findsNothing);
    expect(find.textContaining('Đã gửi'), findsOneWidget);
    await tester.enterText(find.byType(TextField), 'Xin chào từ điện thoại');
    await tester.tap(find.byTooltip('Gửi tin nhắn'));
    await tester.pumpAndSettle();
    expect(transfers.calls, [
      {
        'operation': 'send',
        'peer_id': 'peer-1',
        'text': 'Xin chào từ điện thoại'
      }
    ]);
    final row =
        (transfers.savedDevices['jobs'] as List).single as Map<String, dynamic>;
    row['state'] = 'completed';
    transfers.notifyListeners();
    await tester.pumpAndSettle();
    expect(find.textContaining('Chờ xác nhận'), findsNothing);
    expect(find.byIcon(Icons.done_all), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('reused native transfer IDs only animate the current message',
      (tester) async {
    final rows = transfers.savedDevices['jobs'] as List;
    rows.single['transfer_id'] = 'tr_1';
    rows.add({
      'request_id': 'msg-2',
      'peer_id': 'peer-1',
      'state': 'started',
      'incoming': false,
      'created_at': 2000,
      'kind': 'text',
      'text': 'Đang gửi tiếp',
      'transfer_id': 'tr_1',
    });
    transfers.job = TransferJob(
        TransferDirection.send, {'saved_request_id': 'msg-2'}, 'tr_1', 'at_1');
    await show(tester);
    await tester.tap(find.text('Điện thoại'));
    await tester.pump();
    expect(find.byType(LinearProgressIndicator), findsOneWidget);
    expect(find.textContaining('Đã gửi'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('offline failure offers retry through the engine',
      (tester) async {
    final row =
        (transfers.savedDevices['jobs'] as List).single as Map<String, dynamic>;
    row['state'] = 'failed';
    row['failure_reason'] = 'offline';
    await show(tester);
    await tester.tap(find.text('Điện thoại'));
    await tester.pumpAndSettle();
    expect(find.textContaining('Không gửi được · Offline'), findsOneWidget);
    await tester.tap(find.text('Thử lại'));
    await tester.pumpAndSettle();
    expect(
        transfers.calls.single, {'operation': 'retry', 'request_id': 'msg-1'});
  });

  testWidgets('host connection dialog creates a code without a confirm button',
      (tester) async {
    await show(tester);
    await tester.tap(find.text('Kết nối thiết bị'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Mã của tôi'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 350));
    expect(find.text('alpha-bravo-charlie'), findsOneWidget);
    expect(find.widgetWithText(FilledButton, 'Kết nối'), findsNothing);
    expect(transfers.calls.single, {'operation': 'pair', 'code': ''});
    await tester.tap(find.text('Đóng'));
    await tester.pumpAndSettle();
    expect(transfers.job?.state, 'cancelled');
  });

  testWidgets('joining only starts after confirming the other device code',
      (tester) async {
    await show(tester);
    await tester.tap(find.text('Kết nối thiết bị'));
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(TextField), 'alpha-bravo-charlie');
    await tester.pump();
    expect(transfers.calls, isEmpty);
    await tester.tap(find.widgetWithText(FilledButton, 'Kết nối'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 350));
    expect(transfers.calls.single,
        {'operation': 'pair', 'code': 'alpha-bravo-charlie'});
    await tester.tap(find.text('Đóng'));
    await tester.pumpAndSettle();
  });

  testWidgets('desktop shows conversation list beside messages',
      (tester) async {
    await show(tester, width: 1100);
    expect(find.text('Chọn thiết bị ở bên trái hoặc tạo kết nối mới.'),
        findsOneWidget);
    await tester.tap(find.text('Điện thoại'));
    await tester.pumpAndSettle();
    expect(find.text('Điện thoại'), findsNWidgets(2));
    expect(find.text('Tin đã gửi'), findsNWidgets(2));
    expect(tester.takeException(), isNull);
  });
}
