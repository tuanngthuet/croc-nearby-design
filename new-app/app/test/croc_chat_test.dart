import 'package:croc_nearby_app/croc_chat.dart';
import 'package:croc_nearby_app/transfers.dart';
import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';

class ChatTransfers extends Transfers {
  ChatTransfers(super.preferences);
  final calls = <Map<String, Object?>>[];
  @override
  void open() {}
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
